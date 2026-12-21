package batch

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/prefs"
	"github.com/cristiangirlea/harness/internal/runlog"
)

// gatedStub stands in for a real backend under its name, with what that backend says it can do.
type gatedStub struct {
	stub
	caps agent.Capabilities
}

func (g gatedStub) Capabilities() agent.Capabilities { return g.caps }

// standInFor replaces the named backends, so none can start, and returns the purpose, model and effort of each one's runs.
func standInFor(t *testing.T, names ...string) func(name string) []string {
	t.Helper()
	var mu sync.Mutex
	ran := map[string][]string{}
	for _, name := range names {
		original, err := agent.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		agent.Register(gatedStub{stub{name, func(_ context.Context, task agent.Task) agent.Result {
			mu.Lock()
			ran[name] = append(ran[name], task.Purpose+":"+task.Model+":"+task.Effort)
			mu.Unlock()
			if task.Purpose == "plan" {
				return agent.Result{Status: agent.StatusOK, Final: `["PASS one", "two"]`}
			}
			if strings.Contains(task.Prompt, "PASS") {
				_ = os.WriteFile(filepath.Join(task.Dir, "pass.txt"), []byte("pass"), 0o644)
			}
			return agent.Result{Status: agent.StatusOK, Final: "done"}
		}}, agent.BackendCapabilities(original)})
		t.Cleanup(func() { agent.Register(original) })
	}
	return func(name string) []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), ran[name]...)
	}
}

func TestSpecRefusesStepsTheCommandGateAlwaysRefuses(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	gate, k := []string{"true"}, 2
	plan := func(name string) *PlanSpec { return &PlanSpec{Backend: name} }
	for _, tc := range []struct {
		name string
		spec Spec
		task Task
		want string
	}{
		{"claude planner", Spec{Backend: "claude", Plan: plan("claude")}, Task{}, "plan: the claude backend"},
		{"codex planner on a task", Spec{Backend: "claude"}, Task{Plan: plan("codex")}, "plan: the codex backend"},
		{"planner on a backend with no gate", Spec{Backend: "claude", Plan: plan("gemini")}, Task{}, "plan: the gemini backend"},
		{"api planner", Spec{Backend: "claude", Plan: plan("api")}, Task{}, ""},
		{"planner off for the task", Spec{Backend: "claude", Plan: plan("claude")}, Task{Plan: &PlanSpec{Off: true}}, ""},
		{"retry_k on claude", Spec{Backend: "claude", RetryK: k, Gate: gate}, Task{}, "retry_k: the claude backend"},
		{"retry_k with no gate to fail", Spec{Backend: "claude", RetryK: k}, Task{}, ""},
		{"retry_k with only expect", Spec{Backend: "claude", RetryK: k}, Task{Expect: "done"}, "retry_k: the claude backend"},
		{"retry_k with a failing protect", Spec{Backend: "claude", RetryK: k, Protect: []string{"a"}, ProtectMode: ProtectFail}, Task{}, "retry_k: the claude backend"},
		{"retry_k with a reporting protect", Spec{Backend: "claude", RetryK: k, Protect: []string{"a"}}, Task{}, ""},
		{"retry_k on a codex task", Spec{Backend: "api"}, Task{Backend: "codex", RetryK: 3, Gate: gate}, "retry_k: the codex backend"},
		{"retry_k on api", Spec{Backend: "api", RetryK: k, Gate: gate}, Task{}, ""},
		{"the last retry proposes", Spec{Backend: "claude", RetryK: k, Gate: gate, Retry: []string{"claude", "api"}}, Task{}, ""},
		{"the last retry cannot propose", Spec{Backend: "api", RetryK: k, Gate: gate, Retry: []string{"codex"}}, Task{}, "retry_k: the codex backend"},
		{"a task's own retry list", Spec{Backend: "claude", RetryK: k, Gate: gate, Retry: []string{"api"}}, Task{Retry: []string{"claude"}}, "retry_k: the claude backend"},
	} {
		for _, gated := range []bool{true, false} {
			for _, onTask := range []bool{false, true} {
				spec, task := tc.spec, tc.task
				task.ID, task.Prompt = "one", "do it"
				if spec.Mode = agent.ModeYolo; onTask {
					task.Options.Gate = gated
				} else {
					spec.Options.Gate = gated
				}
				spec.Tasks = []Task{task}
				err := spec.normalize()
				if !gated || tc.want == "" {
					if err != nil {
						t.Errorf("%s, gated=%t: %v", tc.name, gated, err)
					}
					continue
				}
				if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "task one") || !strings.Contains(err.Error(), "command_gate") {
					t.Errorf("%s, gate on the task=%t: normalize = %v, want %q", tc.name, onTask, err, tc.want)
				}
			}
		}
	}
}

