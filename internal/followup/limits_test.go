package followup

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/limits"
	"github.com/cristiangirlea/harness/internal/prefs"
	"github.com/cristiangirlea/harness/internal/retrieval"
	"github.com/cristiangirlea/harness/internal/runlog"
)

// stub stands in for an installed CLI under its real name.
type stub struct {
	name      string
	installed bool
}

func (s stub) Name() string { return s.name }
func (s stub) Detect() (string, error) {
	if !s.installed {
		return "", errors.New("not found")
	}
	return "stub", nil
}
func (s stub) Run(context.Context, agent.Task, func(agent.Event)) agent.Result {
	return agent.Result{Backend: s.name, Status: agent.StatusOK}
}

// standIn registers stubs as claude and codex for one test, so nothing here
// can reach a real CLI, and puts the real ones back afterwards.
func standIn(t *testing.T, claudeInstalled, codexInstalled bool) {
	t.Helper()
	// A key in the environment would keep the partner from standing in.
	for _, name := range append(MeteredEnv("claude"), MeteredEnv("codex")...) {
		t.Setenv(name, "")
	}
	for _, s := range []stub{{"claude", claudeInstalled}, {"codex", codexInstalled}} {
		orig, err := agent.Get(s.name)
		if err != nil {
			t.Fatal(err)
		}
		agent.Register(s)
		t.Cleanup(func() { agent.Register(orig) })
	}
}

func TestOnlyClaudeAndCodexStandInForEachOther(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	for backend, want := range map[string]string{"claude": "codex", "codex": "claude", "api": "", "gemini": "", "opencode": "", "": ""} {
		if got := Partner(backend, time.Now(), nil); got != want {
			t.Errorf("Partner(%q) = %q, want %q", backend, got, want)
		}
	}
}

func TestPickMovesALimitedBackendToItsPartner(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t, true, true)
	now := time.Now()
	_ = Note("codex", agent.Result{Status: agent.StatusLimited, LimitResets: now.Add(time.Hour)}, "")

	pick, why, _ := Pick("codex", "", now, nil)
	if pick != "claude" {
		t.Fatalf("Pick = %q, want claude", pick)
	}
	if !strings.Contains(why, "codex") || !strings.Contains(why, "claude") || !strings.Contains(why, "usage limit") {
		t.Errorf("why = %q, want it to name both and the limit", why)
	}
	if pick, why, _ := Pick("claude", "", now, nil); pick != "claude" || why != "" {
		t.Errorf("an unlimited backend stays: %q %q", pick, why)
	}
	if pick, _, _ := Pick("api", "", now, nil); pick != "api" {
		t.Errorf("api has no partner and stays: %q", pick)
	}
}

func TestRoutingMovesOnlyTheLimitedModel(t *testing.T) {
	standIn(t, true, true)
	for _, requested := range []string{"fable", ""} {
		t.Setenv("HRN_HOME", t.TempDir())
		res := agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour), LimitModel: "Fable"}
		task := agent.Task{Options: agent.Options{Model: requested, NoSwitch: true}}
		if next, why, err := After("", "claude", task, res, Waits{}); next != nil || why != "" || err != nil {
			t.Fatalf("After = %v, %q, %v", next, why, err)
		}
		for _, model := range []string{"sonnet", "fable", ""} {
			want := "claude"
			if model == "fable" || model == "" && requested == "" {
				want = "codex"
			}
			if got, _, _, err := ChooseContinuation(Request{Backend: "claude", Model: model}, false, ""); err != nil || got != want {
				t.Errorf("limited request %q, continued model %q: backend = %q, error = %v, want %q", requested, model, got, err, want)
			}
			if got, _, _ := ChooseWaiting("claude", "off", model); got != want {
				t.Errorf("limited request %q, new model %q: backend = %q, want %q", requested, model, got, want)
			}
			scope := WaitScope{Backend: "claude", Model: model}
			if reset := scope.soonest(time.Now(), nil); reset.Until.IsZero() != (want == "claude") {
				t.Errorf("limited request %q, waiting model %q: reset = %v", requested, model, reset.Until)
			}
		}
	}
}

