package batch

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/followup"
	"github.com/cristiangirlea/harness/internal/limits"
	"github.com/cristiangirlea/harness/internal/prefs"
	"github.com/cristiangirlea/harness/internal/resolve"
	"github.com/cristiangirlea/harness/internal/runlog"
)

// standIn puts stubs in place of claude and codex for one test, so no real CLI
// can run. codex writes half the work and reaches its limit; claude writes the
// rest and finishes.
func standIn(t *testing.T) {
	t.Helper()
	// A key in the environment would keep the partner from standing in.
	for _, name := range append(followup.MeteredEnv("claude"), followup.MeteredEnv("codex")...) {
		t.Setenv(name, "")
	}
	for _, s := range []stub{
		{"codex", func(_ context.Context, task agent.Task) agent.Result {
			_ = os.WriteFile(filepath.Join(task.Dir, "half.txt"), []byte("first half\n"), 0o644)
			return agent.Result{Backend: "codex", Status: agent.StatusLimited, Error: "You've hit your usage limit.",
				Final: "Wrote the first half.", LimitResets: time.Now().Add(time.Hour)}
		}},
		{"claude", func(_ context.Context, task agent.Task) agent.Result {
			_ = os.WriteFile(filepath.Join(task.Dir, "done.txt"), []byte("second half\n"), 0o644)
			return agent.Result{Backend: "claude", Status: agent.StatusOK, Final: "finished", Turns: 1}
		}},
	} {
		orig, err := agent.Get(s.name)
		if err != nil {
			t.Fatal(err)
		}
		agent.Register(s)
		t.Cleanup(func() { agent.Register(orig) })
	}
}

func TestALimitedAttemptIsCarriedOnInTheSameWorktree(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	res, events := run(t, Spec{Dir: dir, Backend: "codex", Options: agent.Options{Model: "gpt-5.5"},
		Gate:  []string{"test -f half.txt && test -f done.txt"},
		Tasks: []Task{{ID: "halves", Prompt: "write both halves"}}})
	tr := res.Tasks[0]
	if tr.Status != StatusPass || len(tr.Attempts) != 2 {
		t.Fatalf("task = %+v", tr)
	}
	a1, a2 := tr.Attempts[0], tr.Attempts[1]
	if a1.Backend != "codex" || a1.Result.Status != agent.StatusLimited || len(a1.Gates) != 0 {
		t.Errorf("attempt 1: %s %s, %d gates", a1.Backend, a1.Result.Status, len(a1.Gates))
	}
	if a2.Backend != "claude" || !a2.Continued || a2.SwitchedFrom != "codex" {
		t.Errorf("attempt 2: %s, continued %v, switched from %q", a2.Backend, a2.Continued, a2.SwitchedFrom)
	}
	for _, want := range []string{"write both halves", "attempt 1 on codex", "usage limit", "committed on the current branch", "Wrote the first half."} {
		if !strings.Contains(a2.Prompt, want) {
			t.Errorf("attempt 2 prompt is missing %q:\n%s", want, a2.Prompt)
		}
	}
	rec, err := runlog.Load(a2.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Continues != a1.RunID {
		t.Errorf("run %s continues %q, want the limited run %s", a2.RunID, rec.Continues, a1.RunID)
	}
	if rec.Task.Model != "" {
		t.Errorf("model = %q: codex's model means nothing to claude", rec.Task.Model)
	}
	if n := git(t, dir, "rev-list", "--count", res.Base+"..hrn/halves"); n != "2" {
		t.Errorf("commits above base = %s, want both attempts' work", n)
	}
	if retries := eventTexts(events, "retry"); !strings.Contains(retries, "claude") || !strings.Contains(retries, "usage limit") {
		t.Errorf("retry events = %q, want the switch named", retries)
	}
	if limits.Until("codex", time.Now()).IsZero() {
		t.Error("codex's limit was not remembered")
	}
}

func TestAttemptTurnDefaultRecordedAndAnnounced(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	got := -1
	agent.Register(stub{"claude", func(_ context.Context, task agent.Task) agent.Result {
		got = task.MaxTurns
		return agent.Result{Backend: "claude", Status: agent.StatusOK}
	}})
	res, events := run(t, Spec{Dir: dir, Backend: "claude", Tasks: []Task{{Prompt: "work", Purpose: "review"}}})
	rec := firstRun(t, res.Tasks[0])
	if got != 30 || rec.Task.MaxTurns != 30 || !strings.Contains(eventTexts(events, "info"), resolve.TurnDefaultInfo) {
		t.Fatalf("backend=%d record=%d events=%v", got, rec.Task.MaxTurns, events)
	}
	logged, err := runlog.Events(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range logged {
		found = found || e.Kind == agent.EventInfo && e.Text == resolve.TurnDefaultInfo
	}
	if !found {
		t.Fatal("default event not recorded")
	}
}

func TestALeanClaudeAttemptCarriesOnToCodexWithoutLean(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	agent.Register(leanStub{stub{"claude", func(context.Context, agent.Task) agent.Result {
		return agent.Result{Backend: "claude", Status: agent.StatusLimited, Error: "You've hit your usage limit."}
	}}})
	agent.Register(stub{"codex", func(context.Context, agent.Task) agent.Result {
		return agent.Result{Backend: "codex", Status: agent.StatusOK, Final: "finished", Turns: 1}
	}})
	res, _ := run(t, Spec{Dir: dir, Backend: "claude", Tasks: []Task{{Prompt: "finish the work"}}})
	tr := res.Tasks[0]
	if tr.Status != StatusPass || len(tr.Attempts) != 2 {
		t.Fatalf("task = %+v, want a limited claude attempt followed by codex", tr)
	}
	a1, a2 := tr.Attempts[0], tr.Attempts[1]
	if a1.Backend != "claude" || a1.Result.Status != agent.StatusLimited {
		t.Fatalf("first attempt = %+v, want limited claude", a1)
	}
	if rec := firstRun(t, tr); !rec.Task.IsLean() {
		t.Fatal("the claude attempt must record the batch's lean default")
	}
	if a2.Backend != "codex" || !a2.Continued || a2.SwitchedFrom != "claude" {
		t.Fatalf("second attempt = %+v, want a carry-on on codex", a2)
	}
	rec, err := runlog.Load(a2.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Continues != a1.RunID || rec.Result.Backend != "codex" {
		t.Errorf("codex record must continue the limited claude run: %+v", rec)
	}
	if rec.Task.Lean != nil {
		t.Errorf("codex record must leave lean unset, got %v", rec.Task.Lean)
	}
}

func TestACarryOnDoesNotUseUpARetry(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	// claude's half does not pass the gate; wb-ok, the one retry, writes it.
	res, _ := run(t, Spec{Dir: dir, Backend: "codex", Retry: []string{"wb-ok"},
		Gate:  []string{"test -f out.txt"},
		Tasks: []Task{{ID: "three", Prompt: "p"}}})
	tr := res.Tasks[0]
	var got []string
	for _, a := range tr.Attempts {
		got = append(got, a.Backend)
	}
	if tr.Status != StatusPass || strings.Join(got, ",") != "codex,claude,wb-ok" {
		t.Fatalf("status %s, attempts %v, want codex, its carry-on on claude, then the retry", tr.Status, got)
	}
}

func TestAnAttemptMeantForALimitedBackendStartsOnItsPartner(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	_ = limits.Note("codex", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)})
	res, events := run(t, Spec{Dir: dir, Backend: "codex", Options: agent.Options{Model: "gpt-5.5"},
		Tasks: []Task{{ID: "moved", Prompt: "p"}}})
	tr := res.Tasks[0]
	if tr.Status != StatusPass || len(tr.Attempts) != 1 {
		t.Fatalf("task = %+v", tr)
	}
	if a := tr.Attempts[0]; a.Backend != "claude" || a.SwitchedFrom != "codex" {
		t.Errorf("attempt on %s switched from %q", a.Backend, a.SwitchedFrom)
	}
	if rec := firstRun(t, tr); rec.Task.Model != "" {
		t.Errorf("model = %q, want none for claude", rec.Task.Model)
	}
	if s := eventTexts(events, "switch"); !strings.Contains(s, "codex is at its usage limit") {
		t.Errorf("switch events = %q", s)
	}
}

func TestAnAttemptOnAnotherModelStaysOnItsBackend(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	limited := agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour), LimitModel: "Fable"}
	if err := limits.Note("claude", limited); err != nil {
		t.Fatal(err)
	}
	res, _ := run(t, Spec{Dir: dir, Backend: "claude", Options: agent.Options{Model: "sonnet"},
		Tasks: []Task{{ID: "same-backend", Prompt: "p"}}})
	tr := res.Tasks[0]
	if tr.Status != StatusPass || len(tr.Attempts) != 1 || tr.Attempts[0].Backend != "claude" {
		t.Fatalf("task = %+v, want one claude attempt", tr)
	}
	if rec := firstRun(t, tr); rec.Task.Model != "sonnet" {
		t.Errorf("model = %q, want sonnet", rec.Task.Model)
	}
}

