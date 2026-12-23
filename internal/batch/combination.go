package batch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/cristiangirlea/harness/internal/ws"
)

// CombinationInputs identifies the local Git state behind a proposed combination.
type CombinationInputs struct {
	Version     int               `json:"version,omitempty"`
	Batch       string            `json:"batch,omitempty"`
	Owner       string            `json:"owner,omitempty"`
	Root        string            `json:"root,omitempty"`
	Repository  string            `json:"repository,omitempty"`
	Base        string            `json:"base,omitempty"`
	Destination string            `json:"destination,omitempty"`
	Head        string            `json:"head,omitempty"`
	Tasks       []CombinationTask `json:"tasks,omitempty"`
}

// CombinationTask retains unchanged tasks at their confirmed base.
type CombinationTask struct {
	ID  string `json:"id,omitempty"`
	Ref string `json:"ref,omitempty"`
	Tip string `json:"tip,omitempty"`
}

// Equal compares a saved snapshot with a freshly captured one in spec order.
func (s CombinationInputs) Equal(now CombinationInputs) bool {
	return s.Version == 1 && now.Version == 1 && s.Batch == now.Batch && s.Owner == now.Owner &&
		s.Root == now.Root && s.Repository == now.Repository && s.Base == now.Base &&
		s.Destination == now.Destination && s.Head == now.Head && slices.Equal(s.Tasks, now.Tasks)
}

var fullObjectID = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

func combinationTasks(res Result, ids []string) ([]CombinationTask, error) {
	if len(ids) == 0 || res.Ownership != OwnershipClaim || !idRE.MatchString(res.ID) || !fullObjectID.MatchString(res.Base) {
		return nil, fmt.Errorf("need selected tasks and a batch with recorded ownership and base")
	}
	wanted := make(map[string]bool)
	for _, id := range ids {
		if !idRE.MatchString(id) || wanted[id] {
			return nil, fmt.Errorf("invalid or duplicate task %q", id)
		}
		wanted[id] = true
	}
	var tasks []CombinationTask
	for _, tr := range res.Tasks {
		pending, selected := wanted[tr.ID]
		if !selected {
			continue
		}
		if !pending || tr.Status != StatusPass || !tr.BranchMade || tr.Branch != "hrn/"+tr.ID {
			return nil, fmt.Errorf("task %q needs a unique passing result on its own branch", tr.ID)
		}
		wanted[tr.ID] = false
		tip := tr.Commit
		if tip == "" {
			tip = res.Base
		}
		if !fullObjectID.MatchString(tip) {
			return nil, fmt.Errorf("task %q lacks a full commit ID", tr.ID)
		}
		tasks = append(tasks, CombinationTask{ID: tr.ID, Ref: "refs/heads/" + tr.Branch, Tip: tip})
	}
	if len(tasks) != len(ids) {
		return nil, fmt.Errorf("unknown task in selection")
	}
	return tasks, nil
}

// SnapshotCombination reads an authorized batch's Git inputs without running checks or merging.
// Callers must reload the batch and compare again before relying on an earlier snapshot.
func SnapshotCombination(ctx context.Context, res Result, ids []string) (CombinationInputs, error) {
	return snapshotLocked(ctx, res, ids, nil)
}