func TestPickStaysWhenThePartnerCannotTakeOver(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	now := time.Now()
	_ = Note("codex", agent.Result{Status: agent.StatusLimited, LimitResets: now.Add(time.Hour)}, "")

	standIn(t, false, true)
	if pick, _, both := Pick("codex", "", now, nil); pick != "codex" || both {
		t.Errorf("claude is not installed, Pick = %q (both out %v)", pick, both)
	}

	standIn(t, true, true)
	_ = Note("claude", agent.Result{Status: agent.StatusLimited, LimitResets: now.Add(2 * time.Hour)}, "")
	pick, why, both := Pick("codex", "", now, nil)
	if pick != "codex" || !both {
		t.Errorf("claude is limited too, Pick = %q (both out %v)", pick, both)
	}
	if !strings.Contains(why, "claude is at its usage limit") || !strings.Contains(why, "codex is at its usage limit") {
		t.Errorf("why = %q, want both named", why)
	}
}

func TestPickCountsALimitReachedInTheCallersOwnWork(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t, true, true)
	now := time.Now()
	// The Fable limit gives no time, so nothing is on file; the task knows.
	pick, why, _ := Pick("claude", "", now, Spent{"claude": true})
	if pick != "codex" || !strings.Contains(why, "earlier in this task") {
		t.Errorf("Pick = %q, %q", pick, why)
	}
	if _, _, both := Pick("claude", "", now, Spent{"claude": true, "codex": true}); !both {
		t.Error("both spent in this task, yet not both out")
	}
}

// limitedRun records a finished codex run that reached its limit.
func limitedRun(t *testing.T, task agent.Task) string {
	t.Helper()
	rec, err := runlog.Create("codex", task, nil)
	if err != nil {
		t.Fatal(err)
	}
	res := agent.Result{Backend: "codex", Status: agent.StatusLimited, Error: "You've hit your usage limit.",
		Final: "Half of the fix is in.", LimitResets: time.Now().Add(time.Hour)}
	if err := rec.Close(res); err != nil {
		t.Fatal(err)
	}
	return rec.ID()
}

func TestAfterCarriesALimitedRunOnToItsPartner(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t, true, true)
	approved := false
	prev := agent.Task{OutputSchema: []byte(`{"type":"object"}`), Prompt: "fix the bug", Dir: t.TempDir(),
		Options: agent.Options{Mode: agent.ModeYolo, Model: "gpt-5.5", Timeout: agent.Duration(time.Minute)},
		Approve: func(agent.ApprovalRequest) bool { approved = true; return true }}
	id := limitedRun(t, prev)
	res := agent.Result{Backend: "codex", Status: agent.StatusLimited, Error: "You've hit your usage limit.", LimitResets: time.Now().Add(time.Hour)}

	next, why, err := After(id, "codex", prev, res, Waits{})
	if err != nil {
		t.Fatal(err)
	}
	if next == nil {
		t.Fatalf("no carry-on: %s", why)
	}
	if next.To != "claude" || next.From != "codex" {
		t.Errorf("from %s to %s, want codex to claude", next.From, next.To)
	}
	if string(next.Task.OutputSchema) != string(prev.OutputSchema) {
		t.Error("carry-on lost the output schema")
	}
	if next.Task.Mode != agent.ModeYolo || next.Task.Timeout != prev.Timeout {
		t.Errorf("options not carried over: %+v", next.Task.Options)
	}
	if next.Task.Model != "" {
		t.Errorf("model = %q: codex's model means nothing to claude", next.Task.Model)
	}
	if !strings.Contains(next.Task.Prompt, "usage limit") || !strings.Contains(next.Task.Prompt, "codex") {
		t.Errorf("prompt = %q, want it to say why the turn stopped", next.Task.Prompt)
	}
	if len(next.Plan.Handoff) != 1 || next.Plan.Handoff[0].ID != id {
		t.Errorf("handoff = %v, want the limited run", next.Plan.Handoff)
	}
	if next.Task.Approve == nil {
		t.Fatal("the approver is not carried over")
	}
	next.Task.Approve(agent.ApprovalRequest{})
	if !approved {
		t.Error("the carried approver is not the original")
	}
	if !strings.Contains(next.Why, "codex") || !strings.Contains(next.Why, "claude") {
		t.Errorf("why = %q", next.Why)
	}
	// The limit is remembered, so the next run goes straight to claude.
	if limits.Until("codex", time.Now()).IsZero() {
		t.Error("After did not remember codex's limit")
	}
}

