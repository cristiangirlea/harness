package batch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/flow"
	"github.com/cristiangirlea/harness/internal/prefs"
	"github.com/cristiangirlea/harness/internal/runlog"
)

const plannedTest = "planned[1]_test.go"

func TestPlanStage(t *testing.T) {
	for _, mode := range []string{WorktreesFresh, WorktreesSlots} {
		for _, scenario := range []string{"commit", "noop", "locked", "recreated", "report", "retry", "continued",
			"staged-plan", "failed", "missing", "blank", "hide", "hidden-new", "hidden-recreated", "protect", "protect-both",
			"moved", "ignore", "ignore-edited", "symlink", "hidden-restore", "dotdir-link", "reset"} {
			t.Run(mode+"/"+scenario, func(t *testing.T) {
				dir := initRepo(t)
				if scenario == "ignore" {
					if err := os.Mkdir(filepath.Join(dir, ".hrn"), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(dir, ".hrn", ".gitignore"), []byte("*\n"), 0o644); err != nil {
						t.Fatal(err)
					}
					git(t, dir, "add", "-f", ".hrn/.gitignore")
					git(t, dir, "commit", "-m", "track ignore file")
				}
				outside := t.TempDir()
				if scenario == "hidden-restore" {
					if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(dir, "sub", "hidden.txt"), []byte("held out"), 0o644); err != nil {
						t.Fatal(err)
					}
					git(t, dir, "add", "--", "sub/hidden.txt")
					git(t, dir, "commit", "-m", "add hidden file")
				}
				if scenario == "symlink" || scenario == "hidden-restore" || scenario == "dotdir-link" {
					link := filepath.Join(t.TempDir(), "probe")
					if err := os.Symlink(filepath.Join(dir, "README.md"), link); err != nil {
						if runtime.GOOS == "windows" {
							t.Skipf("cannot create symlinks: %v", err)
						}
						t.Fatal(err)
					}
				}
				base := git(t, dir, "rev-parse", "HEAD")
				var calls int
				var problem error
				planner := "wb-planner"
				agent.Register(leanStub{stub{planner, func(_ context.Context, task agent.Task) agent.Result {
					calls++
					if task.Mode != agent.ModeAuto || task.Model != "planner-model" || task.Effort != "high" ||
						task.Purpose != "plan" || task.Lean == nil || !*task.Lean || len(task.ChildEnv) == 0 ||
						!strings.HasPrefix(task.Prompt, "implement subject\n") || !strings.HasSuffix(task.Prompt, "extra guidance") ||
						!strings.Contains(task.Prompt, "do not commit") {
						problem = fmt.Errorf("unexpected planner task: %q, %q, %q, %q, %q", task.Mode, task.Model, task.Effort, task.Purpose, task.Prompt)
					}
					if scenario == "failed" {
						return agent.Result{Status: agent.StatusError, Error: "planner crashed"}
					}
					planPath := filepath.Join(task.Dir, ".hrn", "plan.md")
					switch scenario {
					case "hidden-restore":
						// A parent swapped for a link out of the worktree makes putting the hidden file back fail.
						if err := os.RemoveAll(filepath.Join(task.Dir, "sub")); err != nil {
							problem = err
						}
						if err := os.Symlink(outside, filepath.Join(task.Dir, "sub")); err != nil {
							problem = err
						}
					case "dotdir-link":
						if err := os.RemoveAll(filepath.Join(task.Dir, ".hrn")); err != nil {
							problem = err
						}
						if err := os.Symlink(outside, filepath.Join(task.Dir, ".hrn")); err != nil {
							problem = err
						}
					}
					if scenario == "symlink" {
						if err := os.Symlink(filepath.Join(task.Dir, "README.md"), planPath); err != nil {
							problem = err
						}
					} else if scenario != "missing" {
						planText := "the plan"
						if scenario == "blank" {
							planText = " \n"
						}
						if err := os.WriteFile(filepath.Join(task.Dir, ".hrn", "plan.md"), []byte(planText), 0o644); err != nil {
							problem = err
						}
					}
					if scenario == "recreated" {
						if err := os.Remove(filepath.Join(task.Dir, plannedTest)); err != nil {
							problem = err
						}
					} else if err := os.WriteFile(filepath.Join(task.Dir, plannedTest), []byte("planned"), 0o644); err != nil {
						problem = err
					}
					switch scenario {
					case "hide", "hidden-new", "hidden-recreated":
						if _, err := os.Stat(filepath.Join(task.Dir, "README.md")); !os.IsNotExist(err) {
							problem = fmt.Errorf("planner can see hidden README.md: %v", err)
						}
						if out := git(t, task.Dir, "status", "--porcelain"); strings.Contains(out, "README.md") {
							problem = fmt.Errorf("git status names hidden README.md to the planner: %q", out)
						}
						name := "README.extra"
						if scenario == "hidden-recreated" {
							name = "README.md"
						}
						if scenario != "hide" {
							if err := os.WriteFile(filepath.Join(task.Dir, name), []byte("hidden change"), 0o644); err != nil {
								problem = err
							}
						}
					case "moved":
						git(t, task.Dir, "add", "--", ".")
						git(t, task.Dir, "commit", "-m", "planner commit")
					case "ignore":
						if err := os.Remove(filepath.Join(task.Dir, ".hrn", ".gitignore")); err != nil {
							problem = err
						}
					case "ignore-edited":
						if err := os.WriteFile(filepath.Join(task.Dir, ".hrn", ".gitignore"), []byte("other\n"), 0o644); err != nil {
							problem = err
						}
					}
					return agent.Result{Status: agent.StatusOK}
				}}})
				implement := func(task agent.Task, file string) agent.Result {
					data, err := os.ReadFile(filepath.Join(task.Dir, ".hrn", "plan.md"))
					if err != nil || string(data) != "the plan" || !strings.Contains(task.Prompt, "implement the plan in .hrn/plan.md") {
						problem = fmt.Errorf("implementation got plan %q (%v), prompt %q", data, err, task.Prompt)
					}
					if task.Mode != agent.ModeYolo {
						problem = fmt.Errorf("planner options reached the implementer")
					}
					if task.OriginalPrompt != "implement subject" {
						problem = fmt.Errorf("original prompt changed: %q", task.OriginalPrompt)
					}
					if file != "" {
						if err := os.WriteFile(filepath.Join(task.Dir, file), []byte("implemented"), 0o644); err != nil {
							problem = err
						}
					}
					return agent.Result{Status: agent.StatusOK}
				}
				agent.Register(stub{"wb-implement", func(_ context.Context, task agent.Task) agent.Result {
					if task.Model != "implementation-model" || task.Effort != "low" {
						problem = fmt.Errorf("planner options reached the implementer")
					}
					switch scenario {
					case "locked", "recreated":
						return implement(task, plannedTest)
					case "report":
						return implement(task, "README.md")
					case "protect-both":
						implement(task, "README.md")
						return implement(task, plannedTest)
					case "reset":
						git(t, task.Dir, "reset", "--hard", base)
						return implement(task, "")
					case "staged-plan":
						git(t, task.Dir, "add", "-f", "--", ".hrn/plan.md")
						return implement(task, "implementation.go")
					case "noop":
						return implement(task, "")
					case "retry", "continued":
						implement(task, "discard-me")
						if err := os.Remove(filepath.Join(task.Dir, ".hrn", "plan.md")); err != nil {
							problem = err
						}
						if scenario == "continued" {
							return agent.Result{Status: agent.StatusOK, Final: "needs repair"}
						}
						return agent.Result{Status: agent.StatusError, Error: "retry me"}
					default:
						return implement(task, "implementation.go")
					}
				}})
				var retryBase string
				agent.Register(stub{"wb-plan-retry", func(_ context.Context, task agent.Task) agent.Result {
					retryBase = git(t, task.Dir, "rev-parse", "HEAD")
					if _, err := os.Stat(filepath.Join(task.Dir, "discard-me")); scenario == "retry" && !os.IsNotExist(err) || scenario == "continued" && err != nil {
						problem = fmt.Errorf("carry-on file: %v", err)
					}
					result := implement(task, "implementation.go")
					result.Final = "fixed"
					return result
				}})
				if scenario == "recreated" {
					if err := os.WriteFile(filepath.Join(dir, plannedTest), []byte("original"), 0o644); err != nil {
						t.Fatal(err)
					}
					git(t, dir, "--literal-pathspecs", "add", plannedTest)
					git(t, dir, "commit", "-m", "original test")
				}
				task := Task{ID: "one", Prompt: "implement subject"}
				if scenario == "continued" {
					task.Expect = "^fixed$"
				}
				spec := Spec{Dir: dir, Worktrees: mode, Backend: "wb-implement",
					Options: agent.Options{Mode: agent.ModeYolo, Model: "implementation-model", Effort: "low"},
					Plan:    &PlanSpec{Backend: planner, Model: "planner-model", Effort: "high", Prompt: "extra guidance"},
					Tasks:   []Task{task}}
				if scenario == "retry" || scenario == "continued" {
					spec.Retry = []string{"wb-plan-retry"}
				}
				if scenario == "report" {
					spec.Protect = []string{"README.md"}
				}
				if scenario == "hide" || scenario == "hidden-new" || scenario == "hidden-recreated" {
					spec.Hide = []string{"README.*"}
				}
				if scenario == "hidden-restore" {
					spec.Hide = []string{"sub/*"}
				}
				if scenario == "protect" {
					spec.Protect, spec.ProtectMode = []string{"**/*_test.go"}, ProtectFail
				}
				if scenario == "protect-both" {
					spec.Protect, spec.ProtectMode = []string{"README.*"}, ProtectFail
				}
				var info []string
				var notices []string
				res, err := Run(context.Background(), spec, func(e Event) {
					notices = append(notices, e.Text)
					if e.Kind == "info" {
						info = append(info, e.Text)
					}
				})
				if err != nil || problem != nil {
					t.Fatalf("batch error %v, backend error %v", err, problem)
				}
				got := res.Tasks[0]
				p := got.Plan
				if calls != 1 || p == nil || p.Backend != planner || p.RunID == "" {
					t.Fatalf("planner ran %d times, plan = %+v", calls, p)
				}
				if _, err := runlog.Load(p.RunID); err != nil {
					t.Fatal(err)
				}
				saved, err := LoadResult(res.ID)
				if err != nil || saved.Tasks[0].Plan == nil || saved.Tasks[0].Plan.RunID != p.RunID {
					t.Fatalf("saved plan: %+v, %v", saved.Tasks, err)
				}
				events, err := flow.Read(FlowPath(res.ID))
				if err != nil {
					t.Fatal(err)
				}
				var steps []flow.Event
				attemptSeq := int64(0)
				for _, e := range events {
					if e.Step == TaskStep("one")+"/plan" {
						steps = append(steps, e)
					}
					if e.Step == AttemptStep("one", 1) && e.Status == flow.StatusStarted {
						attemptSeq = e.Seq
					}
				}
				if len(steps) != 2 || steps[0].Status != flow.StatusStarted || !steps[1].Status.Done() ||
					steps[0].Run != p.RunID || steps[1].Run != p.RunID || attemptSeq != 0 && steps[1].Seq >= attemptSeq ||
					!strings.Contains(strings.Join(info, "\n"), p.RunID) {
					t.Fatalf("plan events %+v, info %v", steps, info)
				}
				failures := map[string]string{
					"failed": "planner crashed", "missing": "reading .hrn/plan.md", "blank": "is empty",
					"hidden-new": "README.extra", "hidden-recreated": "README.md", "moved": "planner moved HEAD or the task branch",
					"ignore": "Git change under .hrn/", "ignore-edited": "Git change under .hrn/", "symlink": "must be a regular file",
					"hidden-restore": "putting the hidden files back", "dotdir-link": "plain directory",
				}
				if want, failure := failures[scenario]; failure {
					if got.Status != StatusError || len(got.Attempts) != 0 || p.Commit != "" ||
						!strings.Contains(p.Error, want) || !strings.HasPrefix(got.Error, "plan stage: ") {
						t.Fatalf("failed plan: %+v, %+v", got, p)
					}
					switch scenario {
					case "failed":
						if got.Commit != "" || git(t, dir, "rev-parse", got.Branch) != base {
							t.Fatalf("planner failure without edits created a commit: %+v", got)
						}
					case "hidden-restore":
						if got.Commit != "" || git(t, dir, "rev-parse", got.Branch) != base || strings.Contains(got.Error, "saving failed plan") {
							t.Fatalf("a tree missing its hidden files was committed: %+v", got)
						}
						if mode == WorktreesSlots && !strings.Contains(got.Error, "slot 1 kept") {
							t.Fatalf("a slot missing its hidden files was given back: %+v", got)
						}
					case "dotdir-link":
						if names, err := os.ReadDir(outside); err != nil || len(names) != 1 || names[0].Name() != "plan.md" {
							t.Fatalf("plan stage wrote outside the worktree: %v, %v", names, err)
						}
					case "missing", "blank", "ignore", "ignore-edited", "hidden-recreated", "symlink":
						if got.Commit == "" || git(t, dir, "rev-parse", got.Branch) != got.Commit ||
							git(t, dir, "show", "-s", "--format=%s", got.Commit) != "one: plan (failed)" ||
							git(t, dir, "diff", "--name-only", base, got.Commit) != plannedTest {
							t.Fatalf("failed plan work was not preserved: %+v", got)
						}
						if mode == WorktreesSlots && (strings.Contains(got.Error, "slot 1 kept") ||
							git(t, got.Worktree, "rev-parse", "HEAD") != base) {
							t.Fatalf("failed plan slot was not released: %+v", got)
						}
					}
					return
				}
				if p.Commit == "" || !slices.Equal(p.Files, []string{plannedTest}) {
					t.Fatalf("plan record: %+v", p)
				}
				if git(t, dir, "show", "-s", "--format=%s", p.Commit) != "one: plan" {
					t.Fatalf("wrong plan commit %s", p.Commit)
				}
				switch scenario {
				case "protect":
					if got.Status != StatusPass || !slices.Equal(p.Protected, []string{plannedTest}) ||
						!slices.Equal(saved.Tasks[0].Plan.Protected, p.Protected) ||
						!strings.Contains(p.Summary(), plannedTest) ||
						!slices.Contains(notices, "! protected files changed: "+plannedTest) {
						t.Fatalf("planner protection: %+v, task %s, notices %v", p, got.Status, notices)
					}
				case "protect-both":
					a := got.Attempts[0]
					if got.Status != StatusFail || len(a.Gates) != 1 || !a.Gates[0].Guard || a.Gates[0].ExitCode != 1 ||
						a.Gates[0].Command != "protect README.* "+plannedTest ||
						!strings.Contains(a.Gates[0].Output, "README.md\n"+plannedTest) {
						t.Fatalf("combined guard: %+v, task %s", a, got.Status)
					}
				case "reset":
					if got.Status != StatusError || len(got.Attempts) != 1 ||
						!strings.Contains(got.Error, "does not contain the base") || got.Commit != p.Commit {
						t.Fatalf("reset dropped the plan commit: %+v", got)
					}
				case "locked", "recreated":
					if got.Status != StatusFail || len(got.Attempts) != 1 || len(got.Attempts[0].Gates) != 1 || !got.Attempts[0].Gates[0].Guard {
						t.Fatalf("expected a protect failure: %+v", got)
					}
				case "noop":
					if got.Status != StatusPass || got.Commit != p.Commit {
						t.Fatalf("expected the plan commit on pass: %+v", got)
					}
				case "staged-plan":
					if got.Status != StatusError || !strings.Contains(got.Error, "plan file must stay untracked") || git(t, dir, "rev-parse", got.Branch) != p.Commit {
						t.Fatalf("staging the ignored plan file must not create an attempt commit: %+v", got)
					}
				default:
					if got.Status != StatusPass || got.Commit == p.Commit || !strings.Contains(git(t, dir, "rev-list", got.Commit), p.Commit) {
						t.Fatalf("expected implementation on top of plan: %+v", got)
					}
				}
				if scenario == "retry" && (len(got.Attempts) != 2 || retryBase != p.Commit) {
					t.Fatalf("retry started at %s, plan commit is %s, attempts = %d", retryBase, p.Commit, len(got.Attempts))
				}
				if scenario == "report" && !slices.Equal(got.Attempts[0].Protected, []string{"README.md"}) {
					t.Fatalf("report protection was lost: %+v", got.Attempts[0])
				}
			})
		}
	}
}

