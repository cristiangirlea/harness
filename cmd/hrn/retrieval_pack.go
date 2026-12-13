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
func (s *packStage) copyTool(src, pin string) error {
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
	out, err := os.OpenFile(s.exe, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return errors.New("retrieval pack: cannot stage executable")
	}
	s.binary, err = out.Stat()
	if err != nil {
		out.Close()
		return errors.New("retrieval pack: cannot inspect staged executable")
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
	stdout, err := invokePack(ctx, cancel, args, raw, command)
	if err != nil {
		return err
	}
	reply, ok := req.verified(stdout)
	if !ok {
		return errors.New("retrieval pack: invalid adamap reply")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// The host may stop draining stdout. The one-shot CLI can exit even then.
	done := make(chan error, 1)
	go func() {
		n, err := out.Write(reply)
		if err != nil || n != len(reply) {
			err = errors.New("retrieval pack: output failed")
		}
		done <- err
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-done:
		return err
	}
}

// The command owns only the staged binary and its empty private directory.
// Refuse to clean a replacement or to follow a redirected ancestor.
type packStage struct {
	dir, exe          string
	directory, binary os.FileInfo
}

func (s packStage) owned() bool {
	resolved, err := filepath.EvalSymlinks(s.dir)
	if err != nil || resolved != s.dir {
		return false
	}
	info, err := os.Lstat(s.dir)
	return err == nil && info.IsDir() && os.SameFile(info, s.directory)
}

func (s packStage) clean() bool {
	if !s.owned() {
		return false
	}
	if s.binary != nil {
		root, err := os.OpenRoot(s.dir)
		if err != nil {
			return false
		}
		current, dirErr := root.Stat(".")
		base := filepath.Base(s.exe)
		file, fileErr := root.Lstat(base)
		removed := dirErr == nil && fileErr == nil && os.SameFile(current, s.directory) && os.SameFile(file, s.binary) && root.Remove(base) == nil
		if root.Close() != nil || !removed {
			return false
		}
	}
	return s.owned() && os.Remove(s.dir) == nil
}

func invokePack(ctx context.Context, cancel context.CancelFunc, args []string, raw []byte, command func(context.Context, string) *exec.Cmd) (result []byte, err error) {
	unavailable := errors.New("retrieval pack: temporary directory unavailable")
	root, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return nil, unavailable
	}
	root, err = filepath.Abs(root)
	if err != nil || strings.HasPrefix(filepath.ToSlash(root), "//") {
		return nil, unavailable
	}
	actual, err := os.Stat(os.TempDir())
	if err != nil {
		return nil, unavailable
	}
	resolved, err := os.Stat(root)
	if err != nil || !os.SameFile(actual, resolved) {
		return nil, unavailable
	}
	dir, err := os.MkdirTemp(root, "hrn-adamap-*")
	if err != nil {
		return nil, unavailable
	}
	stage := packStage{dir: dir, exe: filepath.Join(dir, "adamap")}
	// Capture the file ID now. A Windows Lstat may resolve it lazily from the path.
	handle, err := os.Open(dir)
	if err != nil {
		return nil, unavailable
	}
	stage.directory, err = handle.Stat()
	if closeErr := handle.Close(); err != nil || closeErr != nil || !stage.directory.IsDir() || filepath.Dir(dir) != root || !stage.owned() {
		return nil, unavailable
	}
	defer func() {
		if !stage.clean() {
			result = nil
			err = errors.New("retrieval pack: staging cleanup failed")
		}
	}()
	if runtime.GOOS == "windows" {
		stage.exe += ".exe"
	}
	if err := stage.copyTool(args[1], args[3]); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stdout := packOutput{cancel: cancel, limit: maxPackReply}
	cmd := command(ctx, stage.exe)
	binary, err := os.Lstat(stage.exe)
	if err != nil || !os.SameFile(binary, stage.binary) || !stage.owned() {
		return nil, unavailable
	}
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(raw)
	cmd.Stdout = &stdout
	cmd.Stderr = &packOutput{cancel: cancel}
	cmd.WaitDelay = time.Second
	tree, err := tools.StartTree(cmd)
	if err != nil {
		return nil, errors.New("retrieval pack: cannot start adamap")
	}
	defer tree.Close()
	if !tree.Contained() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, errors.New("retrieval pack: missing process containment")
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, errors.New("retrieval pack: adamap rejected the input or failed")
	}
	return stdout.buf.Bytes(), nil
}

// A host may redirect stderr to the same blocked pipe as stdout.
func packDiagnostic(err error) {
	done := make(chan struct{})
	go func() {
		fmt.Fprintln(os.Stderr, "hrn:", err)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(250 * time.Millisecond):
	}
}
