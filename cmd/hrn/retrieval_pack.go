package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/cristiangirlea/harness/internal/nowindow"
	"github.com/cristiangirlea/harness/internal/tools"
)

const (
	packUsage     = "usage: hrn retrieval pack --adamap ABSOLUTE_PATH --sha256 HEX"
	packDeadline  = 20 * time.Second
	packMaxBinary = 128 << 20
)

func runRetrievalPack(args []string, out io.Writer) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	return retrievalPack(ctx, args, os.Stdin, out, packCommand)
}

func packCommand(ctx context.Context, exe string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, exe, "pack")
	nowindow.Set(cmd)
	cmd.Env = []string{}
	return cmd
}

// The verified copy prevents a path swap between hashing the tool and starting it.
func copyPackTool(src, dest, pin string) error {
	missing := errors.New("retrieval pack: missing or unreadable local executable")
	info, err := os.Lstat(src)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > packMaxBinary ||
		runtime.GOOS != "windows" && info.Mode().Perm()&0111 == 0 {
		return missing
	}
	in, err := os.Open(src)
	if err != nil {
		return missing
	}
	defer in.Close()
	opened, err := in.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return missing
	}
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return errors.New("retrieval pack: cannot stage executable")
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(in, packMaxBinary+1))
	if closeErr := out.Close(); err != nil || closeErr != nil || n != info.Size() || fmt.Sprintf("%x", h.Sum(nil)) != pin {
		return errors.New("retrieval pack: executable digest mismatch")
	}
	return nil
}

type packOutput struct {
	buf    bytes.Buffer
	limit  int
	cancel context.CancelFunc
}

func (w *packOutput) Write(p []byte) (int, error) {
	if len(p) > w.limit-w.buf.Len() {
		w.cancel()
		return 0, errors.New("oversized reply")
	}
	return w.buf.Write(p)
}

func retrievalPack(parent context.Context, args []string, in io.Reader, out io.Writer, command func(context.Context, string) *exec.Cmd) error {
	if len(args) != 4 || args[0] != "--adamap" || args[2] != "--sha256" || !filepath.IsAbs(args[1]) ||
		strings.HasPrefix(filepath.ToSlash(args[1]), "//") || !packHex(args[3]) {
		return errors.New(packUsage)
	}
	ctx, cancel := context.WithTimeout(parent, packDeadline)
	defer cancel()

	// This one-shot CLI must still exit on interrupt if the host never closes stdin.
	input := make(chan []byte, 1)
	go func() {
		raw, err := io.ReadAll(io.LimitReader(in, maxPackInput+1))
		if err != nil {
			raw = nil
		}
		input <- raw
	}()
	var raw []byte
	select {
	case <-ctx.Done():
		return ctx.Err()
	case raw = <-input:
	}
	req, err := readPackInput(raw)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "hrn-adamap-*")
	if err != nil {
		return errors.New("retrieval pack: temporary directory unavailable")
	}
	defer os.RemoveAll(dir)
	exe := filepath.Join(dir, "adamap")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if err := copyPackTool(args[1], exe, args[3]); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	stdout := packOutput{cancel: cancel, limit: maxPackReply}
	cmd := command(ctx, exe)
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(raw)
	cmd.Stdout = &stdout
	cmd.Stderr = &packOutput{cancel: cancel}
	cmd.WaitDelay = time.Second
	tree, err := tools.StartTree(cmd)
	if err != nil {
		return errors.New("retrieval pack: cannot start adamap")
	}
	defer tree.Close()
	if !tree.Contained() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return errors.New("retrieval pack: missing process containment")
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return errors.New("retrieval pack: adamap rejected the input or failed")
	}
	reply, ok := req.verified(stdout.buf.Bytes())
	if !ok {
		return errors.New("retrieval pack: invalid adamap reply")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if n, err := out.Write(reply); err != nil || n != len(reply) {
		return errors.New("retrieval pack: output failed")
	}
	return nil
}