func TestARoutedAttemptMovedByALimitDropsTheRoutedChoice(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	_ = limits.Note("codex", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)})
	if err := os.WriteFile(filepath.Join(runlog.Home(), "route.json"), []byte(`{"implement":{"backend":"codex","model":"routed","effort":"medium","eval":"e1"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	res, _ := run(t, Spec{Dir: dir, Tasks: []Task{{ID: "moved", Prompt: "Implement a widget"}}})
	tr := res.Tasks[0]
	if len(tr.Attempts) != 1 || tr.Attempts[0].Backend != "claude" || tr.Attempts[0].SwitchedFrom != "codex" {
		t.Fatalf("attempts = %+v, want one moved from codex to claude", tr.Attempts)
	}
	if rec := firstRun(t, tr); rec.Task.Model != "" || rec.Task.Effort != "" || rec.RoutedBy != nil {
		t.Errorf("moved attempt kept model %q, effort %q, routed by %+v", rec.Task.Model, rec.Task.Effort, rec.RoutedBy)
	}
}

func TestARoutedAttemptMovedByALimitUsesThePartnersFallbackRow(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	_ = limits.Note("codex", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)})
	if err := os.WriteFile(filepath.Join(runlog.Home(), "route.json"), []byte(`{"implement":{"backend":"codex","model":"routed","effort":"medium","eval":"e1",
		"fallbacks":[{"backend":"claude","model":"second","effort":"low","eval":"e2"}]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	res, _ := run(t, Spec{Dir: dir, Tasks: []Task{{ID: "moved", Prompt: "Implement a widget"}}})
	tr := res.Tasks[0]
	if len(tr.Attempts) != 1 || tr.Attempts[0].Backend != "claude" || tr.Attempts[0].SwitchedFrom != "codex" {
		t.Fatalf("attempts = %+v, want one moved from codex to claude", tr.Attempts)
	}
	rec := firstRun(t, tr)
	if rec.Task.Model != "second" || rec.Task.Effort != "low" || rec.RoutedBy == nil || !rec.RoutedBy.Fallback || rec.RoutedBy.Eval != "e2" {
		t.Errorf("moved attempt ran model %q, effort %q, routed by %+v", rec.Task.Model, rec.Task.Effort, rec.RoutedBy)
	}
}

func TestARoutedAttemptThatReachesItsLimitIsCarriedOnWithThePartnersFallbackRow(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	if err := os.WriteFile(filepath.Join(runlog.Home(), "route.json"), []byte(`{"implement":{"backend":"codex","model":"routed","effort":"medium","eval":"e1",
		"fallbacks":[{"backend":"claude","model":"second","effort":"low","eval":"e2"}]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	res, _ := run(t, Spec{Dir: dir, Tasks: []Task{{ID: "carried", Prompt: "Implement a widget"}}})
	tr := res.Tasks[0]
	if len(tr.Attempts) != 2 || tr.Attempts[0].Result.Status != agent.StatusLimited || tr.Attempts[1].Backend != "claude" || tr.Attempts[1].SwitchedFrom != "codex" {
		t.Fatalf("attempts = %+v, want codex limited and then claude carrying on", tr.Attempts)
	}
	if rec := firstRun(t, tr); rec.Task.Model != "routed" || rec.RoutedBy == nil || rec.RoutedBy.Fallback {
		t.Errorf("limited attempt ran model %q, routed by %+v", rec.Task.Model, rec.RoutedBy)
	}
	rec := firstRun(t, TaskResult{ID: tr.ID, Attempts: tr.Attempts[1:]})
	if rec.Task.Model != "second" || rec.Task.Effort != "low" || rec.RoutedBy == nil || !rec.RoutedBy.Fallback || rec.RoutedBy.Eval != "e2" {
		t.Errorf("carry-on ran model %q, effort %q, routed by %+v", rec.Task.Model, rec.Task.Effort, rec.RoutedBy)
	}
}

func TestRoutedCarryOnChecksThePartnersFallbackModel(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	limited := agent.Result{Status: agent.StatusLimited, LimitModel: "Fable", LimitResets: time.Now().Add(time.Hour)}
	if err := limits.NoteAccount("claude", "", limited, "fable"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runlog.Home(), "route.json"), []byte(`{"implement":{"backend":"codex","model":"routed",
		"fallbacks":[{"backend":"claude","model":"fable"}]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	res, events := run(t, Spec{Dir: dir, Tasks: []Task{{ID: "carried", Prompt: "Implement a widget"}}})
	tr := res.Tasks[0]
	if tr.Status != StatusFail || len(tr.Attempts) != 1 || tr.Attempts[0].Result.Status != agent.StatusLimited {
		t.Fatalf("task = %+v, want only the limited codex attempt", tr)
	}
	if got := eventTexts(events, "switch"); !strings.Contains(got, "claude is at its usage limit") {
		t.Errorf("switch events = %q, want the fallback limit", got)
	}
}

func TestASwitchedAttemptChoosesItsAccountForThePartnersFallbackModel(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	pref := prefs.Prefs{Accounts: map[string][]prefs.Account{"codex": {{Name: "first", Home: t.TempDir()}, {Name: "second", Home: t.TempDir()}}}}
	if err := prefs.Save(runlog.Home(), pref); err != nil {
		t.Fatal(err)
	}
	soon := time.Now().Add(time.Hour)
	if err := limits.NoteAccount("claude", "", agent.Result{Status: agent.StatusLimited, LimitResets: soon}, ""); err != nil {
		t.Fatal(err)
	}
	for _, account := range []string{"first", "second"} {
		if err := limits.NoteAccount("codex", account, agent.Result{Status: agent.StatusLimited, LimitModel: "Spark", LimitResets: soon}, "spark-1"); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(runlog.Home(), "route.json"), []byte(`{"implement":{"backend":"claude","model":"opus-x",
		"fallbacks":[{"backend":"codex","model":"spark-1"}]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	var codexCalls int
	agent.Register(stub{"codex", func(context.Context, agent.Task) agent.Result {
		codexCalls++
		return agent.Result{Backend: "codex", Status: agent.StatusOK}
	}})
	res, _ := run(t, Spec{Dir: dir, Tasks: []Task{{ID: "switched", Prompt: "Implement a widget"}}})
	if tr := res.Tasks[0]; codexCalls != 0 || tr.Status == StatusPass || !strings.Contains(tr.Error, "usage limit") {
		t.Fatalf("codex ran %d times, task %+v; want no codex account for the limited fallback model", codexCalls, tr)
	}
}

func TestASwitchedAttemptReadsItsFallbackRouteOnce(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	if err := limits.NoteAccount("claude", "", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)}, ""); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runlog.Home(), "route.json"), []byte(`{"implement":{"backend":"claude","model":"opus-x",
		"fallbacks":[{"backend":"codex","effort":"bogus"}]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	agent.Register(stub{"codex", func(context.Context, agent.Task) agent.Result {
		return agent.Result{Backend: "codex", Status: agent.StatusOK}
	}})
	stderr, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer stderr.Close()
	prev := os.Stderr
	os.Stderr = stderr
	defer func() { os.Stderr = prev }()
	res, _ := run(t, Spec{Dir: dir, Tasks: []Task{{ID: "switched", Prompt: "Implement a widget"}}})
	if tr := res.Tasks[0]; len(tr.Attempts) != 1 || tr.Attempts[0].Backend != "codex" {
		t.Fatalf("task = %+v, want one attempt carried to codex", tr)
	}
	data, _ := os.ReadFile(stderr.Name())
	if got := strings.Count(string(data), "ignoring the fallback route"); got != 1 {
		t.Errorf("fallback warnings = %d, want one per attempt: %q", got, data)
	}
}

func TestBatchRemembersModelLimitWithoutAReset(t *testing.T) {
	for _, same := range []bool{true, false} {
		t.Run(fmt.Sprintf("same model=%t", same), func(t *testing.T) {
			dir := initRepo(t)
			standIn(t)
			var claudeModels []string
			agent.Register(stub{"claude", func(_ context.Context, task agent.Task) agent.Result {
				claudeModels = append(claudeModels, task.Model)
				if len(claudeModels) == 1 {
					return agent.Result{Status: agent.StatusLimited, LimitModel: "Fable"}
				}
				if err := os.WriteFile(filepath.Join(task.Dir, "done.txt"), []byte("done\n"), 0600); err != nil {
					return agent.Result{Status: agent.StatusError, Error: err.Error()}
				}
				return agent.Result{Status: agent.StatusOK, Model: "opus", ModelReported: true}
			}})
			var codexCalls int
			agent.Register(stub{"codex", func(_ context.Context, task agent.Task) agent.Result {
				codexCalls++
				if !same {
					return agent.Result{Status: agent.StatusLimited}
				}
				if codexCalls == 2 {
					if err := os.WriteFile(filepath.Join(task.Dir, "done.txt"), []byte("done\n"), 0600); err != nil {
						return agent.Result{Status: agent.StatusError, Error: err.Error()}
					}
				}
				return agent.Result{Status: agent.StatusOK}
			}})
			res, events := run(t, Spec{Dir: dir, Backend: "claude", Options: agent.Options{Model: "fable"},
				Retry: []string{"claude"}, Gate: []string{"test -f done.txt"}, Tasks: []Task{{Prompt: "finish the work"}}})
			tr := res.Tasks[0]
			if tr.Status != StatusPass || len(tr.Attempts) != 3 {
				t.Fatalf("task = %+v, want three attempts and a pass", tr)
			}
			if same {
				if len(claudeModels) != 1 || !strings.Contains(eventTexts(events, "switch"), "claude reached its usage limit earlier in this task") {
					t.Errorf("claude ran models %q, switch events %q, want the Fable retry skipped", claudeModels, eventTexts(events, "switch"))
				}
			} else if len(claudeModels) != 2 || claudeModels[1] != "" || tr.Attempts[2].Result.Model != "opus" {
				t.Errorf("claude ran with model options %q, last result model %q, want Fable then default Opus", claudeModels, tr.Attempts[2].Result.Model)
			}
		})
	}
}

func TestATaskStopsWhenBothAreLimited(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	for _, name := range []string{"codex", "claude"} {
		_ = limits.Note(name, agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)})
	}
	res, _ := run(t, Spec{Dir: dir, Backend: "codex", Tasks: []Task{{ID: "none", Prompt: "p"}}})
	tr := res.Tasks[0]
	if tr.Status != StatusFail || len(tr.Attempts) != 0 {
		t.Fatalf("task = %+v, want it stopped before any agent ran", tr)
	}
	if !strings.Contains(tr.Error, "claude") || !strings.Contains(tr.Error, "codex") {
		t.Errorf("error = %q, want both named", tr.Error)
	}
}

func TestNoSwitchKeepsABatchOnItsBackend(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	res, _ := run(t, Spec{Dir: dir, Backend: "codex", Options: agent.Options{NoSwitch: true},
		Tasks: []Task{{ID: "stays", Prompt: "p"}}})
	tr := res.Tasks[0]
	if tr.Status != StatusFail || len(tr.Attempts) != 1 || tr.Attempts[0].Backend != "codex" {
		t.Fatalf("task = %+v, want one limited attempt on codex", tr)
	}
}

func TestARetryMeantForALimitedBackendRunsOnItsPartner(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	_ = limits.Note("codex", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)})
	res, _ := run(t, Spec{Dir: dir, Backend: "wb-bad", Retry: []string{"codex"},
		Tasks: []Task{{ID: "retried", Prompt: "p"}}})
	tr := res.Tasks[0]
	if tr.Status != StatusPass || len(tr.Attempts) != 2 {
		t.Fatalf("task = %+v", tr)
	}
	if a := tr.Attempts[1]; a.Backend != "claude" || a.SwitchedFrom != "codex" {
		t.Errorf("the retry ran on %s, switched from %q", a.Backend, a.SwitchedFrom)
	}
}

func TestWhenBothRunOutInATaskNothingStartsAThirdTime(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	orig, _ := agent.Get("claude")
	// The Fable wording gives no time, so only the task itself knows.
	agent.Register(stub{"claude", func(context.Context, agent.Task) agent.Result {
		return agent.Result{Backend: "claude", Status: agent.StatusLimited, Error: "You've reached your Fable limit."}
	}})
	t.Cleanup(func() { agent.Register(orig) })

	res, _ := run(t, Spec{Dir: dir, Backend: "codex", Retry: []string{"codex", "claude"},
		Tasks: []Task{{ID: "spent", Prompt: "p"}}})
	tr := res.Tasks[0]
	var got []string
	for _, a := range tr.Attempts {
		got = append(got, a.Backend)
	}
	if tr.Status != StatusFail || strings.Join(got, ",") != "codex,claude" {
		t.Fatalf("status %s, attempts %v: after both ran out, the retries are skipped", tr.Status, got)
	}
}

// With claude set to bill per token, a limited attempt on codex is not carried
// on there, and the batch says why.
func TestALimitedAttemptIsNotCarriedOnToAPartnerThatBillsPerToken(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	t.Setenv("ANTHROPIC_API_KEY", "fake-secret-value")
	res, events := run(t, Spec{Dir: dir, Backend: "codex", Tasks: []Task{{ID: "kept", Prompt: "p"}}})
	tr := res.Tasks[0]
	if tr.Status != StatusFail || len(tr.Attempts) != 1 || tr.Attempts[0].Backend != "codex" {
		t.Fatalf("task = %+v, want one limited attempt on codex and nothing on claude", tr)
	}
	switches := eventTexts(events, "switch")
	if !strings.Contains(switches, "not carried on") || !strings.Contains(switches, "ANTHROPIC_API_KEY") {
		t.Errorf("switch events = %q, want the reason", switches)
	}
	if strings.Contains(switches, "fake-secret-value") {
		t.Errorf("an event shows the key's value: %q", switches)
	}
}

func TestABatchExplainsAMeteredPartnerBeforeTheAttemptStarts(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	t.Setenv("ANTHROPIC_API_KEY", "fake-secret-value")
	if err := limits.Note("codex", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	_, events := run(t, Spec{Dir: dir, Backend: "codex", Tasks: []Task{{ID: "kept", Prompt: "p"}}})
	said := false
	for _, e := range events {
		if e.Kind == "start" {
			if !said {
				t.Fatal("no metered partner reason before the attempt started")
			}
			return
		}
		if e.Kind == "switch" {
			t.Errorf("unexpected switch event when nothing switched: %+v", e)
		}
		said = said || e.Kind == "info" && strings.Contains(e.Text, "ANTHROPIC_API_KEY") && strings.Contains(e.Text, "per token")
		if strings.Contains(e.Text, "fake-secret-value") {
			t.Error("event exposed the key value")
		}
	}
	t.Fatal("no attempt started")
}

func TestABatchDoesNotCreateACarryOnAfterCancellation(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agent.Register(stub{"codex", func(context.Context, agent.Task) agent.Result {
		cancel()
		return agent.Result{Backend: "codex", Status: agent.StatusLimited, Error: "usage limit"}
	}})
	res, err := Run(ctx, Spec{Dir: dir, Backend: "codex", Tasks: []Task{{ID: "stopped", Prompt: "p"}}}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tasks) != 1 || res.Tasks[0].Status != StatusCanceled || len(res.Tasks[0].Attempts) != 1 {
		t.Fatalf("tasks = %+v, want one canceled task with one attempt", res.Tasks)
	}
	recs, err := runlog.List(5)
	if err != nil || len(recs) != 1 || recs[0].Backend != "codex" {
		t.Fatalf("records = %+v, err=%v; want only the limited run", recs, err)
	}
}

// preferThird enables codex, claude and agy (plus extra) with an agy stub
// that finishes, and claude limited as well as codex.
func preferThird(t *testing.T, extra ...string) {
	t.Helper()
	t.Setenv("HRN_HOME", t.TempDir())
	if err := prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: append([]string{"codex", "claude", "agy"}, extra...)}); err != nil {
		t.Fatal(err)
	}
	standIn(t)
	for _, s := range []stub{
		{"claude", func(context.Context, agent.Task) agent.Result {
			return agent.Result{Backend: "claude", Status: agent.StatusLimited, Error: "You've reached your Fable limit."}
		}},
		{"agy", func(_ context.Context, task agent.Task) agent.Result {
			_ = os.WriteFile(filepath.Join(task.Dir, "done.txt"), []byte("second half\n"), 0o644)
			return agent.Result{Backend: "agy", Status: agent.StatusOK, Final: "finished", Turns: 1}
		}},
	} {
		orig, err := agent.Get(s.name)
		if err != nil {
			t.Fatal(err)
		}
		agent.Register(s)
		t.Cleanup(func() { agent.Register(orig) })
	}
}

func TestWithAPreferenceACarryOnGoesPastTwoSpentBackends(t *testing.T) {
	dir := initRepo(t)
	preferThird(t)
	res, _ := run(t, Spec{Dir: dir, Backend: "codex", Gate: []string{"test -f half.txt && test -f done.txt"},
		Tasks: []Task{{ID: "third", Prompt: "p"}}})
	tr := res.Tasks[0]
	var got []string
	for _, a := range tr.Attempts {
		got = append(got, a.Backend)
	}
	if tr.Status != StatusPass || strings.Join(got, ",") != "codex,claude,agy" {
		t.Fatalf("status %s, attempts %v", tr.Status, got)
	}
	if a := tr.Attempts[2]; !a.Continued || a.SwitchedFrom != "claude" {
		t.Errorf("attempt 3: continued %v, switched from %q", a.Continued, a.SwitchedFrom)
	}
}

func TestWithAPreferenceARetryMeantForASpentBackendStartsOnTheThird(t *testing.T) {
	dir := initRepo(t)
	preferThird(t, "wb-bad")
	resets := time.Now().Add(time.Hour)
	for _, name := range []string{"codex", "claude"} {
		if err := limits.Note(name, agent.Result{Status: agent.StatusLimited, LimitResets: resets}); err != nil {
			t.Fatal(err)
		}
	}
	res, _ := run(t, Spec{Dir: dir, Backend: "wb-bad", Retry: []string{"codex"},
		Tasks: []Task{{ID: "retried", Prompt: "p"}}})
	tr := res.Tasks[0]
	if tr.Status != StatusPass || len(tr.Attempts) != 2 {
		t.Fatalf("task = %+v", tr)
	}
	if a := tr.Attempts[1]; a.Backend != "agy" || a.SwitchedFrom != "codex" {
		t.Errorf("the retry ran on %s, switched from %q", a.Backend, a.SwitchedFrom)
	}
}

func TestAnAttemptMeantForALimitedBackendStartsOnTheLocalAPIWhenEveryPlanIsOut(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"role\":\"assistant\",\"model\":\"local\",\"usage\":{\"input_tokens\":5}}}\n\n"+
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n"+
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"local answer\"}}\n\n"+
			"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n"+
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\n"+
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer srv.Close()
	if err := prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: []string{"codex", "claude", "api"}, LocalAPI: srv.URL}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"codex", "claude"} {
		_ = limits.Note(name, agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)})
	}
	res, _ := run(t, Spec{Dir: dir, Backend: "codex", Tasks: []Task{{ID: "local", Prompt: "p"}}})
	tr := res.Tasks[0]
	if len(tr.Attempts) != 1 || hits.Load() == 0 {
		t.Fatalf("task = %+v, local requests %d", tr, hits.Load())
	}
	if a := tr.Attempts[0]; a.Backend != "api" || a.SwitchedFrom != "codex" || a.Result.Final != "local answer" {
		t.Errorf("attempt on %s switched from %q: %q", a.Backend, a.SwitchedFrom, a.Result.Final)
	}
}

func TestProposalsForALocalAPIAttemptReachTheLocalEndpoint(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"role\":\"assistant\",\"model\":\"local\",\"usage\":{\"input_tokens\":5}}}\n\n"+
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n"+
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"[\\\"one\\\", \\\"two\\\"]\"}}\n\n"+
			"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n"+
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\n"+
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer srv.Close()
	if err := prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: []string{"codex", "api"}, LocalAPI: srv.URL}); err != nil {
		t.Fatal(err)
	}
	got, err := proposeAdditions(context.Background(), "api", Task{Prompt: "p"}, TaskResult{}, 2, t.TempDir(), agent.Options{})
	if err != nil || len(got) != 2 || hits.Load() == 0 {
		t.Fatalf("additions %v: %v, local requests %d", got, err, hits.Load())
	}
}

