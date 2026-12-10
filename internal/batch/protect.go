package batch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

const (
	// ProtectReport keeps the attempt's verdict and lists the protected files it changed.
	ProtectReport = "report"
	// ProtectFail fails the attempt as a gate would, before the gates run.
	ProtectFail = "fail"
)

type protection struct {
	globs   []string
	locked  []string
	deleted []string
	fail    bool
	base    string
}

func checkProtect(globs []string, mode string) error {
	if mode != "" && mode != ProtectReport && mode != ProtectFail {
		return fmt.Errorf("protect_mode %q: %s or %s", mode, ProtectReport, ProtectFail)
	}
	return checkGlobs("protect", globs)
}

func checkGlobs(field string, globs []string) error {
	for _, g := range globs {
		if strings.TrimSpace(g) == "" || path.IsAbs(g) || strings.Contains(g, `\`) || strings.Contains(g, ":") {
			return fmt.Errorf("%s %q: a glob relative to the repository, with / between folders", field, g)
		}
		for seg := range strings.SplitSeq(g, "/") {
			// Git paths cannot match empty, dot or parent segments.
			if seg == "" || seg == "." || seg == ".." {
				return fmt.Errorf("%s %q: a glob relative to the repository, with / between folders", field, g)
			}
			if _, err := path.Match(seg, ""); err != nil {
				return fmt.Errorf("%s %q: %v", field, g, err)
			}
		}
	}
	return nil
}

// ** matches whole folders; other segments use path.Match.
func matchProtect(glob, name string) bool {
	return matchSegments(strings.Split(glob, "/"), strings.Split(name, "/"))
}

func matchSegments(glob, name []string) bool {
	for len(glob) > 0 {
		if glob[0] == "**" {
			for i := 0; i <= len(name); i++ {
				if matchSegments(glob[1:], name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		if ok, _ := path.Match(glob[0], name[0]); !ok {
			return false
		}
		glob, name = glob[1:], name[1:]
	}
	return len(name) == 0
}

// Exclude additions: new tests are legitimate work.
func changedProtected(ctx context.Context, dir string, p protection) ([]string, error) {
	if len(p.globs) == 0 {
		return nil, nil
	}
	return changedMatching(ctx, dir, p.base, "MDT", "all", func(name string) bool {
		return slices.ContainsFunc(p.globs, func(g string) bool { return matchProtect(g, name) })
	})
}

func changedLocked(ctx context.Context, dir string, p protection) ([]string, error) {
	if len(p.locked) == 0 {
		return nil, nil
	}
	changed, err := changedMatching(ctx, dir, p.base, "AMDT", "none", func(name string) bool {
		return slices.Contains(p.locked, name)
	})
	if err != nil || len(p.deleted) == 0 {
		return changed, err
	}
	// Git omits untracked files that an attempt recreated at paths the planner deleted.
	root, err := openPlainRoot(dir)
	if err != nil {
		return changed, err
	}
	defer root.Close()
	var recreated []string
	for _, name := range p.deleted {
		info, err := root.Lstat(filepath.FromSlash(name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return changed, err
		}
		if !info.IsDir() {
			recreated = append(recreated, name)
		}
	}
	return unionPaths(changed, recreated), nil
}

func changedMatching(ctx context.Context, dir, base, filter, submodules string, match func(string) bool) ([]string, error) {
	// Agent-written config must not execute programs or redirect git.
	g, err := newAgentGit(ctx, dir)
	if err != nil {
		return nil, err
	}
	defer g.close()
	out, err := g.stdout(ctx, "diff", "--name-only", "-z", "--no-renames", "--no-ext-diff",
		"--ignore-submodules="+submodules, "--diff-filter="+filter, "--end-of-options", base, "--")
	if err != nil {
		return nil, err
	}
	var changed []string
	for name := range strings.SplitSeq(out, "\x00") {
		if name == "" {
			continue
		}
		if match(name) {
			changed = append(changed, name)
		}
	}
	slices.Sort(changed)
	return changed, nil
}

func unionPaths(a, b []string) []string {
	if len(b) == 0 {
		return a
	}
	paths := append(slices.Clone(a), b...)
	slices.Sort(paths)
	return slices.Compact(paths)
}

func protectGate(p protection, changed []string, err error) GateResult {
	gr := GateResult{Command: "protect " + strings.Join(p.globs, " "), Guard: true}
	switch {
	case err != nil:
		gr.ExitCode, gr.Output = 1, "could not compare the protected files with the base: "+err.Error()
	case len(changed) > 0:
		gr.ExitCode = 1
		gr.Output = "These files the gates rely on were changed or removed; restore them and do the task another way:\n" +
			strings.Join(changed, "\n")
	}
	return gr
}
