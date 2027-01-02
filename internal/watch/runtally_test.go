package watch

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/batch"
	"github.com/cristiangirlea/harness/internal/owner"
	"github.com/cristiangirlea/harness/internal/runlog"
)

// saveRunIn is saveRun for a run started in dir.
func saveRunIn(t *testing.T, dir, prompt string, res agent.Result) string {
	t.Helper()
	w, err := runlog.Create("claude", agent.Task{Prompt: prompt, Dir: dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	res.Backend = "claude"
	if res.Status == "" {
		res.Status = agent.StatusOK
	}
	if err := w.Close(res); err != nil {
		t.Fatal(err)
	}
	return w.ID()
}

// tallyRuns is the card's part of readRuns.
func (s *server) tallyRuns(v owner.Viewer) []tallied {
	_, runs, _ := s.readRuns(v)
	return runs
}

// saveRunAs is saveRunIn under a chosen id, which sets the run's place in the list.
func saveRunAs(t *testing.T, id, dir, prompt string) string {
	t.Helper()
	made := saveRunIn(t, dir, prompt, agent.Result{CostUSD: 0.01})
	if err := os.Rename(filepath.Join(runlog.Root(), made), filepath.Join(runlog.Root(), id)); err != nil {
		t.Fatal(err)
	}
	return id
}

func listedIDs(rows []row) string {
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return strings.Join(ids, " ")
}

// checkoutOf is findCheckout's answer as the card keys and names it.
func checkoutOf(dir string) (key, name string) {
	found := findCheckout(dir)
	if found == "" {
		return "", ""
	}
	return keyOf(found), strings.TrimSuffix(filepath.Base(found), ".git")
}

// withRemote makes dir a checkout whose origin is url.
func withRemote(t *testing.T, dir, url string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[remote \"origin\"]\n\turl = "+url+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func repoRowOf(t *testing.T, c *purposeCard, name string) repoRow {
	t.Helper()
	if c == nil {
		t.Fatal("no card")
	}
	for _, r := range c.Repos {
		if r.Row.Purpose == name {
			return r
		}
	}
	t.Fatalf("the card has no %q repository row: %+v", name, c.Repos)
	return repoRow{}
}

func TestThePurposeCardCoversEveryRunNotOnlyTheListedOnes(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	saveRun(t, "claude", "review the diff", &agent.Result{CostUSD: 0.01})
	time.Sleep(1100 * time.Millisecond) // run ids are ordered by the second they start
	saveRun(t, "claude", "fix the login bug", &agent.Result{CostUSD: 0.01})
	saveRun(t, "codex", "add a cache", &agent.Result{})

	srv := httptest.NewServer(New(context.Background(), Options{Runs: 2, Poll: 5 * time.Millisecond}))
	defer srv.Close()
	_, page := get(t, srv.URL+"/")
	if !strings.Contains(page, "All 3 recorded runs, not only the ones listed below.") {
		t.Error("the card does not say it covers every recorded run")
	}
	all := strings.Join([]string{`<tr class="all">`, `<th scope="row">all</th>`, `<td class="num">3</td>`}, "\n")
	if !strings.Contains(page, all) {
		t.Error("the card's all row does not count 3 runs")
	}
	if !strings.Contains(page, `<th scope="row">review</th>`) {
		t.Error("the card has no row for the oldest run, which the index does not list")
	}
	if got := strings.Count(page, `class="meta purpose"`); got != 2 {
		t.Errorf("the index lists %d runs, want 2", got)
	}
}

func TestRepositoryNamesFollowWorktreesBackToTheirCheckout(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mkdir := func(parts ...string) string {
		p := filepath.Join(append([]string{root}, parts...)...)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write := func(path, text string) {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	main := mkdir("harness")
	mkdir("harness", ".git", "worktrees", "wt-x")
	wt := mkdir("scratch", "wt-x")
	write(filepath.Join(wt, ".git"), "gitdir: "+filepath.ToSlash(filepath.Join(main, ".git", "worktrees", "wt-x"))+"\n")
	backslashed := mkdir("scratch", "wt-y")
	write(filepath.Join(backslashed, ".git"), `gitdir: C:\work\tidedesk\.git\worktrees\wt-y`)
	relative := mkdir("scratch", "wt-z")
	write(filepath.Join(relative, ".git"), "gitdir: ../../jobpilot/.git/worktrees/wt-z\n")
	inside := mkdir("harness", ".claude", "worktrees", "wt-in")
	write(filepath.Join(inside, ".git"), "gitdir: ../../../.git/worktrees/wt-in\n")
	bareMain := mkdir("tools.git")
	bare := mkdir("scratch", "wt-bare")
	write(filepath.Join(bare, ".git"), "gitdir: "+filepath.ToSlash(filepath.Join(bareMain, "worktrees", "wt-bare"))+"\n")
	sub := mkdir("harness", "vendor", "lib")
	write(filepath.Join(sub, ".git"), "gitdir: ../../.git/modules/lib\n")
	plain := mkdir("notes")
	otherHarness := mkdir("client", "harness")
	mkdir("client", "harness", ".git")
	dotGitMain := mkdir("work", "kit.git")
	mkdir("work", "kit.git", ".git", "worktrees", "wt-kit")
	dotGitWT := mkdir("scratch", "wt-kit")
	write(filepath.Join(dotGitWT, ".git"), "gitdir: "+filepath.ToSlash(filepath.Join(dotGitMain, ".git", "worktrees", "wt-kit")))
	for _, dir := range []string{dotGitMain, dotGitWT} {
		if key, name := checkoutOf(dir); key != keyOf(dotGitMain) || name != "kit" {
			t.Errorf("checkoutOf(%q) = %q, %q; want the kit.git checkout, named kit", dir, key, name)
		}
	}

	for dir, want := range map[string][2]string{
		main:                                     {main, "harness"},
		wt:                                       {main, "harness"},
		relative:                                 {filepath.Join(root, "jobpilot"), "jobpilot"},
		inside:                                   {main, "harness"},
		bare:                                     {bareMain, "tools"},
		sub:                                      {sub, "lib"},
		plain:                                    {"", ""},
		otherHarness:                             {otherHarness, "harness"},
		filepath.Join(main, "internal", "watch"): {main, "harness"},
		filepath.Join(main, ".hrn", "slots", "3"):          {main, "harness"},
		filepath.Join(main, ".hrn", "worktrees", "t1"):     {main, "harness"},
		filepath.Join(root, "gone", ".hrn", "slots", "2"):  {"", ""},
		filepath.Join(main, ".claude", "worktrees", "old"): {main, "harness"},
		filepath.Join(root, "deleted-worktree"):            {"", ""},
		"":                                                 {"", ""},
	} {
		key, name := checkoutOf(dir)
		if name != want[1] || key != keyOf(want[0]) {
			t.Errorf("checkoutOf(%q) = %q, %q; want %q, %q", dir, key, name, keyOf(want[0]), want[1])
		}
	}
	if _, name := checkoutOf(backslashed); name != "tidedesk" {
		t.Errorf("a worktree whose .git file uses backslashes is in %q, want tidedesk", name)
	}

	// A checkout reached through a link is the one its worktrees point to.
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(main, alias); err != nil {
		t.Logf("no symlink here (%v); the alias case is left to platforms that allow one", err)
		return
	}
	for _, dir := range []string{alias, filepath.Join(alias, "internal")} {
		if key, name := checkoutOf(dir); key != keyOf(main) || name != "harness" {
			t.Errorf("checkoutOf(%q) = %q, %q; want the linked checkout %q", dir, key, name, main)
		}
	}
}

func TestAGeneratedNameNeverRepeatsARealOne(t *testing.T) {
	rec := runlog.Record{Done: true, Task: agent.Task{Prompt: "fix the bug"}, Result: agent.Result{Backend: "claude"}}
	c := cardOver([]tallied{
		tallyOf(rec, "/a/service", "service"), tallyOf(rec, "/a/service", "service"), tallyOf(rec, "/a/service", "service"),
		tallyOf(rec, "/b/service", "service"), tallyOf(rec, "/b/service", "service"),
		tallyOf(rec, "/c/service (2)", "service (2)"),
	})
	var got []string
	for _, r := range c.Repos {
		got = append(got, r.Row.Purpose)
	}
	if want := "service|service (3)|service (2)"; strings.Join(got, "|") != want {
		t.Errorf("rows = %q, want %q", got, want)
	}
}

func TestSameNamedCheckoutsGetARowEach(t *testing.T) {
	rec := runlog.Record{Done: true, Task: agent.Task{Prompt: "fix the bug"}, Result: agent.Result{Backend: "claude", CostUSD: 0.01}}
	c := cardOver([]tallied{
		tallyOf(rec, "/work/a/service", "service"), tallyOf(rec, "/work/a/service", "service"),
		tallyOf(rec, "/work/b/service", "service"),
	})
	if len(c.Repos) != 2 || c.Repos[0].Row.Purpose != "service" || c.Repos[0].Row.Runs != "2" ||
		c.Repos[1].Row.Purpose != "service (2)" || c.Repos[1].Row.Runs != "1" {
		t.Errorf("rows = %+v, want service with 2 runs, then service (2) with 1", c.Repos)
	}
}

func TestAReusedWorktreeFolderIsLookedUpAgain(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	root := t.TempDir()
	wt := filepath.Join(root, "scratch", "wt")
	point := func(repo string) {
		t.Helper()
		if err := os.MkdirAll(wt, 0o755); err != nil {
			t.Fatal(err)
		}
		gitdir := filepath.ToSlash(filepath.Join(root, repo, ".git", "worktrees", "wt"))
		if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+gitdir), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	withRemote(t, filepath.Join(root, "demo-api"), "https://github.com/acme/demo-api.git")
	withRemote(t, filepath.Join(root, "demo-web"), "https://github.com/acme/demo-web.git")
	s := &server{}
	point("demo-api")
	saveRunIn(t, wt, "fix the login bug", agent.Result{CostUSD: 0.01})
	cardOver(s.tallyRuns(owner.LocalViewer()))
	point("demo-web")
	saveRunIn(t, wt, "fix the logout bug", agent.Result{CostUSD: 0.01})
	c := cardOver(s.tallyRuns(owner.LocalViewer()))
	if api, web := repoRowOf(t, c, "acme/demo-api"), repoRowOf(t, c, "acme/demo-web"); api.Row.Runs != "1" || web.Row.Runs != "1" {
		t.Errorf("demo-api = %+v, demo-web = %+v; want a run each", api, web)
	}
}

func TestTheCardSaysWhichRepositoriesTheRunsWereIn(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	root := t.TempDir()
	main := filepath.Join(root, "harness")
	wt := filepath.Join(root, "wt-review")
	for _, d := range []string{filepath.Join(main, ".git", "worktrees", "wt-review"), wt} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+filepath.ToSlash(filepath.Join(main, ".git", "worktrees", "wt-review"))), 0o644); err != nil {
		t.Fatal(err)
	}
	withRemote(t, main, "git@github.com:acme/harness.git")
	saveRunIn(t, main, "fix the login bug", agent.Result{CostUSD: 0.5})
	saveRunIn(t, wt, "review the diff", agent.Result{CostUSD: 0.25})
	saveRunIn(t, wt, "review the plan", agent.Result{CostUSD: 0.25})
	withRemote(t, filepath.Join(root, "jobpilot"), "https://github.com/acme/jobpilot")
	saveRunIn(t, filepath.Join(root, "jobpilot"), "add a cache", agent.Result{})

	c := cardOf(t)
	if r := repoRowOf(t, c, "acme/harness"); r.Row.Runs != "3" || r.Row.Cost != "$1.0000" || r.Mix != "review 2 · debug 1" {
		t.Errorf("harness row = %+v", r)
	}
	if r := repoRowOf(t, c, "acme/jobpilot"); r.Row.Runs != "1" || r.Row.Cost != "-" || r.Row.NoCost != "1 run reports no cost" || r.Mix != "implement 1" {
		t.Errorf("jobpilot row = %+v", r)
	}
	if len(c.Repos) != 2 || c.Repos[0].Row.Purpose != "acme/harness" {
		t.Errorf("repository rows = %+v, want harness first, then jobpilot", c.Repos)
	}

	srv := httptest.NewServer(New(context.Background(), Options{Poll: 5 * time.Millisecond}))
	defer srv.Close()
	_, page := get(t, srv.URL+"/")
	for _, want := range []string{`<th scope="col">Repository</th>`, `<th scope="row">acme/harness</th>`, `<td class="mix">review 2 · debug 1</td>`} {
		if !strings.Contains(page, want) {
			t.Errorf("the index lacks %q", want)
		}
	}
}

func TestSmallRepositoriesFoldIntoOneRow(t *testing.T) {
	var runs []tallied
	for i := range repoRows + 3 {
		for range repoRows + 3 - i {
			name := fmt.Sprintf("repo%02d", i)
			runs = append(runs, tallyOf(runlog.Record{Done: true, Task: agent.Task{Prompt: "fix the bug"},
				Result: agent.Result{Backend: "api", CostUSD: 0.01, CostEstimate: true, InputTokens: 100}}, "/work/"+name, name))
		}
	}
	// The smallest repository's only run reports no cost, so the folded row is a lower bound.
	runs[len(runs)-1] = tallyOf(runlog.Record{Done: true, Task: agent.Task{Prompt: "add a cache"},
		Result: agent.Result{Backend: "codex", InputTokens: 400}}, "/work/repo12", "repo12")
	c := cardOver(runs)
	if len(c.Repos) != repoRows+1 {
		t.Fatalf("%d repository rows, want %d and one for the rest", len(c.Repos), repoRows)
	}
	if first := c.Repos[0]; first.Row.Purpose != "repo00" || first.Row.Runs != fmt.Sprint(repoRows+3) || first.Row.Cost != "~$0.1300" || first.Row.Tokens != "1.3k" {
		t.Errorf("first row = %+v, want the repository with the most runs", first)
	}
	other := c.Repos[repoRows]
	if other.Row.Purpose != "3 other repositories" || other.Row.Runs != "6" || other.Mix != "debug 5 · implement 1" ||
		other.Row.Tokens != "900" || other.Row.Cost != "≥ ~$0.0500" || other.Row.NoCost != "1 run reports no cost" {
		t.Errorf("folded row = %+v", other)
	}

	// One repository past the limit is shown as itself, not folded into a row of one.
	var eleven []tallied
	for _, r := range runs {
		if r.repo <= fmt.Sprintf("repo%02d", repoRows) {
			eleven = append(eleven, r)
		}
	}
	c = cardOver(eleven)
	if len(c.Repos) != repoRows+1 || c.Repos[repoRows].Row.Purpose != fmt.Sprintf("repo%02d", repoRows) {
		t.Errorf("rows = %+v", c.Repos)
	}
}

func TestAFinishedRunIsReadOnceAndARunningOneEveryTime(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	saveRun(t, "claude", "fix the login bug", &agent.Result{CostUSD: 0.01})
	running, err := runlog.Create("claude", agent.Task{Prompt: "add a cache"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	s := &server{}
	local := owner.LocalViewer()
	for range 3 {
		if r := purposeRowOf(t, cardOver(s.tallyRuns(local)), "all"); r.Runs != "2" || r.Running != "1" {
			t.Fatalf("all row = %+v", r)
		}
	}
	if s.tally.loads != 4 {
		t.Errorf("%d records read over three refreshes, want 4: the finished one once, the running one each time", s.tally.loads)
	}

	if err := running.Close(agent.Result{Backend: "claude", Status: agent.StatusOK, CostUSD: 0.02}); err != nil {
		t.Fatal(err)
	}
	saveRun(t, "claude", "review the diff", &agent.Result{CostUSD: 0.04})
	for range 2 {
		if r := purposeRowOf(t, cardOver(s.tallyRuns(local)), "all"); r.Runs != "3" || r.Running != "0" || r.Cost != "$0.0700" {
			t.Fatalf("all row after the run finished and another was added = %+v", r)
		}
	}
	if s.tally.loads != 6 {
		t.Errorf("%d records read, want 6: the finished run and the new one once more each", s.tally.loads)
	}
}

func TestAPrunedRunDropsOutOfTheCard(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	saveRun(t, "claude", "fix the login bug", &agent.Result{CostUSD: 0.01})
	gone := saveRun(t, "claude", "review the diff", &agent.Result{CostUSD: 0.01})

	s := &server{}
	local := owner.LocalViewer()
	if r := purposeRowOf(t, cardOver(s.tallyRuns(local)), "all"); r.Runs != "2" {
		t.Fatalf("all row = %+v", r)
	}
	if err := os.RemoveAll(filepath.Join(runlog.Root(), gone)); err != nil {
		t.Fatal(err)
	}
	c := cardOver(s.tallyRuns(local))
	if r := purposeRowOf(t, c, "all"); r.Runs != "1" || r.Cost != "$0.0100" {
		t.Errorf("all row after pruning = %+v", r)
	}
	if len(s.tally.m) != 1 {
		t.Errorf("the cache keeps %d runs, want 1", len(s.tally.m))
	}
}

func TestTheCardCountsOnlyRunsTheViewerMayRead(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	root := t.TempDir()
	shared, private := filepath.Join(root, "shared"), filepath.Join(root, "private")
	withRemote(t, shared, "https://github.com/acme/shared.git")
	saveRunIn(t, shared, "fix the login bug", agent.Result{CostUSD: 0.01})
	saveRunIn(t, private, "review the diff", agent.Result{CostUSD: 0.02})

	// A cache filled for one viewer must not widen what another sees.
	s := &server{}
	if c := cardOver(s.tallyRuns(owner.LocalViewer())); c == nil || purposeRowOf(t, c, "all").Runs != "2" {
		t.Errorf("the owner's card = %+v", c)
	}
	visitor := owner.Email("visitor@example.com")
	if c := cardOver(s.tallyRuns(owner.Viewer{ID: visitor})); c != nil {
		t.Errorf("a viewer who may read no run sees a card: %+v", c)
	}
	granted := owner.Viewer{ID: visitor, Grants: []owner.Grant{{Viewer: visitor, Owner: owner.Local(), Project: shared}}}
	c := cardOver(s.tallyRuns(granted))
	if c == nil || purposeRowOf(t, c, "all").Runs != "1" || purposeRowOf(t, c, "all").Cost != "$0.0100" || len(c.Repos) != 1 || c.Repos[0].Row.Purpose != "acme/shared" {
		t.Errorf("a viewer granted one project sees %+v", c)
	}
}

func TestTheRunListReadsAFinishedRecordOnce(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	a := saveRunAs(t, "20261010-100000-aaaaaa", t.TempDir(), "fix the login bug")
	b := saveRunAs(t, "20261010-100001-bbbbbb", t.TempDir(), "review the diff")
	s := &server{opt: Options{Runs: 50}}
	r := httptest.NewRequest("GET", "/", nil)
	first := s.lists(r)
	if listedIDs(first.Runs) != b+" "+a || s.tally.loads != 2 {
		t.Fatalf("listed %q after %d reads, want the newest first after 2", listedIDs(first.Runs), s.tally.loads)
	}
	// A second read of either record would now lose its row.
	for _, id := range []string{a, b} {
		if err := os.WriteFile(filepath.Join(runlog.Root(), id, "result.json"), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := saveRunAs(t, "20261010-100002-cccccc", t.TempDir(), "add a cache")
	again := s.lists(r)
	if listedIDs(again.Runs) != c+" "+b+" "+a || s.tally.loads != 3 {
		t.Fatalf("listed %q after %d reads, want all three after one more", listedIDs(again.Runs), s.tally.loads)
	}
	if !slices.Equal(again.Runs[1:], first.Runs) || again.Runs[2].Prompt != "fix the login bug" {
		t.Errorf("kept rows = %+v, want %+v", again.Runs[1:], first.Runs)
	}
}

func TestAViewerOfFewRunsDoesNotReadEveryRecordOnEachRefresh(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	root := t.TempDir()
	shared, private := filepath.Join(root, "shared"), filepath.Join(root, "private")
	withRemote(t, shared, "https://github.com/acme/shared.git")
	mine := saveRunAs(t, "20261010-100000-aaaaaa", shared, "fix the login bug")
	for i := range 20 {
		saveRunAs(t, fmt.Sprintf("20261010-1001%02d-bbbbbb", i), private, "review the diff")
	}
	s := &server{opt: Options{Runs: 5}}
	visitor := owner.Email("visitor@example.com")
	granted := owner.Viewer{ID: visitor, Grants: []owner.Grant{{Viewer: visitor, Owner: owner.Local(), Project: shared}}}
	for range 3 {
		rows, runs, err := s.readRuns(granted)
		if err != nil || listedIDs(rows) != mine || len(runs) != 1 {
			t.Fatalf("the viewer sees %q, %d on the card, error %v; want only the granted run", listedIDs(rows), len(runs), err)
		}
	}
	if s.tally.loads != 21 {
		t.Errorf("%d records read over three refreshes, want each of the 21 once", s.tally.loads)
	}
	// Another viewer's rows come from the same records, read once more where a row is new.
	for range 2 {
		if rows, _, _ := s.readRuns(owner.LocalViewer()); len(rows) != 5 {
			t.Fatalf("the owner sees %d rows, want the limit of 5", len(rows))
		}
	}
	if s.tally.loads != 26 {
		t.Errorf("%d records read, want 26: five new rows, each read once", s.tally.loads)
	}
	if rows, _, _ := s.readRuns(owner.Viewer{ID: visitor}); len(rows) != 0 {
		t.Errorf("a viewer who may read no run sees %q", listedIDs(rows))
	}
}

func TestAnOlderRunMovesUpWhenAListedOneIsPruned(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	old := saveRunAs(t, "20261010-100000-aaaaaa", t.TempDir(), "fix the login bug")
	gone := saveRunAs(t, "20261010-100001-bbbbbb", t.TempDir(), "review the diff")
	s := &server{opt: Options{Runs: 1}}
	if rows, _, _ := s.readRuns(owner.LocalViewer()); listedIDs(rows) != gone {
		t.Fatalf("listed %q, want %q", listedIDs(rows), gone)
	}
	if err := os.RemoveAll(filepath.Join(runlog.Root(), gone)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if rows, _, _ := s.readRuns(owner.LocalViewer()); listedIDs(rows) != old || rows[0].Prompt != "fix the login bug" {
			t.Fatalf("listed %+v, want %q", rows, old)
		}
	}
	if s.tally.loads != 3 {
		t.Errorf("%d records read, want 3: each run once, and the older one once more for its row", s.tally.loads)
	}
}

func TestARunWhoseRowCannotBeReadStaysOnTheCard(t *testing.T) {
	for name, breakIt := range map[string]func(result string) error{
		"damaged record":      func(result string) error { return os.WriteFile(result, []byte("{"), 0o600) },
		"half removed by gc":  os.Remove,
		"record read as none": func(result string) error { return os.WriteFile(result, nil, 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HRN_HOME", t.TempDir())
			id := saveRunAs(t, "20261010-100000-aaaaaa", t.TempDir(), "fix the login bug")
			s := &server{opt: Options{Runs: 50}}
			// Counted for a viewer who may not list it.
			if rows, _, _ := s.readRuns(owner.Viewer{ID: owner.Email("visitor@example.com")}); len(rows) != 0 {
				t.Fatalf("a viewer who may read no run sees %q", listedIDs(rows))
			}
			result := filepath.Join(runlog.Root(), id, "result.json")
			good, err := os.ReadFile(result)
			if err != nil {
				t.Fatal(err)
			}
			if err := breakIt(result); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				rows, runs, err := s.readRuns(owner.LocalViewer())
				if err != nil || len(rows) != 0 || purposeRowOf(t, cardOver(runs), "all").Cost != "$0.0100" {
					t.Fatalf("rows %+v, %d runs on the card, error %v; want only the row gone", rows, len(runs), err)
				}
			}
			if err := os.WriteFile(result, good, 0o600); err != nil {
				t.Fatal(err)
			}
			if rows, _, _ := s.readRuns(owner.LocalViewer()); listedIDs(rows) != id || rows[0].Status != "ok" {
				t.Errorf("rows = %+v, want the run back once its record reads again", rows)
			}
		})
	}
}

func TestAListedRunThatFinishesShowsItsResult(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	w, err := runlog.Create("claude", agent.Task{Prompt: "add a cache"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &server{opt: Options{Runs: 50}}
	if rows, _, _ := s.readRuns(owner.LocalViewer()); len(rows) != 1 || rows[0].Status != "running" {
		t.Fatalf("rows = %+v, want one running", rows)
	}
	if err := w.Close(agent.Result{Backend: "claude", Status: agent.StatusOK, CostUSD: 0.02}); err != nil {
		t.Fatal(err)
	}
	if rows, _, _ := s.readRuns(owner.LocalViewer()); len(rows) != 1 || rows[0].Status != "ok" || rows[0].Cost != "$0.0200" || rows[0].Since != "" {
		t.Errorf("rows = %+v, want the finished run", rows)
	}
}

func TestAKeptRowDoesNotKeepTheWholePrompt(t *testing.T) {
	prompt := "/review\n" + strings.Repeat("x", 1<<12)
	s := &server{}
	line := s.listedRow(runlog.Record{ID: "20261010-100000-aaaaaa", Done: true, Task: agent.Task{Prompt: prompt}}).Prompt
	if line != "/review" {
		t.Fatalf("prompt line = %q", line)
	}
	at, start := uintptr(unsafe.Pointer(unsafe.StringData(line))), uintptr(unsafe.Pointer(unsafe.StringData(prompt)))
	if at >= start && at < start+uintptr(len(prompt)) {
		t.Error("the kept line is a part of the prompt's memory")
	}
}

func TestAKeptRowDoesNotKeepItsBatch(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	id := saveRunAs(t, "20261010-100000-aaaaaa", t.TempDir(), "fix the login bug")
	const batchID = "20261010-100000-cccccc"
	saveBatch(t, batch.Result{ID: batchID, Started: time.Now(), Tasks: []batch.TaskResult{
		{ID: "t1", Status: batch.StatusPass, Attempts: []batch.Attempt{{Backend: "claude", RunID: id}}}}})
	s := &server{opt: Options{Runs: 50}}
	r := httptest.NewRequest("GET", "/", nil)
	if l := s.lists(r); len(l.Runs) != 1 || l.Runs[0].Batch != batchID {
		t.Fatalf("rows = %+v, want the run in its batch", l.Runs)
	}
	if err := os.Remove(filepath.Join(runlog.Home(), "batches", batchID+".json")); err != nil {
		t.Fatal(err)
	}
	if l := s.lists(r); len(l.Runs) != 1 || l.Runs[0].Batch != "" {
		t.Errorf("rows = %+v, want no batch once it is gone", l.Runs)
	}
}