func TestABatchNamesTheKeyThatKeepsTheLocalAPIOut(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	if err := prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: []string{"codex", "claude", "api"}, LocalAPI: "http://127.0.0.1:1"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"codex", "claude"} {
		_ = limits.Note(name, agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)})
	}
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "sk-test-value")
	res, events := run(t, Spec{Dir: dir, Backend: "codex", Tasks: []Task{{ID: "out", Prompt: "p"}}})
	if tr := res.Tasks[0]; len(tr.Attempts) != 0 || !strings.Contains(tr.Error, "ANTHROPIC_AUTH_TOKEN") {
		t.Fatalf("task = %+v", tr)
	}
	if s := eventTexts(events, "switch"); !strings.Contains(s, "ANTHROPIC_AUTH_TOKEN") || strings.Contains(s, "sk-test-value") {
		t.Fatalf("switch events = %q", s)
	}
}

func TestWithTheLocalAPIACarryOnGoesPastEveryLimitedPlan(t *testing.T) {
	dir := initRepo(t)
	preferThird(t)
	agent.Register(stub{"agy", func(context.Context, agent.Task) agent.Result {
		return agent.Result{Backend: "agy", Status: agent.StatusLimited, Error: "You've reached your usage limit."}
	}})
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"role\":\"assistant\",\"model\":\"local\",\"usage\":{\"input_tokens\":5}}}\n\n"+
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n"+
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"local answer\"}}\n\n"+
			"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n"+
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\n"+
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer srv.Close()
	if err := prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: []string{"codex", "claude", "agy", "api"}, LocalAPI: srv.URL}); err != nil {
		t.Fatal(err)
	}
	res, _ := run(t, Spec{Dir: dir, Backend: "codex", Tasks: []Task{{ID: "local", Prompt: "p"}}})
	var got []string
	for _, a := range res.Tasks[0].Attempts {
		got = append(got, a.Backend)
	}
	if strings.Join(got, ",") != "codex,claude,agy,api" || hits.Load() == 0 {
		t.Fatalf("attempts %v, local requests %d", got, hits.Load())
	}
	if a := res.Tasks[0].Attempts[3]; !a.Continued || a.SwitchedFrom != "agy" {
		t.Errorf("attempt 4: continued %v, switched from %q", a.Continued, a.SwitchedFrom)
	}
}

