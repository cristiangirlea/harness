package batch

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/cristiangirlea/harness/internal/nowindow"
	"github.com/cristiangirlea/harness/internal/tools"
)

type previewGit struct {
	lease      *previewLease
	executable string
	env        []string
}

// A private object store keeps merge commits, hooks and worktree administration out of the source.
func candidateGit(p *previewLease, inputs CombinationInputs, git string, env []string) (previewGit, error) {
	objects := filepath.Join(inputs.Repository, "objects")
	if strings.ContainsAny(objects, string(os.PathListSeparator)+"\r\n") {
		return previewGit{}, errors.New("unsupported object directory")
	}
	env = append(env, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_ATTR_NOSYSTEM=1",
		"GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_GRAFT_FILE="+os.DevNull,
		"GIT_ALLOW_PROTOCOL=", "GIT_ALTERNATE_OBJECT_DIRECTORIES="+objects,
		"GIT_AUTHOR_NAME=Preview", "GIT_AUTHOR_EMAIL=preview@example.invalid",
		"GIT_COMMITTER_NAME=Preview", "GIT_COMMITTER_EMAIL=preview@example.invalid")
	return previewGit{p, git, env}, nil
}

func (g previewGit) run(ctx context.Context, args ...string) (string, error) {
	if !g.lease.valid() {
		return "", errors.New("lost preview lease")
	}
	cmd := exec.CommandContext(ctx, g.executable, args...)
	nowindow.Set(cmd)
	cmd.Dir = g.lease.work
	cmd.Env = g.env
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.WaitDelay = 5 * time.Second
	tree, err := tools.StartTree(cmd)
	if err != nil {
		return "", err
	}
	defer tree.Close()
	err = cmd.Wait()
	if !tree.Contained() || tree.Kill() != nil || tree.WaitGone(5*time.Second) != nil {
		return "", tools.ErrVerificationChildren
	}
	return out.String(), err
}

func (g previewGit) combine(ctx context.Context, v *Verification) (string, error) {
	format := "sha1"
	if len(v.Inputs.Head) == 64 {
		format = "sha256"
	}
	repo := filepath.Join(g.lease.root, "repo")
	if _, err := g.run(ctx, "init", "--bare", "--template=", "--object-format="+format, repo); err != nil {
		return "", err
	}
	g.env = append(g.env, "GIT_DIR="+repo, "GIT_WORK_TREE="+g.lease.work)
	if _, err := g.run(ctx, "checkout", "-q", "--detach", "--end-of-options", v.Inputs.Head); err != nil {
		return "", err
	}
	for _, tr := range v.Inputs.Tasks {
		if tr.Tip == v.Inputs.Base {
			continue
		}
		_, err := g.run(ctx, "merge", "--no-ff", "--no-edit", "--no-log", "--no-gpg-sign", "-m", "Preview", "--end-of-options", tr.Tip)
		if err != nil {
			if !errors.Is(err, tools.ErrVerificationChildren) && ctx.Err() == nil {
				paths, probe := g.run(ctx, "ls-files", "-u", "-z")
				if probe != nil {
					return "", probe
				}
				if paths != "" {
					v.Conflict = tr.ID
					v.Verdict = "conflict"
				}
			}
			return "", err
		}
	}
	id, err := g.run(ctx, "rev-parse", "--verify", "HEAD^{tree}")
	if err != nil {
		return "", err
	}
	v.Tree = strings.TrimSpace(id)
	if !fullObjectID.MatchString(v.Tree) {
		return "", errors.New("invalid candidate tree")
	}
	return g.run(ctx, "ls-tree", "-r", "-z", v.Tree)
}

// Compare actual bytes against the frozen tree, independent of status caches and clean filters.
func (p *previewLease) matches(ctx context.Context, listing string) error {
	if !p.valid() {
		return errors.New("lost preview lease")
	}
	root, err := os.OpenRoot(p.work)
	if err != nil {
		return err
	}
	defer root.Close()
	blobs := map[string]string{}
	for row := range strings.SplitSeq(listing, "\x00") {
		if row == "" {
			continue
		}
		header, name, ok := strings.Cut(row, "\t")
		if !ok || !fs.ValidPath(name) || !strings.HasPrefix(header, "100") {
			return errors.New("unsupported tree entry")
		}
		blobs[name] = header
	}
	err = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		header, ok := blobs[path]
		if !ok || !d.Type().IsRegular() {
			return errors.New("unexpected candidate entry")
		}
		delete(blobs, path)
		file, err := root.Open(filepath.FromSlash(path))
		if err != nil {
			return err
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("unreadable candidate blob")
		}
		mode, oid, ok := strings.Cut(header, " blob ")
		if !ok || mode != "100644" && mode != "100755" || runtime.GOOS != "windows" && (info.Mode()&0100 != 0) != (mode == "100755") {
			return errors.New("candidate mode differs")
		}
		h := sha256.New()
		if len(oid) == 40 {
			h = sha1.New()
		}
		fmt.Fprintf(h, "blob %d\x00", info.Size())
		if _, err := io.Copy(h, file); err != nil {
			return err
		}
		if fmt.Sprintf("%x", h.Sum(nil)) != oid {
			return errors.New("candidate bytes differ")
		}
		return nil
	})
	if err == nil && len(blobs) > 0 {
		return errors.New("missing candidate files")
	}
	return err
}