func TestGatedRetryKIsJudgedOnTheEnabledRetries(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	for _, tc := range []struct {
		enabled, retry []string
		refused        bool
	}{
		{[]string{"claude", "api"}, []string{"api", "codex"}, false},
		{[]string{"claude", "codex"}, []string{"codex", "api"}, true},
	} {
		if err := prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: tc.enabled}); err != nil {
			t.Fatal(err)
		}
		spec := Spec{Backend: "claude", Retry: tc.retry, RetryK: 2, Gate: []string{"true"}, Options: agent.Options{Mode: agent.ModeYolo, Gate: true}, Tasks: []Task{{Prompt: "do it"}}}
		if err := spec.normalize(); (err != nil) != tc.refused || err != nil && !strings.Contains(err.Error(), "retry_k: the codex backend") {
			t.Errorf("enabled %v, retry %v: normalize = %v, want refused=%t", tc.enabled, tc.retry, err, tc.refused)
		}
	}
}

func TestGatedBestOfKOnARoutedBackendIsRefusedBeforeItRuns(t *testing.T) {
	dir := initRepo(t) // sets the HRN_HOME the preferences below go to
	installCommandGate(t)
	ran := standInFor(t, "claude", "codex", "api")
	if err := prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: []string{"codex"}}); err != nil {
		t.Fatal(err)
	}
	res, err := Run(context.Background(), Spec{Dir: dir, Options: agent.Options{Mode: agent.ModeYolo, Gate: true}, RetryK: 2,
		Gate: []string{"test -f pass.txt"}, Tasks: []Task{{ID: "one", Prompt: "work"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if tr := res.Tasks[0]; tr.Status == StatusPass || len(tr.Attempts) != 0 || !strings.Contains(tr.Error, "retry_k: the codex backend") {
		t.Errorf("task = %+v, want it refused before an attempt", tr)
	}
	for _, name := range []string{"claude", "codex", "api"} {
		if got := ran(name); len(got) != 0 {
			t.Errorf("%s ran %q", name, got)
		}
	}
}

func TestGatedBestOfKStillWorksWhenTheLastBackendCanPropose(t *testing.T) {
	installCommandGate(t)
	ran := standInFor(t, "claude", "api")
	res, err := Run(context.Background(), Spec{Dir: initRepo(t), Backend: "claude", Retry: []string{"api"}, Options: agent.Options{Mode: agent.ModeYolo, Gate: true, Model: "a-claude-model", Effort: "high"},
		RetryK: 2, Gate: []string{"test -f pass.txt"}, Tasks: []Task{{ID: "one", Prompt: "work"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The candidates run on claude alone, which must not be judged as a proposer.
	if tr := res.Tasks[0]; tr.Status != StatusPass || len(tr.Candidates) != 2 {
		t.Errorf("task = %+v, want a passing candidate; claude ran %q, api ran %q", tr, ran("claude"), ran("api"))
	}
	if got := strings.Join(ran("api"), " "); got != ":: plan::" {
		t.Errorf("api ran %q, want its retry and the proposals without claude's model and effort", got)
	}
}