func TestPinnedFreshContinuationWaitsForItsNamedAccount(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	t.Setenv("HRN_SERVER_URL", "")
	standIn(t, true, true)
	p := prefs.Prefs{Accounts: map[string][]prefs.Account{"codex": {
		{Name: "ready", Home: t.TempDir()}, {Name: "limited", Home: t.TempDir()},
	}}}
	if err := prefs.Save(runlog.Home(), p); err != nil {
		t.Fatal(err)
	}
	rec, err := runlog.Create("codex", agent.Task{Dir: t.TempDir()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rec.Close(agent.Result{Backend: "codex", Status: agent.StatusOK, Account: "ready",
		Retrieval: &retrieval.Record{Mode: "required", Scope: retrieval.Scope{Backend: "codex"}, Packet: &retrieval.Packet{VersionID: "kv-7"}}}); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(time.Hour)
	if err := limits.NoteAccount("codex", "limited", agent.Result{Status: agent.StatusLimited, LimitResets: until}, ""); err != nil {
		t.Fatal(err)
	}
	req := Request{RunID: rec.ID(), Account: "limited", Fresh: true}
	pick, why, scope, err := ChooseContinuation(req, false, "--fresh")
	if err != nil || pick != req.Backend || !strings.Contains(why, "codex@limited is at its usage limit") || !strings.Contains(why, "retrieval pin") {
		t.Errorf("pick=%q why=%q err=%v, want the account limit and pin reason", pick, why, err)
	}
	if scope != (WaitScope{Backend: "codex", Account: "limited", Pinned: true}) || !scope.soonest(time.Now(), nil).Until.Equal(until) {
		t.Errorf("scope=%+v, want only the named account's reset", scope)
	}
	if _, _, scope, err := ChooseContinuation(req, true, "--fresh"); err != nil || scope != (WaitScope{}) {
		t.Errorf("no-switch scope=%+v err=%v, want no pre-start wait", scope, err)
	}
}

func TestAfterKeepsTheRetrievalPinAtAUsageLimit(t *testing.T) {
	for _, mode := range []string{"required", "", "off"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("HRN_HOME", t.TempDir())
			t.Setenv("HRN_SERVER_URL", "")
			standIn(t, true, true)
			slept := fakeSleep(t)
			prev := agent.Task{Prompt: "fix the bug", Dir: t.TempDir(), Options: agent.Options{Retrieval: mode}}
			rec, err := runlog.Create("codex", prev, nil)
			if err != nil {
				t.Fatal(err)
			}
			res := agent.Result{Backend: "codex", Status: agent.StatusLimited, Session: "saved", LimitResets: time.Now().Add(time.Hour),
				Retrieval: &retrieval.Record{Mode: "required", Scope: retrieval.Scope{Backend: "codex"}, Packet: &retrieval.Packet{VersionID: "kv-7"}}}
			if err := rec.Close(res); err != nil {
				t.Fatal(err)
			}
			next, why, err := After(rec.ID(), "codex", prev, res, Waits{})
			if mode == "off" {
				if err != nil || next == nil {
					t.Fatalf("retrieval off should still carry on: %v %s", err, why)
				}
				return
			}
			if next != nil || err != nil || !strings.Contains(why, "retrieval pin") || !strings.Contains(why, "usage limit") {
				t.Errorf("without a wait: next=%+v why=%q err=%v, want the limit and pin reason", next, why, err)
			}
			prev.WaitLimit = agent.Duration(2 * time.Hour)
			next, why, err = After(rec.ID(), "codex", prev, res, Waits{})
			if err != nil || next == nil || next.To != "codex" || !next.Until.Equal(res.LimitResets) {
				t.Fatalf("next=%+v why=%q err=%v, want a wait for codex's reset", next, why, err)
			}
			if err := next.Wait(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(*slept) != 1 || next.Plan.Backend != "codex" || next.Plan.RetrievalVersion != "kv-7" {
				t.Fatalf("slept=%v plan=%q, want one wait followed by codex", *slept, next.Plan.Backend)
			}
			if mode == "" && (next.Task.Options.Retrieval != "required" || next.Task.Options.RetrievalVersion != "kv-7") {
				t.Fatalf("carry-on retrieval mode=%q version=%q, want required and kv-7", next.Task.Options.Retrieval, next.Task.Options.RetrievalVersion)
			}
		})
	}
}

func TestAPinnedCarryOnWaitsForItsModelLimit(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	t.Setenv("HRN_SERVER_URL", "")
	standIn(t, true, true)
	slept := fakeSleep(t)
	prev := agent.Task{Prompt: "fix the bug", Dir: t.TempDir(), Options: agent.Options{Model: "spark-1", Retrieval: "required", WaitLimit: agent.Duration(2 * time.Hour)}}
	rec, err := runlog.Create("codex", prev, nil)
	if err != nil {
		t.Fatal(err)
	}
	res := agent.Result{Backend: "codex", Status: agent.StatusLimited, Session: "saved", LimitModel: "Spark", LimitResets: time.Now().Add(time.Hour).Truncate(time.Second),
		Retrieval: &retrieval.Record{Mode: "required", Scope: retrieval.Scope{Backend: "codex"}, Packet: &retrieval.Packet{VersionID: "kv-7"}}}
	if err := rec.Close(res); err != nil {
		t.Fatal(err)
	}
	next, why, err := After(rec.ID(), "codex", prev, res, Waits{})
	if err != nil || next == nil || next.To != "codex" || !next.Until.Equal(res.LimitResets) {
		t.Fatalf("next=%+v why=%q err=%v, want a wait for the Spark reset on codex", next, why, err)
	}
	if err := next.Wait(context.Background()); err != nil || len(*slept) != 1 || next.Plan.Backend != "codex" {
		t.Fatalf("err=%v slept=%v plan=%q, want one wait followed by codex", err, *slept, next.Plan.Backend)
	}
}

func TestAPinnedResumeOnALimitedAccountWaitsForItsModel(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	t.Setenv("HRN_SERVER_URL", "")
	standIn(t, true, true)
	p := prefs.Prefs{Accounts: map[string][]prefs.Account{"codex": {
		{Name: "limited", Home: t.TempDir()}, {Name: "ready", Home: t.TempDir()},
	}}}
	if err := prefs.Save(runlog.Home(), p); err != nil {
		t.Fatal(err)
	}
	prev := agent.Task{Dir: t.TempDir(), Options: agent.Options{Model: "spark-1"}}
	rec, err := runlog.Create("codex", prev, nil)
	if err != nil {
		t.Fatal(err)
	}
	res := agent.Result{Backend: "codex", Status: agent.StatusLimited, Session: "saved", Account: "limited",
		LimitModel: "Spark", LimitResets: time.Now().Add(time.Hour),
		Retrieval: &retrieval.Record{Mode: "required", Scope: retrieval.Scope{Backend: "codex"}, Packet: &retrieval.Packet{VersionID: "kv-7"}}}
	if err := rec.Close(res); err != nil {
		t.Fatal(err)
	}
	if err := Note("codex", res, "spark-1"); err != nil {
		t.Fatal(err)
	}
	_, why, scope, err := ChooseContinuation(Request{RunID: rec.ID(), Resume: true}, false, "--fresh")
	if err != nil || scope != (WaitScope{Backend: "codex", Account: "limited", Model: "spark-1", Pinned: true}) || !strings.Contains(why, "retrieval pin") {
		t.Fatalf("why=%q scope=%+v err=%v, want a pinned wait for spark-1 on the limited account", why, scope, err)
	}
	if scope.soonest(time.Now(), nil).Until.IsZero() {
		t.Error("the scope finds no reset for the account's model limit")
	}
}

func TestPinnedResumeAtAnAccountLimitOffersFresh(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	t.Setenv("HRN_SERVER_URL", "")
	standIn(t, true, true)
	p := prefs.Prefs{Accounts: map[string][]prefs.Account{"codex": {
		{Name: "limited", Home: t.TempDir()}, {Name: "ready", Home: t.TempDir()},
	}}}
	if err := prefs.Save(runlog.Home(), p); err != nil {
		t.Fatal(err)
	}
	prev := agent.Task{Dir: t.TempDir()}
	rec, err := runlog.Create("codex", prev, nil)
	if err != nil {
		t.Fatal(err)
	}
	res := agent.Result{Backend: "codex", Status: agent.StatusLimited, Session: "saved", Account: "limited",
		LimitResets: time.Now().Add(time.Hour),
		Retrieval:   &retrieval.Record{Mode: "required", Scope: retrieval.Scope{Backend: "codex"}, Packet: &retrieval.Packet{VersionID: "kv-7"}}}
	if err := rec.Close(res); err != nil {
		t.Fatal(err)
	}
	if err := Note("codex", res, ""); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"--fresh", "fresh"} {
		_, why, scope, err := ChooseContinuation(Request{RunID: rec.ID(), Resume: true}, false, field)
		if err != nil || scope != (WaitScope{Backend: "codex", Account: "limited", Pinned: true}) ||
			!strings.Contains(why, "retrieval pin") || !strings.Contains(why, "use "+field+" to continue on another account") {
			t.Errorf("field=%q why=%q scope=%+v err=%v, want the account wait and fresh hint", field, why, scope, err)
		}
	}
}