func TestALimitedAccountCarriesOnInABatchBeforeThePartner(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	pref := prefs.Prefs{Accounts: map[string][]prefs.Account{"codex": {{Name: "first", Home: t.TempDir()}, {Name: "second", Home: t.TempDir()}}}}
	if err := prefs.Save(runlog.Home(), pref); err != nil {
		t.Fatal(err)
	}
	var calls int
	agent.Register(stub{"codex", func(_ context.Context, task agent.Task) agent.Result {
		calls++
		if calls == 1 {
			return agent.Result{Backend: "codex", Account: "first", Status: agent.StatusLimited, Final: "half done"}
		}
		if !strings.Contains(task.Prompt, "half done") || task.ForkSession != "" {
			t.Errorf("carry-on task: %+v", task)
		}
		return agent.Result{Backend: "codex", Account: "second", Status: agent.StatusOK}
	}})
	res, _ := run(t, Spec{Dir: dir, Backend: "codex", Tasks: []Task{{Prompt: "finish the work"}}})
	tr := res.Tasks[0]
	if calls != 2 || tr.Status != StatusPass || len(tr.Attempts) != 2 || tr.Attempts[1].Backend != "codex" {
		t.Fatalf("attempts: %+v, calls %d", tr, calls)
	}
	rec, err := runlog.Load(tr.Attempts[1].RunID)
	if err != nil || rec.ContinueRoute != runlog.RouteFreshHandover {
		t.Fatalf("fresh carry-on record: %+v, %v", rec, err)
	}
}

