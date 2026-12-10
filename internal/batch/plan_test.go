package batch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
		for _, scenario := range []string{"commit", "noop", "locked", "recreated", "report", "retry", "continued", "staged-plan", "failed", "missing", "blank"} {
			t.Run(mode+"/"+scenario, func(t *testing.T) {
				dir := initRepo(t)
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
					if scenario != "missing" {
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
				var info []string
				res, err := Run(context.Background(), spec, func(e Event) {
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
				switch scenario {
				case "failed", "missing", "blank":
					if got.Status != StatusError || len(got.Attempts) != 0 || p.Error == "" || !strings.Contains(got.Error, "plan") {
						t.Fatalf("failed plan: %+v, %+v", got, p)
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

func TestPlanSpecValidation(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	for _, tc := range []struct {
		name       string
		spec, task *PlanSpec
		retryK     int
		want       string
	}{
		{"unknown backend", &PlanSpec{Backend: "not-a-backend"}, nil, 0, "plan"},
		{"missing backend", &PlanSpec{}, nil, 0, "backend"},
		{"invalid effort", nil, &PlanSpec{Backend: "wb-ok", Effort: "invalid"}, 0, "effort"},
		{"best of k", &PlanSpec{Backend: "wb-ok"}, nil, 2, "retry_k"},
		{"off", &PlanSpec{Backend: "wb-ok"}, &PlanSpec{Off: true}, 2, ""},
		{"replace", &PlanSpec{Backend: "wb-ok"}, &PlanSpec{Prompt: "replacement"}, 0, "backend"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := Spec{Backend: "wb-ok", Plan: tc.spec, RetryK: tc.retryK, Tasks: []Task{{Prompt: "do it", Plan: tc.task}}}
			if err := spec.normalize(); tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("normalize = %v, want %q", err, tc.want)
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