func TestAfterCarriesTheRetrievalPinToAReadyAccount(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	t.Setenv("HRN_SERVER_URL", "")
	standIn(t, true, true)
	p := prefs.Prefs{Accounts: map[string][]prefs.Account{"codex": {
		{Name: "limited", Home: t.TempDir()}, {Name: "ready", Home: t.TempDir()},
	}}}
	if err := prefs.Save(runlog.Home(), p); err != nil {
		t.Fatal(err)
	}
	prev := agent.Task{Dir: t.TempDir(), Options: agent.Options{WaitLimit: agent.Duration(2 * time.Hour)}}
	rec, err := runlog.Create("codex", prev, nil)
	if err != nil {
		t.Fatal(err)
	}
	res := agent.Result{Backend: "codex", Status: agent.StatusLimited, Session: "saved", Account: "limited",
		LimitResets: time.Now().Add(time.Hour),
		Retrieval:   &retrieval.Record{Mode: "required", Scope: retrieval.Scope{Backend: "codex"}, Packet: &retrieval.Packet{VersionID: "kv-7"}}}
	if err := rec.Close(res); err != nil {
		t.Fatal(err)
	}
	next, why, err := After(rec.ID(), "codex", prev, res, Waits{})
	if err != nil || next == nil || next.To != "codex" || !next.Until.IsZero() ||
		!next.Plan.Fresh || next.Plan.Account != "ready" || next.Plan.RetrievalVersion != "kv-7" {
		t.Fatalf("next=%+v why=%q err=%v, want a fresh carry-on to codex@ready without a wait", next, why, err)
	}
}