func TestAnAttemptMeantForANearlySpentBackendStartsOnItsPartner(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	nearlySpent(t, "CODEX_HOME")
	res, events := run(t, Spec{Dir: dir, Backend: "codex", Tasks: []Task{{ID: "moved", Prompt: "p"}}})
	tr := res.Tasks[0]
	if tr.Status != StatusPass || len(tr.Attempts) != 1 {
		t.Fatalf("task = %+v", tr)
	}
	if a := tr.Attempts[0]; a.Backend != "claude" || a.SwitchedFrom != "codex" {
		t.Errorf("attempt on %s switched from %q", a.Backend, a.SwitchedFrom)
	}
	if s := eventTexts(events, "switch"); !strings.Contains(s, "codex has 3.0% of its weekly window left") {
		t.Errorf("switch events = %q", s)
	}
}

// nearlySpent points the codex home variable at a session saying 3% of the weekly window is left.
func nearlySpent(t *testing.T, variable string) {
	t.Helper()
	spentTo(t, variable, 97)
}

// spentTo points the codex home variable at a session saying used percent of the weekly window is gone.
func spentTo(t *testing.T, variable string, used int) {
	t.Helper()
	home := t.TempDir()
	t.Setenv(variable, home)
	sessions := filepath.Join(home, "sessions", "2026", "01", "01")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf(`{"timestamp":%q,"payload":{"type":"token_count","rate_limits":{"secondary":{"used_percent":%d,"window_minutes":10080,"resets_at":%d}}}}`,
		time.Now().Format(time.RFC3339), used, time.Now().Add(48*time.Hour).Unix())
	if err := os.WriteFile(filepath.Join(sessions, "rollout.jsonl"), []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAnAttemptMeantForABackendUnderTenPercentStartsOnItsPartner(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	spentTo(t, "CODEX_HOME", 93)
	res, events := run(t, Spec{Dir: dir, Backend: "codex", Tasks: []Task{{ID: "moved", Prompt: "p"}}})
	tr := res.Tasks[0]
	if tr.Status != StatusPass || len(tr.Attempts) != 1 || tr.Attempts[0].Backend != "claude" {
		t.Fatalf("task = %+v, want one attempt on claude", tr)
	}
	if s := eventTexts(events, "switch"); !strings.Contains(s, "codex has 7.0% of its weekly window left, under 10%") {
		t.Errorf("switch events = %q", s)
	}
}

func TestANoSwitchTaskIsNotStartedOnANearlySpentBackend(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	nearlySpent(t, "CODEX_HOME")
	codex, err := agent.Get("codex")
	if err != nil {
		t.Fatal(err)
	}
	agent.Register(stub{"codex", func(_ context.Context, task agent.Task) agent.Result {
		t.Error("codex ran though its plan was nearly spent")
		return agent.Result{Backend: "codex", Status: agent.StatusOK}
	}})
	t.Cleanup(func() { agent.Register(codex) })
	res, events := run(t, Spec{Dir: dir, Backend: "codex", Options: agent.Options{NoSwitch: true},
		Tasks: []Task{{ID: "held", Prompt: "p"}}})
	tr := res.Tasks[0]
	if tr.Status != StatusFail || len(tr.Attempts) != 0 {
		t.Fatalf("task = %+v, want it not started", tr)
	}
	for _, want := range []string{"codex has 3.0% of its weekly window left", "stays on codex"} {
		if !strings.Contains(tr.Error, want) {
			t.Errorf("error = %q, want it to contain %q", tr.Error, want)
		}
	}
	if s := eventTexts(events, "switch"); !strings.Contains(s, "skipping an attempt on codex") {
		t.Errorf("switch events = %q", s)
	}
}

func TestANoSwitchTaskSkipsANearlySpentBackendAndRunsItsRetry(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	nearlySpent(t, "CODEX_HOME")
	res, _ := run(t, Spec{Dir: dir, Backend: "codex", Options: agent.Options{NoSwitch: true},
		Tasks: []Task{{ID: "retried", Prompt: "p", Retry: []string{"claude"}}}})
	tr := res.Tasks[0]
	if tr.Status != StatusPass || len(tr.Attempts) != 1 || tr.Attempts[0].Backend != "claude" {
		t.Fatalf("task = %+v, want the retry entry to run on claude", tr)
	}
}

func TestANoSwitchTaskOnABackendWithAccountsIsNotSkipped(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	nearlySpent(t, "CODEX_HOME")
	if err := prefs.Save(runlog.Home(), prefs.Prefs{Accounts: map[string][]prefs.Account{"codex": {{Name: "work", Home: t.TempDir()}}}}); err != nil {
		t.Fatal(err)
	}
	codex, err := agent.Get("codex")
	if err != nil {
		t.Fatal(err)
	}
	agent.Register(stub{"codex", func(_ context.Context, task agent.Task) agent.Result {
		return agent.Result{Backend: "codex", Status: agent.StatusOK, Final: "finished"}
	}})
	t.Cleanup(func() { agent.Register(codex) })
	res, _ := run(t, Spec{Dir: dir, Backend: "codex", Options: agent.Options{NoSwitch: true},
		Tasks: []Task{{ID: "accounts", Prompt: "p"}}})
	if tr := res.Tasks[0]; tr.Status != StatusPass || len(tr.Attempts) != 1 || tr.Attempts[0].Backend != "codex" {
		t.Fatalf("task = %+v, want it run on codex: accounts keep their own reserve", tr)
	}
}

func TestAnAttemptStaysOnANearlySpentBackendWhenThePartnerCannotTakeOver(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	nearlySpent(t, "CODEX_HOME")
	_ = limits.Note("claude", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)})
	codex, err := agent.Get("codex")
	if err != nil {
		t.Fatal(err)
	}
	agent.Register(stub{"codex", func(_ context.Context, task agent.Task) agent.Result {
		return agent.Result{Backend: "codex", Status: agent.StatusOK, Final: "finished"}
	}})
	t.Cleanup(func() { agent.Register(codex) })
	res, events := run(t, Spec{Dir: dir, Backend: "codex", Tasks: []Task{{ID: "stays", Prompt: "p"}}})
	tr := res.Tasks[0]
	if tr.Status != StatusPass || len(tr.Attempts) != 1 || tr.Attempts[0].Backend != "codex" {
		t.Fatalf("task = %+v", tr)
	}
	if s := eventTexts(events, "switch"); s != "" {
		t.Errorf("switch events = %q, want none", s)
	}
	if s := eventTexts(events, "info"); !strings.Contains(s, "codex has 3.0%") || !strings.Contains(s, "claude is at its usage limit") {
		t.Errorf("info events = %q, want the low quota and why claude was passed over", s)
	}
}