func snapshotLocked(ctx context.Context, res Result, ids []string, publish func(CombinationInputs) error) (CombinationInputs, error) {
	var empty CombinationInputs
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	tasks, err := combinationTasks(res, ids)
	if err != nil {
		return empty, err
	}
	if !filepath.IsAbs(res.Dir) {
		return empty, fmt.Errorf("batch lacks an absolute repository root")
	}
	root, err := filepath.EvalSymlinks(res.Dir)
	if err != nil {
		return empty, err
	}
	top, err := repoRoot(ctx, root)
	if err != nil {
		return empty, err
	}
	if top != root {
		return empty, fmt.Errorf("batch directory is not the repository root")
	}
	g, err := newAgentGit(ctx, root)
	if err != nil {
		return empty, err
	}
	defer g.close()
	g.pin = append(g.pin, "GIT_NO_REPLACE_OBJECTS=1", "GIT_GRAFT_FILE="+os.DevNull, "GIT_OPTIONAL_LOCKS=0")
	dir, err := g.stdout(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return empty, err
	}
	common, err := filepath.EvalSymlinks(filepath.FromSlash(strings.TrimSuffix(dir, "\n")))
	if err != nil {
		return empty, err
	}
	release, busy, err := ws.LockFile(filepath.Join(common, "hrn-merge.lock"), "hrn batch snapshot "+res.ID)
	if err != nil {
		return empty, err
	}
	if busy != "" {
		return empty, fmt.Errorf("%w: %s", ErrMergeBusy, busy)
	}
	defer release()
	s := CombinationInputs{Version: 1, Batch: res.ID, Owner: res.Owner, Root: root, Repository: common, Base: res.Base, Tasks: tasks}
	if err := s.readGit(ctx, g); err != nil {
		return empty, err
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if publish != nil {
		if err := publish(s); err != nil {
			return empty, err
		}
	}
	return s, nil
}

func (s *CombinationInputs) readGit(ctx context.Context, g *agentGit) error {
	index, err := g.stdout(ctx, "ls-files", "-v", "-z")
	if err != nil {
		return err
	}
	// Lowercase and S tags can hide edits from porcelain status.
	for entry := range strings.SplitSeq(index, "\x00") {
		if entry != "" && (entry[0] == 'S' || entry[0] >= 'a' && entry[0] <= 'z') {
			return fmt.Errorf("cannot verify a destination with assume-unchanged or skip-worktree entries")
		}
	}
	status, err := g.stdout(ctx, "status", "--porcelain", "-z", "--untracked-files=normal", "--ignore-submodules=dirty")
	if err != nil {
		return err
	}
	if status != "" {
		return fmt.Errorf("destination has local changes")
	}
	dest, err := g.stdout(ctx, "symbolic-ref", "--no-recurse", "HEAD")
	if err != nil {
		return err
	}
	s.Destination = strings.TrimSuffix(dest, "\n")
	if !strings.HasPrefix(s.Destination, "refs/heads/") {
		return fmt.Errorf("destination must be a local branch")
	}
	args := []string{"for-each-ref", "--format=%(refname) %(objectname) %(objecttype) %(symref)", "--", s.Destination}
	for _, tr := range s.Tasks {
		if strings.EqualFold(tr.Ref, s.Destination) {
			return fmt.Errorf("task %q is the destination", tr.ID)
		}
		args = append(args, tr.Ref)
	}
	out, err := g.stdout(ctx, args...)
	if err != nil {
		return err
	}
	refs := make(map[string]string)
	for line := range strings.SplitSeq(out, "\n") {
		name, rest, _ := strings.Cut(line, " ")
		tip, kind, _ := strings.Cut(rest, " ")
		// Prefix matches, aliases and non-commit objects cannot establish ownership.
		if kind == "commit " && fullObjectID.MatchString(tip) {
			refs[name] = tip
		}
	}
	s.Head = refs[s.Destination]
	if s.Head == "" || len(s.Base) != len(s.Head) {
		return fmt.Errorf("missing destination or incomplete base")
	}
	kind, err := g.stdout(ctx, "cat-file", "-t", s.Base)
	if err != nil {
		return err
	}
	if kind != "commit\n" {
		return fmt.Errorf("batch base must be a commit")
	}
	if _, err := g.stdout(ctx, "merge-base", "--is-ancestor", s.Base, s.Head); err != nil {
		return fmt.Errorf("destination does not confirm batch base: %w", err)
	}
	for _, tr := range s.Tasks {
		if refs[tr.Ref] != tr.Tip {
			return fmt.Errorf("task %q branch missing or moved", tr.ID)
		}
		if _, err := g.stdout(ctx, "merge-base", "--is-ancestor", s.Base, tr.Tip); err != nil {
			return fmt.Errorf("task %q does not confirm batch base: %w", tr.ID, err)
		}
	}
	return nil
}