func TestChooseContinuationDoesNotWaitOnABackendThatCannotKeepThePin(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	t.Setenv("HRN_SERVER_URL", "")
	standIn(t, true, true)
	rec, err := runlog.Create("codex", agent.Task{Dir: t.TempDir()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rec.Close(agent.Result{Backend: "codex", Status: agent.StatusOK, Session: "saved",
		Retrieval: &retrieval.Record{Mode: "required", Scope: retrieval.Scope{Backend: "codex"}, Packet: &retrieval.Packet{VersionID: "kv-7"}}}); err != nil {
		t.Fatal(err)
	}
	if err := limits.Note("claude", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	req := Request{RunID: rec.ID(), Backend: "claude"}
	pick, why, scope, err := ChooseContinuation(req, false, "--fresh")
	if err != nil || pick != "claude" || scope != (WaitScope{}) {
		t.Fatalf("pick=%q why=%q scope=%+v err=%v, want claude without a wait", pick, why, scope, err)
	}
	req.Backend = pick
	if _, err := Make(req); err == nil || !strings.Contains(err.Error(), "continue on codex") {
		t.Fatalf("Make error=%v, want a refusal directing the caller to codex", err)
	}
}

func TestAPinnedContinuationWaitsForItsModelLimit(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	t.Setenv("HRN_SERVER_URL", "")
	standIn(t, true, true)
	rec, err := runlog.Create("codex", agent.Task{Dir: t.TempDir(), Options: agent.Options{Model: "spark-1"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rec.Close(agent.Result{Backend: "codex", Model: "spark-1", Status: agent.StatusOK, Session: "saved",
		Retrieval: &retrieval.Record{Mode: "required", Scope: retrieval.Scope{Backend: "codex"}, Packet: &retrieval.Packet{VersionID: "kv-7"}}}); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(time.Hour).Truncate(time.Second)
	if err := limits.NoteAccount("codex", "", agent.Result{Status: agent.StatusLimited, LimitModel: "Spark", LimitResets: until}, "spark-1"); err != nil {
		t.Fatal(err)
	}
	pick, why, scope, err := ChooseContinuation(Request{RunID: rec.ID()}, false, "")
	if err != nil || pick != "" || !strings.Contains(why, "retrieval pin") || scope.Backend != "codex" || scope.Model != "spark-1" {
		t.Fatalf("pick=%q why=%q scope=%+v err=%v, want a wait on codex for spark-1", pick, why, scope, err)
	}
	if got := scope.soonest(time.Now(), nil).Until; !got.Equal(until) {
		t.Errorf("reset = %v, want the model limit's %v", got, until)
	}
}

func TestACarryOnAfterAFreshHandoverDoesNotReachPastIt(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t, true, true)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old, err := runlog.Create("claude", agent.Task{Prompt: "one", Dir: dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Close(agent.Result{Backend: "claude", Status: agent.StatusOK, Session: "s1", Final: "a1"}); err != nil {
		t.Fatal(err)
	}
	prev := agent.Task{Prompt: "two", Dir: dir}
	rec, err := runlog.CreateContinuingRoute("codex", prev, nil, old.ID(), runlog.RouteFreshHandover)
	if err != nil {
		t.Fatal(err)
	}
	res := agent.Result{Backend: "codex", Status: agent.StatusLimited, Error: "You've hit your usage limit.", LimitResets: time.Now().Add(time.Hour)}
	if err := rec.Close(res); err != nil {
		t.Fatal(err)
	}
	next, why, err := After(rec.ID(), "codex", prev, res, Waits{})
	if err != nil || next == nil {
		t.Fatalf("no carry-on: %s err=%v", why, err)
	}
	if next.Plan.ForkSession != "" || len(next.Plan.Handoff) != 1 || next.Plan.Handoff[0].ID != rec.ID() {
		t.Errorf("claude must not fork the session the fresh run left behind: %+v", next.Plan)
	}
}

func TestAfterLeavesARunAloneWhenItShould(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t, true, true)
	dir := t.TempDir()
	limited := agent.Result{Backend: "codex", Status: agent.StatusLimited, Error: "You've hit your usage limit."}

	id := limitedRun(t, agent.Task{Prompt: "x", Dir: dir})
	if next, why, err := After(id, "codex", agent.Task{Prompt: "x", Dir: dir}, agent.Result{Status: agent.StatusError}, Waits{}); next != nil || why != "" || err != nil {
		t.Errorf("a run that was not limited: %v %q %v", next, why, err)
	}
	off := agent.Task{Prompt: "x", Dir: dir, Options: agent.Options{NoSwitch: true}}
	if next, why, err := After(id, "codex", off, limited, Waits{}); next != nil || why != "" || err != nil {
		t.Errorf("no_switch: %v %q %v", next, why, err)
	}
	if next, _, _ := After(id, "api", agent.Task{Prompt: "x", Dir: dir}, limited, Waits{}); next != nil {
		t.Error("api has no partner")
	}

	_ = Note("claude", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)}, "")
	next, why, err := After(id, "codex", agent.Task{Prompt: "x", Dir: dir}, limited, Waits{})
	if next != nil || err != nil {
		t.Fatalf("claude is limited too, yet: %v %v", next, err)
	}
	if !strings.Contains(why, "claude") {
		t.Errorf("why = %q, want it to say claude is limited too", why)
	}
}

// A partner whose CLI would bill per token is no stand-in: nobody chose it, and
// the switch is for the plans. Only the variable's name is ever shown.
func TestAPartnerThatWouldBillPerTokenDoesNotStandIn(t *testing.T) {
	for _, c := range []struct{ limited, partner, key string }{
		{"codex", "claude", "ANTHROPIC_API_KEY"},
		{"codex", "claude", "CLAUDE_CODE_USE_BEDROCK"},
		{"claude", "codex", "CODEX_API_KEY"},
	} {
		t.Run(c.key, func(t *testing.T) {
			t.Setenv("HRN_HOME", t.TempDir())
			standIn(t, true, true)
			t.Setenv(c.key, "fake-secret-value")
			now := time.Now()

			ok, why := Ready(c.partner, now, nil)
			if ok || !strings.Contains(why, c.key) || !strings.Contains(why, "per token") {
				t.Fatalf("Ready(%s) = %v, %q; want refused, naming %s", c.partner, ok, why, c.key)
			}
			if strings.Contains(why, "fake-secret-value") {
				t.Fatalf("the reason shows the variable's value: %q", why)
			}

			_ = Note(c.limited, agent.Result{Status: agent.StatusLimited, LimitResets: now.Add(time.Hour)}, "")
			if pick, _, both := Pick(c.limited, "", now, nil); pick != c.limited || both {
				t.Errorf("Pick(%s) = %q (both out %v); want it to stay", c.limited, pick, both)
			}

			prev := agent.Task{Prompt: "p", Dir: t.TempDir()}
			rec, err := runlog.Create(c.limited, prev, nil)
			if err != nil {
				t.Fatal(err)
			}
			res := agent.Result{Backend: c.limited, Status: agent.StatusLimited, LimitResets: now.Add(time.Hour)}
			if err := rec.Close(res); err != nil {
				t.Fatal(err)
			}
			next, why, err := After(rec.ID(), c.limited, prev, res, Waits{})
			if err != nil || next != nil || !strings.Contains(why, "per token") {
				t.Errorf("After = %v, %q, %v; want no carry-on and the reason", next, why, err)
			}
		})
	}
	// Set to 0 or false, the switch is off, and so is the refusal.
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t, true, true)
	t.Setenv("CLAUDE_CODE_USE_VERTEX", "0")
	if ok, why := Ready("claude", time.Now(), nil); !ok {
		t.Errorf("CLAUDE_CODE_USE_VERTEX=0 refused claude: %s", why)
	}
}

func TestMeteredKeysTreatEveryNonEmptyValueAsSet(t *testing.T) {
	for backend, names := range metered {
		for _, name := range names {
			for _, value := range []string{"", "0", "false", "FALSE", "1", "fake-secret-value"} {
				t.Run(name+"/"+value, func(t *testing.T) {
					t.Setenv("HRN_HOME", t.TempDir())
					standIn(t, true, true)
					t.Setenv(name, value)
					want := value != ""
					if strings.HasPrefix(name, "CLAUDE_CODE_USE_") && (value == "0" || strings.EqualFold(value, "false")) {
						want = false
					}
					got := meteredBy(backend)
					if want && got != name || !want && got != "" {
						t.Errorf("meteredBy(%q) = %q, want set=%v for %s", backend, got, want, name)
					}
				})
			}
		}
	}
}

func TestPickAndChooseExplainWhyAMeteredPartnerWasSkipped(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t, true, true)
	t.Setenv("ANTHROPIC_API_KEY", "fake-secret-value")
	now := time.Now()
	if err := Note("codex", agent.Result{Status: agent.StatusLimited, LimitResets: now.Add(time.Hour)}, ""); err != nil {
		t.Fatal(err)
	}
	pick, why, both := Pick("codex", "", now, nil)
	if pick != "codex" || both || !strings.Contains(why, "ANTHROPIC_API_KEY") || !strings.Contains(why, "per token") {
		t.Errorf("Pick = %q, %q, %v; want codex and the refusal reason", pick, why, both)
	}
	for _, backend := range []string{"codex", ""} {
		// An implicit backend comes from the continued record, without changing
		// the caller's empty selection when the partner cannot take over.
		id := limitedRun(t, agent.Task{Prompt: "p", Dir: t.TempDir()})
		chosen, reason := Choose(backend, id)
		if chosen != backend || !strings.Contains(reason, "ANTHROPIC_API_KEY") || !strings.Contains(reason, "per token") {
			t.Errorf("Choose = %q, %q; want %q and the refusal reason", chosen, reason, backend)
		}
		if strings.Contains(reason, "fake-secret-value") {
			t.Error("Choose exposed the key value")
		}
	}
}

func TestBackendUsesDeclaredClaudeProviderOnACopy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HRN_HOME", home)
	registered, err := agent.Get("claude")
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"bedrock", "plan", ""} {
		p := prefs.Prefs{Billing: "metered"}
		if target != "" {
			p.Providers = map[string]prefs.Provider{"claude": {Target: target}}
		}
		if err := prefs.Save(home, p); err != nil {
			t.Fatal(err)
		}
		got, err := Backend("claude")
		if err != nil {
			t.Fatal(err)
		}
		want := p.ProviderTarget("claude")
		if (got == registered) != (want == "") || got.(*agent.CLIBackend).ProviderTarget != want ||
			registered.(*agent.CLIBackend).ProviderTarget != "" {
			t.Fatalf("target %q: configured %p, registered %p", target, got, registered)
		}
	}
}