// disableDuringWait replaces the reset wait's sleep with one that leaves only claude enabled.
func disableDuringWait(t *testing.T) *[]time.Duration {
	t.Helper()
	var slept []time.Duration
	orig := followup.WaitSleep
	followup.WaitSleep = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		return prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: []string{"claude"}})
	}
	t.Cleanup(func() { followup.WaitSleep = orig })
	return &slept
}

func TestABackendDisabledDuringTheStartWaitGetsNoAttempt(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	slept := disableDuringWait(t)
	noteResets(t, map[string]time.Duration{"codex": 20 * time.Second, "claude": time.Hour})
	var calls atomic.Int32
	agent.Register(stub{"codex", func(context.Context, agent.Task) agent.Result {
		calls.Add(1)
		return agent.Result{Backend: "codex", Status: agent.StatusOK, Final: "finished", Turns: 1}
	}})
	res, _ := run(t, Spec{Dir: dir, Backend: "codex", Options: agent.Options{WaitLimit: agent.Duration(time.Minute)},
		Tasks: []Task{{ID: "changed", Prompt: "write it"}}})
	tr := res.Tasks[0]
	if len(*slept) != 1 || calls.Load() != 0 || len(tr.Attempts) != 0 || tr.Status != StatusFail || !strings.Contains(tr.Error, "codex is no longer enabled") {
		t.Fatalf("slept %v, codex ran %d times, task = %s with %d attempts (%q); want no attempt, saying why", *slept, calls.Load(), tr.Status, len(tr.Attempts), tr.Error)
	}
	if !strings.Contains(eventsText(t, res.ID), "codex is no longer enabled") {
		t.Error("the flow does not record why codex was not started")
	}
}

