package batch

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cristiangirlea/harness/internal/ws"
)

func combinationRepo(t *testing.T) Result {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "two tasks")
	if err := os.Rename(initRepo(t), dir); err != nil {
		t.Fatal(err)
	}
	base := git(t, dir, "rev-parse", "HEAD")
	git(t, dir, "checkout", "-qb", "hrn/send")
	if err := os.WriteFile(filepath.Join(dir, "producer"), []byte("B"), 0600); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "producer")
	git(t, dir, "commit", "-qm", "send events")
	tip := git(t, dir, "rev-parse", "HEAD")
	git(t, dir, "checkout", "-q", "main")
	git(t, dir, "branch", "hrn/read", base)
	return Result{Dir: dir, ID: "batch-1", Owner: "local", Ownership: OwnershipClaim, Base: base, Tasks: []TaskResult{
		{ID: "send", Status: StatusPass, Branch: "hrn/send", BranchMade: true, Commit: tip},
		{ID: "read", Status: StatusPass, Branch: "hrn/read", BranchMade: true},
	}}
}

func TestCombinationFreezesSelectedBranchesInSpecOrder(t *testing.T) {
	res := combinationRepo(t)
	ctx := t.Context()
	before := git(t, res.Dir, "show-ref")
	got, err := SnapshotCombination(ctx, res, []string{"read", "send"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(res.Dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []CombinationTask{{ID: "send", Ref: "refs/heads/hrn/send", Tip: res.Tasks[0].Commit}, {ID: "read", Ref: "refs/heads/hrn/read", Tip: res.Base}}
	if got.Version != 1 || got.Batch != res.ID || got.Owner != res.Owner || got.Repository != filepath.Join(root, ".git") || got.Root != root || got.Base != res.Base || got.Destination != "refs/heads/main" || got.Head != res.Base || !slices.Equal(got.Tasks, want) {
		t.Fatalf("inputs: %+v", got)
	}
	if git(t, res.Dir, "show-ref") != before || git(t, res.Dir, "status", "--porcelain") != "" {
		t.Fatal("snapshot changed repository")
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var saved CombinationInputs
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	current, err := SnapshotCombination(ctx, res, []string{"send", "read"})
	if err != nil || !saved.Equal(current) {
		t.Fatalf("saved %s current %+v: %v", data, current, err)
	}
	one, err := SnapshotCombination(ctx, res, []string{"send"})
	if err != nil || len(one.Tasks) != 1 || saved.Equal(one) {
		t.Fatalf("subset: %+v %v", one, err)
	}
	git(t, res.Dir, "checkout", "-qb", "other")
	other, err := SnapshotCombination(ctx, res, []string{"send", "read"})
	if err != nil || saved.Equal(other) {
		t.Fatalf("new destination: %+v %v", other, err)
	}
	git(t, res.Dir, "commit", "--allow-empty", "-qm", "advance")
	advanced, err := SnapshotCombination(ctx, res, []string{"send", "read"})
	if err != nil || other.Equal(advanced) {
		t.Fatalf("moved destination: %+v %v", advanced, err)
	}
}

func TestCombinationReadsAPassingBatchAndComparesTheSavedInputs(t *testing.T) {
	dir := initRepo(t)
	if err := os.WriteFile(filepath.Join(dir, ".git", "info", "exclude"), []byte(".hrn/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	res := mergeable(t, dir, Task{ID: "send", Prompt: "send"})
	got, err := SnapshotCombination(t.Context(), res, []string{"send"})
	if err != nil {
		t.Fatal(err)
	}
	var saved CombinationInputs
	if err := json.Unmarshal([]byte(`{"version":1,"destination":"refs/heads/main","tasks":[{"id":"send","ref":"refs/heads/hrn/send"}]}`), &saved); err != nil {
		t.Fatal(err)
	}
	saved.Root, saved.Repository = got.Root, got.Repository
	saved.Batch, saved.Owner = res.ID, res.Owner
	saved.Head, saved.Base = res.Base, res.Base
	saved.Tasks[0].Tip = git(t, dir, "rev-parse", "refs/heads/hrn/send")
	if !saved.Equal(got) {
		t.Fatalf("saved %+v, got %+v", saved, got)
	}
	for _, change := range []func(*CombinationInputs){
		func(s *CombinationInputs) { s.Version++ },
		func(s *CombinationInputs) { s.Root += "-copy" },
		func(s *CombinationInputs) { s.Repository += "-copy" },
		func(s *CombinationInputs) { s.Batch += "-next" },
		func(s *CombinationInputs) { s.Owner += "-other" },
		func(s *CombinationInputs) { s.Base = s.Tasks[0].Tip },
		func(s *CombinationInputs) { s.Tasks[0].Tip = s.Base },
	} {
		other := saved
		other.Tasks = slices.Clone(saved.Tasks)
		change(&other)
		if other.Equal(got) {
			t.Fatalf("accepted stale snapshot %+v", other)
		}
	}
}

func TestCombinationNeverDropsOrSubstitutesTasks(t *testing.T) {
	res := combinationRepo(t)
	reject := func(r Result, ids ...string) {
		t.Helper()
		got, err := SnapshotCombination(t.Context(), r, ids)
		if err == nil || len(got.Tasks) > 0 {
			t.Fatalf("got %+v for %v, %v", got, ids, err)
		}
	}
	reject(res)
	reject(res, "send", "send")
	reject(res, "send", "missing")
	for _, change := range []func(*Result){
		func(r *Result) { r.Tasks[1].Status = StatusRunning },
		func(r *Result) { r.Tasks[1].BranchMade = false },
		func(r *Result) { r.Tasks[1].Branch = "hrn/send" },
		func(r *Result) { r.Tasks[1].ID = "send" },
		func(r *Result) { r.Tasks[0].Commit = r.Tasks[0].Commit[:10] },
		func(r *Result) { r.Base = r.Base[:10] },
		func(r *Result) { r.Base = strings.Repeat("0", 40) },
		func(r *Result) { r.Ownership = 0 },
	} {
		r := res
		r.Tasks = slices.Clone(res.Tasks)
		change(&r)
		reject(r, "send", "read")
	}
	git(t, res.Dir, "update-ref", "refs/heads/hrn/read", res.Tasks[0].Commit)
	reject(res, "read")
	git(t, res.Dir, "symbolic-ref", "refs/heads/hrn/read", "refs/heads/main")
	reject(res, "read")
	git(t, res.Dir, "update-ref", "refs/heads/hrn/send", res.Base)
	reject(res, "send")
	git(t, res.Dir, "branch", "-D", "hrn/send")
	reject(res, "send")
	git(t, res.Dir, "branch", "hrn/send/child", res.Tasks[0].Commit)
	reject(res, "send")
}

func TestCombinationRequiresTheBatchBaseOnBothSides(t *testing.T) {
	res := combinationRepo(t)
	unrelated := git(t, res.Dir, "commit-tree", "HEAD^{tree}", "-m", "unrelated")
	git(t, res.Dir, "update-ref", "refs/heads/hrn/send", unrelated)
	res.Tasks[0].Commit = unrelated
	if _, err := SnapshotCombination(t.Context(), res, []string{"send"}); err == nil {
		t.Fatal("accepted unrelated task")
	}
	git(t, res.Dir, "checkout", "-qb", "other", unrelated)
	if _, err := SnapshotCombination(t.Context(), res, []string{"read"}); err == nil {
		t.Fatal("accepted unrelated destination")
	}
}

func TestCombinationChecksActualParentsOnBothSides(t *testing.T) {
	for _, mode := range []string{"graft", "replace"} {
		t.Run(mode, func(t *testing.T) {
			res := combinationRepo(t)
			tip := git(t, res.Dir, "commit-tree", "HEAD^{tree}", "-m", "other history")
			git(t, res.Dir, "update-ref", "refs/heads/hrn/send", tip)
			res.Tasks[0].Commit = tip
			if mode == "graft" {
				path := filepath.Join(res.Dir, ".git", "info", "grafts")
				if err := os.WriteFile(path, []byte(tip+" "+res.Base+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				git(t, res.Dir, "replace", "--graft", tip, res.Base)
			}
			if _, err := SnapshotCombination(t.Context(), res, []string{"send"}); err == nil {
				t.Error("accepted a task with unrelated history")
			}
			git(t, res.Dir, "checkout", "-qb", "other", tip)
			if _, err := SnapshotCombination(t.Context(), res, []string{"read"}); err == nil {
				t.Error("accepted a destination with unrelated history")
			}
		})
	}
}

func TestCombinationRefusesHiddenEditsWithoutChangingThem(t *testing.T) {
	for _, flag := range []string{"--assume-unchanged", "--skip-worktree"} {
		t.Run(flag, func(t *testing.T) {
			res := combinationRepo(t)
			git(t, res.Dir, "update-index", flag, "README.md")
			path := filepath.Join(res.Dir, "README.md")
			if err := os.WriteFile(path, []byte("private edit"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := SnapshotCombination(t.Context(), res, []string{"send"}); err == nil {
				t.Error("accepted a hidden edit")
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != "private edit" {
				t.Fatalf("lost edit %q: %v", got, err)
			}
		})
	}
}

type cancelAtMergeLock struct {
	context.Context
	path   string
	cancel context.CancelFunc
}

// Wait for the first command under the lock without relying on process timing.
func (c cancelAtMergeLock) Done() <-chan struct{} {
	if _, err := os.Stat(c.path); err == nil {
		c.cancel()
	}
	return c.Context.Done()
}

func TestCombinationSharesTheMergeLockAcrossWorktreesAndReleasesItOnCancel(t *testing.T) {
	res := combinationRepo(t)
	lock := filepath.Join(res.Dir, ".git", "hrn-merge.lock")
	linked := filepath.Join(t.TempDir(), "linked")
	git(t, res.Dir, "worktree", "add", "-qb", "linked", linked, res.Base)
	res.Dir = linked
	release, busy, err := ws.LockFile(lock, "merger in main checkout")
	if err != nil || busy != "" {
		t.Fatalf("lock %q %v", busy, err)
	}
	defer release()
	ids := []string{"send"}
	if _, err := SnapshotCombination(t.Context(), res, ids); !errors.Is(err, ErrMergeBusy) {
		t.Fatalf("linked worktree missed merge lock: %v", err)
	}
	release()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := SnapshotCombination(cancelAtMergeLock{ctx, lock, cancel}, res, ids); err == nil || ctx.Err() == nil {
		t.Fatalf("inspection returned %v with context %v", err, ctx.Err())
	}
	got, err := SnapshotCombination(t.Context(), res, ids)
	if err != nil || got.Destination != "refs/heads/linked" {
		t.Fatalf("fresh read after cancellation: %+v %v", got, err)
	}
}

func TestCombinationRespectsMergeLockAndKeepsLocalEdits(t *testing.T) {
	res := combinationRepo(t)
	read := func(ctx context.Context) error { _, err := SnapshotCombination(ctx, res, []string{"send"}); return err }
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := read(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	release, busy, err := ws.LockFile(filepath.Join(res.Dir, ".git", "hrn-merge.lock"), "first merger")
	if err != nil || busy != "" {
		t.Fatalf("lock %q %v", busy, err)
	}
	defer release()
	if err := read(t.Context()); !errors.Is(err, ErrMergeBusy) {
		t.Fatalf("merge busy: %v", err)
	}
	release()
	git(t, res.Dir, "checkout", "--detach", "-q")
	if read(t.Context()) == nil {
		t.Fatal("accepted detached destination")
	}
	git(t, res.Dir, "checkout", "-q", "hrn/send")
	if read(t.Context()) == nil {
		t.Fatal("accepted own branch")
	}
	git(t, res.Dir, "checkout", "-q", "main")
	refs := git(t, res.Dir, "show-ref")
	for _, file := range []string{"new.txt", "README.md"} {
		path := filepath.Join(res.Dir, file)
		if err := os.WriteFile(path, []byte("keep me"), 0600); err != nil {
			t.Fatal(err)
		}
		if read(t.Context()) == nil {
			t.Fatalf("accepted edits to %s", file)
		}
		if file == "new.txt" {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			continue
		}
		git(t, res.Dir, "add", file)
		if read(t.Context()) == nil || git(t, res.Dir, "show", ":README.md") != "keep me" || git(t, res.Dir, "show-ref") != refs {
			t.Fatal("lost staged edit or moved a ref")
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != "keep me" {
			t.Fatalf("worktree %q: %v", got, err)
		}
	}
}