func TestCanceledPlannerPreservesWork(t *testing.T) {
	dir := initRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agent.Register(stub{"wb-canceled-planner", func(ctx context.Context, task agent.Task) agent.Result {
		if err := os.WriteFile(filepath.Join(task.Dir, plannedTest), []byte("planned"), 0o644); err != nil {
			t.Error(err)
		}
		cancel()
		<-ctx.Done()
		return agent.Result{Status: agent.StatusCanceled, Error: ctx.Err().Error()}
	}})
	res, err := Run(ctx, Spec{Dir: dir, Backend: "wb-ok", Plan: &PlanSpec{Backend: "wb-canceled-planner"},
		Tasks: []Task{{ID: "one", Prompt: "do it"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := res.Tasks[0]
	if got.Status != StatusCanceled || !strings.HasPrefix(got.Error, "plan stage: ") ||
		got.Plan == nil || got.Plan.Commit != "" || got.Commit == "" || len(got.Attempts) != 0 ||
		strings.Contains(got.Error, "slot 1 kept") {
		t.Fatalf("canceled plan: %+v", got)
	}
}

func TestPlanFileRemovedBeforeSlotReuse(t *testing.T) {
	dir := initRepo(t)
	agent.Register(stub{"wb-slot-planner", func(_ context.Context, task agent.Task) agent.Result {
		if err := os.WriteFile(filepath.Join(task.Dir, ".hrn", "plan.md"), []byte("plan"), 0o644); err != nil {
			t.Error(err)
		}
		return agent.Result{Status: agent.StatusOK}
	}})
	agent.Register(stub{"wb-slot-implement", func(_ context.Context, task agent.Task) agent.Result {
		if task.OriginalPrompt == "skip planning" {
			if _, err := os.Lstat(filepath.Join(task.Dir, ".hrn", "plan.md")); !os.IsNotExist(err) {
				t.Errorf("unplanned task found a stale plan: %v", err)
			}
		}
		return agent.Result{Status: agent.StatusOK}
	}})
	res, err := Run(context.Background(), Spec{Dir: dir, Backend: "wb-slot-implement", Worktrees: WorktreesSlots,
		Parallel: 1, Plan: &PlanSpec{Backend: "wb-slot-planner"}, Tasks: []Task{
			{ID: "first", Prompt: "plan it"}, {ID: "second", Prompt: "skip planning", Plan: &PlanSpec{Off: true}},
		}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	first, second := res.Tasks[0], res.Tasks[1]
	if first.Status != StatusPass || second.Status != StatusPass || first.Plan == nil || second.Plan != nil ||
		first.Slot == 0 || first.Worktree != second.Worktree {
		t.Fatalf("tasks did not share a slot: %+v", res.Tasks)
	}
}

func TestFlowOfRebuildsSavedPlan(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	res := Result{ID: "plan-flow", Tasks: []TaskResult{{ID: "one", Status: StatusPass,
		Plan:     &PlanResult{Backend: "planner", RunID: "plan-run", Result: agent.Result{Status: agent.StatusOK}},
		Attempts: []Attempt{{Backend: "implementer", RunID: "attempt-run", Result: agent.Result{Status: agent.StatusOK}}}}}}
	if err := SaveResult(res); err != nil {
		t.Fatal(err)
	}
	saved, err := LoadResult(res.ID)
	if err != nil {
		t.Fatal(err)
	}
	var plan []flow.Status
	for _, e := range FlowOf(saved, nil) {
		if e.Step == AttemptStep("one", 1) {
			break
		}
		if e.Step == TaskStep("one")+"/plan" && e.Parent == TaskStep("one") && e.Run == "plan-run" {
			plan = append(plan, e.Status)
		}
	}
	if !slices.Equal(plan, []flow.Status{flow.StatusStarted, flow.StatusOK}) {
		t.Fatalf("rebuilt plan statuses before attempt: %v", plan)
	}
}

func TestPlanSpecValidation(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	for _, tc := range []struct {
		name       string
		spec, task *PlanSpec
		retryK     int
		want       string
	}{
		{"unknown backend", &PlanSpec{Backend: "not-a-backend"}, nil, 0, "unknown backend"},
		{"missing backend", &PlanSpec{}, nil, 0, "backend"},
		{"invalid effort", nil, &PlanSpec{Backend: "wb-ok", Effort: "invalid"}, 0, "effort"},
		{"best of k", &PlanSpec{Backend: "wb-ok"}, nil, 2, "retry_k"},
		{"off", &PlanSpec{Backend: "wb-ok"}, &PlanSpec{Off: true}, 2, ""},
		{"replace", &PlanSpec{Backend: "wb-ok"}, &PlanSpec{Prompt: "replacement"}, 0, "backend"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := Spec{Backend: "wb-ok", Plan: tc.spec, RetryK: tc.retryK, Tasks: []Task{{Prompt: "do it", Plan: tc.task}}}
			err := spec.normalize()
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("normalize = %v, want %q", err, tc.want)
			}
			if tc.name == "unknown backend" && !strings.HasPrefix(err.Error(), "plan: ") {
				t.Fatalf("normalize = %v, want plan prefix", err)
			}
		})
	}
}

func TestPlanSpecRefusesDisabledBackend(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	if err := prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: []string{"codex"}}); err != nil {
		t.Fatal(err)
	}
	spec := Spec{Backend: "codex", Plan: &PlanSpec{Backend: "api"}, Tasks: []Task{{Prompt: "do it"}}}
	if err := spec.normalize(); err == nil || !strings.Contains(err.Error(), "plan: backend api is disabled") {
		t.Fatalf("normalize = %v", err)
	}
}

func TestLoadBatchRecordBeforePlan(t *testing.T) {
	var res Result
	if err := json.Unmarshal([]byte(`{"tasks":[{"id":"one","status":"pass","attempts":[]}]}`), &res); err != nil || len(res.Tasks) != 1 || res.Tasks[0].Plan != nil || res.Tasks[0].Status != StatusPass {
		t.Fatalf("old result = %+v, %v", res, err)
	}
}