func TestABackendDisabledDuringTheWaitAfterALimitIsNotCarriedOn(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	slept := disableDuringWait(t)
	noteResets(t, map[string]time.Duration{"claude": time.Hour})
	var calls atomic.Int32
	agent.Register(stub{"codex", func(context.Context, agent.Task) agent.Result {
		calls.Add(1)
		return agent.Result{Backend: "codex", Status: agent.StatusLimited, Error: "You've hit your usage limit.", LimitResets: time.Now().Add(20 * time.Second)}
	}})
	res, _ := run(t, Spec{Dir: dir, Backend: "codex", Options: agent.Options{WaitLimit: agent.Duration(time.Minute)},
		Tasks: []Task{{ID: "changed", Prompt: "write it"}}})
	tr := res.Tasks[0]
	if len(*slept) != 1 || calls.Load() != 1 || len(tr.Attempts) != 1 {
		t.Fatalf("slept %v, codex ran %d times, %d attempts; want no attempt after the wait", *slept, calls.Load(), len(tr.Attempts))
	}
	if !strings.Contains(eventsText(t, res.ID), "not carried on") || !strings.Contains(eventsText(t, res.ID), "codex is no longer enabled") {
		t.Errorf("flow reasons = %q, want the refused carry-on explained", eventsText(t, res.ID))
	}
}

func TestANoSwitchTaskWaitsForItsOwnAccountAndRunsOnIt(t *testing.T) {
	dir := initRepo(t)
	standIn(t)
	slept := fakeWait(t)
	pref := prefs.Prefs{Accounts: map[string][]prefs.Account{"codex": {{Name: "a", Home: t.TempDir()}, {Name: "b", Home: t.TempDir()}}}}
	if err := prefs.Save(runlog.Home(), pref); err != nil {
		t.Fatal(err)
	}
	if err := limits.NoteAccount("codex", "b", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(10 * time.Second)}, ""); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	agent.Register(stub{"codex", func(context.Context, agent.Task) agent.Result {
		calls.Add(1)
		return agent.Result{Backend: "codex", Account: "a", Status: agent.StatusLimited, Error: "You've hit your usage limit.", LimitResets: time.Now().Add(20 * time.Second)}
	}})
	// The stub cannot bind an account, so the one asked for is what it reports.
	var asked []string
	orig := backendForAccount
	backendForAccount = func(plan followup.Plan, name string) (agent.Backend, error) {
		account := plan.Account
		asked = append(asked, name+"@"+account)
		return stub{name, func(context.Context, agent.Task) agent.Result {
			return agent.Result{Backend: name, Account: account, Status: agent.StatusOK, Final: "finished", Turns: 1}
		}}, nil
	}
	t.Cleanup(func() { backendForAccount = orig })
	res, _ := run(t, Spec{Dir: dir, Backend: "codex", Options: agent.Options{NoSwitch: true, WaitLimit: agent.Duration(time.Minute)},
		Tasks: []Task{{ID: "own", Prompt: "write it"}}})
	tr := res.Tasks[0]
	if len(*slept) != 1 || (*slept)[0] < 15*time.Second || len(asked) != 1 || asked[0] != "codex@a" || calls.Load() != 1 {
		t.Fatalf("slept %v, accounts asked %v, first stub ran %d times; want one wait for a's own reset, not b's sooner one", *slept, asked, calls.Load())
	}
	if tr.Status != StatusPass || len(tr.Attempts) != 2 || tr.Attempts[1].Result.Account != "a" {
		t.Fatalf("task = %s with %d attempts (%q), want the carry-on on codex@a", tr.Status, len(tr.Attempts), tr.Error)
	}
}
