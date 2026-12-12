package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/followup"
	"github.com/cristiangirlea/harness/internal/limits"
	"github.com/cristiangirlea/harness/internal/prefs"
	"github.com/cristiangirlea/harness/internal/retrieval"
	"github.com/cristiangirlea/harness/internal/runlog"
	"github.com/cristiangirlea/harness/internal/tools"
)

func TestBackendsShowsModelLimits(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t)
	now := time.Now()
	reset := now.Add(time.Hour)
	for _, hit := range []struct {
		model string
		until time.Time
	}{{"Fable", reset}, {"Opus", now.Add(-time.Hour)}} {
		if err := limits.Note("claude", agent.Result{Status: agent.StatusLimited, LimitModel: hit.model, LimitResets: hit.until}); err != nil {
			t.Fatal(err)
		}
	}
	out, err := captureStdout(t, func() error { return cmdBackends(nil) })
	if err != nil {
		t.Fatal(err)
	}
	want := "Fable limit until " + reset.Local().Format("Jan 2 15:04")
	if got := string(out); !strings.Contains(got, want) || strings.Contains(got, "Opus limit") || strings.Contains(got, "at its usage limit") {
		t.Errorf("want %q alone in the limit listing, got:\n%s", want, got)
	}
}

// scripted is a backend whose answer a test chooses.
type scripted struct {
	name string
	run  func(agent.Task) agent.Result
}

func (s scripted) Name() string            { return s.name }
func (s scripted) Detect() (string, error) { return "built-in stub", nil }
func (s scripted) Run(_ context.Context, task agent.Task, _ func(agent.Event)) agent.Result {
	res := s.run(task)
	res.Backend = s.name
	return res
}

// standIn puts scripted backends in place of claude and codex for one test,
// so no real CLI can run, and restores them afterwards. codex reaches its
// limit; claude finishes.
func standIn(t *testing.T) {
	t.Helper()
	// A key in the environment would keep the partner from standing in.
	for _, name := range append(followup.MeteredEnv("claude"), followup.MeteredEnv("codex")...) {
		t.Setenv(name, "")
	}
	for _, s := range []scripted{
		{"codex", func(agent.Task) agent.Result {
			return agent.Result{Status: agent.StatusLimited, Error: "You've hit your usage limit.",
				Final: "Half done.", LimitResets: time.Now().Add(time.Hour)}
		}},
		{"claude", func(agent.Task) agent.Result {
			return agent.Result{Status: agent.StatusOK, Final: "finished", Turns: 1}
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

func TestRunCarriesALimitedRunOnOnTheOtherBackend(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t)
	code, err := cmdRun([]string{"-b", "codex", "-C", t.TempDir(), "--mode", "auto", "fix", "it"})
	if code != 0 || err != nil {
		t.Fatalf("code=%d err=%v: the carried-on run finished", code, err)
	}
	recs, err := runlog.List(5)
	if err != nil || len(recs) != 2 {
		t.Fatalf("runs = %d (%v), want the limited one and its carry-on", len(recs), err)
	}
	for _, rec := range recs {
		if want := agent.ResolveSetup(rec.Backend, rec.Task); !reflect.DeepEqual(rec.Setup, want) {
			t.Errorf("setup for %s = %+v, want %+v", rec.Backend, rec.Setup, want)
		}
	}
	// Ids made in the same second sort by their random part, so by backend.
	limited, carried := recs[1], recs[0]
	if carried.Backend == "codex" {
		limited, carried = carried, limited
	}
	if limited.Backend != "codex" || limited.Result.Status != agent.StatusLimited {
		t.Errorf("first run: %s %s", limited.Backend, limited.Result.Status)
	}
	if carried.Backend != "claude" || carried.Continues != limited.ID || carried.Result.Status != agent.StatusOK {
		t.Errorf("second run: %s continues %q, %s", carried.Backend, carried.Continues, carried.Result.Status)
	}
	if carried.Task.Mode != agent.ModeAuto {
		t.Errorf("mode = %s, want the limited run's", carried.Task.Mode)
	}
	if limits.Until("codex", time.Now()).IsZero() {
		t.Error("codex's limit was not remembered")
	}
}

func TestCarryOnTurnCapFollowsBackend(t *testing.T) {
	for _, from := range []string{"claude", "codex"} {
		t.Run(from, func(t *testing.T) {
			t.Setenv("HRN_HOME", t.TempDir())
			standIn(t)
			to, want := "claude", 30
			if from == "claude" {
				to, want = "codex", 0
			}
			got := -99
			agent.Register(scripted{from, func(agent.Task) agent.Result {
				return agent.Result{Status: agent.StatusLimited, Error: "You've hit your usage limit.", LimitResets: time.Now().Add(time.Hour)}
			}})
			agent.Register(scripted{to, func(task agent.Task) agent.Result { got = task.MaxTurns; return agent.Result{Status: agent.StatusOK} }})
			code, err := cmdRun([]string{"-b", from, "-C", t.TempDir(), "--mode", "auto", "--purpose", "review", "work"})
			if code != 0 || err != nil || got != want {
				t.Fatalf("code=%d err=%v cap=%d want=%d", code, err, got, want)
			}
			recs, err := runlog.List(5)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, rec := range recs {
				if rec.Backend == to {
					found = true
					if rec.Task.MaxTurns != want {
						t.Errorf("record cap=%d want=%d", rec.Task.MaxTurns, want)
					}
				}
			}
			if !found {
				t.Fatal("missing carry-on record")
			}
		})
	}
}

func TestRunStartsOnTheOtherBackendWhileALimitIsRemembered(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t)
	_ = limits.Note("codex", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)})
	code, err := cmdRun([]string{"-b", "codex", "-m", "gpt-5.5", "-C", t.TempDir(), "fix", "it"})
	if code != 0 || err != nil {
		t.Fatalf("code=%d err=%v", code, err)
	}
	recs, _ := runlog.List(5)
	if len(recs) != 1 || recs[0].Backend != "claude" {
		t.Fatalf("runs = %+v, want one on claude", recs)
	}
	if recs[0].Task.Model != "" {
		t.Errorf("model = %q: the one typed was for codex", recs[0].Task.Model)
	}
	events, _ := runlog.Events(recs[0].ID)
	said := false
	for _, e := range events {
		said = said || e.Kind == agent.EventInfo && strings.Contains(e.Text, "codex is at its usage limit")
	}
	if !said {
		t.Error("the run does not say why it started on claude")
	}
}

func TestRunExplainsAMeteredPartnerBeforeStartingAndKeepsItsModel(t *testing.T) {
	for _, continuing := range []bool{false, true} {
		t.Run(fmt.Sprint(continuing), func(t *testing.T) {
			t.Setenv("HRN_HOME", t.TempDir())
			standIn(t)
			t.Setenv("ANTHROPIC_API_KEY", "fake-secret-value")
			dir := t.TempDir()
			args := []string{"-b", "codex", "-m", "requested-model", "-C", dir}
			if continuing {
				rec, err := runlog.Create("codex", agent.Task{Prompt: "first", Dir: dir}, nil)
				if err != nil {
					t.Fatal(err)
				}
				if err := rec.Close(agent.Result{Backend: "codex", Status: agent.StatusOK}); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(rec.Dir(), "messages.json"), []byte(`{"model":"previous-model"}`), 0o644); err != nil {
					t.Fatal(err)
				}
				args = append(args, "--continue", rec.ID())
			}
			if err := limits.Note("codex", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)}); err != nil {
				t.Fatal(err)
			}
			called := false
			agent.Register(scripted{"codex", func(task agent.Task) agent.Result {
				called = true
				if task.Model != "requested-model" {
					t.Errorf("model = %q, want requested-model", task.Model)
				}
				events, err := runlog.Events(filepath.Base(task.RunDir))
				if err != nil {
					t.Fatal(err)
				}
				said := false
				for _, e := range events {
					said = said || e.Kind == agent.EventInfo && strings.Contains(e.Text, "ANTHROPIC_API_KEY") && strings.Contains(e.Text, "per token")
					if strings.Contains(e.Text, "fake-secret-value") {
						t.Error("event exposed the key value")
					}
				}
				if !said {
					t.Error("no metered partner reason before the backend started")
				}
				return agent.Result{Status: agent.StatusOK}
			}})
			if code, err := cmdRun(append(args, "fix it")); code != 0 || err != nil || !called {
				t.Fatalf("code=%d err=%v called=%v", code, err, called)
			}
		})
	}
}

func TestRunDoesNotCreateACarryOnAfterCancellation(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agent.Register(scripted{"codex", func(agent.Task) agent.Result {
		cancel()
		return agent.Result{Status: agent.StatusLimited, Error: "usage limit", LimitResets: time.Now().Add(time.Hour)}
	}})
	code, err := cmdRunContext(ctx, []string{"-b", "codex", "-C", t.TempDir(), "fix it"})
	if code != 1 || err != nil {
		t.Errorf("code=%d err=%v, want the limited run's exit code", code, err)
	}
	recs, err := runlog.List(5)
	if err != nil || len(recs) != 1 || recs[0].Backend != "codex" || recs[0].Result.Status != agent.StatusLimited {
		t.Fatalf("records = %+v, err=%v; want only the limited run", recs, err)
	}
	if limits.Until("codex", time.Now()).IsZero() {
		t.Error("codex's limit was not remembered in limits.json")
	}
}

func TestNoSwitchKeepsTheRunOnItsBackend(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t)
	// Remembered or not, the run stays.
	_ = limits.Note("codex", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)})
	code, _ := cmdRun([]string{"-b", "codex", "--no-switch", "-C", t.TempDir(), "fix", "it"})
	if code != 1 {
		t.Errorf("code = %d, want 1 for a limited run", code)
	}
	if recs, _ := runlog.List(5); len(recs) != 1 || recs[0].Backend != "codex" {
		t.Errorf("runs = %+v, want only the codex one", recs)
	}
}

type forkingScripted struct{ scripted }

func (forkingScripted) ForksSessions() bool { return true }

func TestPinnedContinuationAtARememberedLimit(t *testing.T) {
	for _, tc := range []struct {
		name, wait string
		noSwitch   bool
		guarded    bool
	}{
		{name: "without a budget", wait: "0s"},
		{name: "short budget", wait: "1m"},
		{name: "reset within budget", wait: "2m"},
		{name: "no-switch", wait: "2m", noSwitch: true},
		{name: "guarded", wait: "2m", guarded: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HRN_HOME", t.TempDir())
			t.Setenv("HRN_SERVER_URL", "")
			t.Setenv(tools.GuardedVar, "")
			standIn(t)
			slept := fakeWait(t)
			agent.Register(forkingScripted{scripted{"codex", func(task agent.Task) agent.Result {
				if task.ForkSession != "saved" {
					t.Errorf("forked session %q, want saved", task.ForkSession)
				}
				return agent.Result{Status: agent.StatusOK, Final: "finished"}
			}}})
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			first, err := runlog.Create("codex", agent.Task{Prompt: "first", Dir: dir}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := first.Close(agent.Result{Backend: "codex", Status: agent.StatusOK, Session: "saved",
				Retrieval: &retrieval.Record{Mode: "optional", Packet: &retrieval.Packet{VersionID: "v-1"},
					Scope: retrieval.Scope{Backend: "codex", Model: "m-1", TenantID: "t", ProjectID: "p", Revision: strings.Repeat("a", 40)}}}); err != nil {
				t.Fatal(err)
			}
			if err := limits.Note("codex", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(50 * time.Second)}); err != nil {
				t.Fatal(err)
			}
			args := []string{"--continue", first.ID(), "--resume", "--mode", "auto", "--wait-limit", tc.wait}
			if tc.noSwitch {
				args = append(args, "--no-switch")
			}
			if tc.guarded {
				t.Setenv(tools.GuardedVar, "1")
			}
			code, err := cmdRun(append(args, "go on"))
			recs, listErr := runlog.List(5)
			if listErr != nil {
				t.Fatal(listErr)
			}
			if tc.guarded {
				if code != 2 || !errors.Is(err, agent.ErrGuardedWait) || len(*slept) != 0 || len(recs) != 1 {
					t.Fatalf("code=%d err=%v slept=%v runs=%d, want ErrGuardedWait before starting or sleeping", code, err, *slept, len(recs))
				}
				return
			}
			if tc.wait != "2m" {
				if code != 2 || err == nil || !strings.Contains(err.Error(), "retrieval pin") ||
					!strings.Contains(err.Error(), "usage limit") || !strings.Contains(err.Error(), "not started") ||
					len(*slept) != 0 || len(recs) != 1 {
					t.Fatalf("code=%d err=%v slept=%v runs=%d, want a refusal naming the pin and limit", code, err, *slept, len(recs))
				}
				return
			}
			if code != 0 || err != nil || len(recs) != 2 {
				t.Fatalf("code=%d err=%v runs=%d, want codex to continue", code, err, len(recs))
			}
			follow := recs[0]
			if follow.ID == first.ID() {
				follow = recs[1]
			}
			if follow.Backend != "codex" || follow.Continues != first.ID() {
				t.Fatalf("follow-up on %s continuing %q, want codex continuing %s", follow.Backend, follow.Continues, first.ID())
			}
			if tc.noSwitch {
				if len(*slept) != 0 {
					t.Fatalf("--no-switch slept %v before continuing", *slept)
				}
			} else if len(*slept) != 1 || (*slept)[0] < 75*time.Second || !strings.Contains(follow.RouteNote, "waited for codex") {
				t.Fatalf("slept=%v route note=%q, want codex to continue after its reset", *slept, follow.RouteNote)
			}
		})
	}
}

func TestAPinnedContinuationOnAnotherModelDoesNotWaitForTheModelLimit(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	t.Setenv("HRN_SERVER_URL", "")
	t.Setenv(tools.GuardedVar, "")
	standIn(t)
	slept := fakeWait(t)
	var models []string
	agent.Register(forkingScripted{scripted{"codex", func(task agent.Task) agent.Result {
		models = append(models, task.Model)
		return agent.Result{Status: agent.StatusOK, Final: "finished"}
	}}})
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	first, err := runlog.Create("codex", agent.Task{Prompt: "first", Dir: dir, Options: agent.Options{Model: "spark-1"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Close(agent.Result{Backend: "codex", Model: "spark-1", Status: agent.StatusOK, Session: "saved",
		Retrieval: &retrieval.Record{Mode: "optional", Packet: &retrieval.Packet{VersionID: "v-1"},
			Scope: retrieval.Scope{Backend: "codex", Model: "m-1", TenantID: "t", ProjectID: "p", Revision: strings.Repeat("a", 40)}}}); err != nil {
		t.Fatal(err)
	}
	if err := limits.NoteAccount("codex", "", agent.Result{Status: agent.StatusLimited, LimitModel: "Spark", LimitResets: time.Now().Add(time.Hour)}, "spark-1"); err != nil {
		t.Fatal(err)
	}
	code, err := cmdRun([]string{"--continue", first.ID(), "--resume", "--mode", "auto", "--wait-limit", "2h", "-m", "other-1", "go on"})
	if code != 0 || err != nil || len(*slept) != 0 || len(models) != 1 || models[0] != "other-1" {
		t.Fatalf("code=%d err=%v slept=%v models=%q, want other-1 to continue without waiting for Spark", code, err, *slept, models)
	}
}

func TestContinuingALimitedBackendGoesToTheOtherOne(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t)
	dir := t.TempDir()
	// A finished claude run, then claude's limit remembered.
	if code, err := cmdRun([]string{"-b", "claude", "-C", dir, "first"}); code != 0 || err != nil {
		t.Fatalf("code=%d err=%v", code, err)
	}
	recs, _ := runlog.List(1)
	first := recs[0].ID
	_ = limits.Note("claude", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)})

	// The codex stand-in ends limited, and claude is limited too, so nothing
	// carries it further; what matters is that the follow-up went to codex.
	cmdRun([]string{"--continue", first, "again"})
	recs, _ = runlog.List(5)
	if len(recs) != 2 {
		t.Fatalf("runs = %d, want the first and one follow-up", len(recs))
	}
	follow := recs[0]
	if follow.ID == first {
		follow = recs[1]
	}
	if follow.Backend != "codex" || follow.Continues != first {
		t.Errorf("follow-up on %s continuing %q, want codex continuing %s", follow.Backend, follow.Continues, first)
	}
}

func TestWhenBothReachTheirLimitBothAreRemembered(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t)
	orig, _ := agent.Get("claude")
	agent.Register(scripted{"claude", func(agent.Task) agent.Result {
		return agent.Result{Status: agent.StatusLimited, Error: "You've hit your session limit.", LimitResets: time.Now().Add(2 * time.Hour)}
	}})
	t.Cleanup(func() { agent.Register(orig) })

	if code, _ := cmdRun([]string{"-b", "codex", "-C", t.TempDir(), "fix", "it"}); code != 1 {
		t.Errorf("code = %d, want 1: both ended limited", code)
	}
	if recs, _ := runlog.List(5); len(recs) != 2 {
		t.Errorf("runs = %d, want the limited run and one carry-on, no third", len(recs))
	}
	for _, name := range []string{"codex", "claude"} {
		if limits.Until(name, time.Now()).IsZero() {
			t.Errorf("%s's limit was not remembered", name)
		}
	}
}

func TestLimitCarryOnRecordsContextWarning(t *testing.T) {
	for _, tokens := range []int64{150000, 150001} {
		t.Run(fmt.Sprint(tokens), func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("HRN_HOME", t.TempDir())
			standIn(t)
			w, err := runlog.Create("claude", agent.Task{Prompt: "first", Dir: dir}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(w.Dir(), "messages.json"), []byte(`{"model":"stub"}`), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(agent.Result{Backend: "claude", Status: agent.StatusOK, ContextTokens: tokens}); err != nil {
				t.Fatal(err)
			}
			code, err := cmdRun([]string{"--continue", w.ID(), "-b", "codex", "again"})
			if code != 0 || err != nil {
				t.Fatalf("carry-on: code=%d err=%v", code, err)
			}
			recs, err := runlog.List(0)
			if err != nil {
				t.Fatal(err)
			}
			found := 0
			for _, rec := range recs {
				if rec.Backend != "claude" || rec.ID == w.ID() {
					continue
				}
				found++
				prev, err := runlog.Load(rec.Continues)
				if err != nil || prev.Backend != "codex" || prev.Result.Status != agent.StatusLimited || prev.Continues != w.ID() {
					t.Fatalf("carry-on predecessor = %+v, err=%v", prev, err)
				}
				events, err := runlog.Events(rec.ID)
				if err != nil {
					t.Fatal(err)
				}
				count := 0
				for _, e := range events {
					if e.Kind == agent.EventInfo && strings.Contains(e.Text, "short hand-over") {
						count++
						if !strings.Contains(e.Text, w.ID()) || !strings.Contains(e.Text, fmt.Sprintf("%d tokens", tokens)) {
							t.Errorf("wrong warning: %q", e.Text)
						}
					}
				}
				want := 0
				if tokens > 150000 {
					want = 1
				}
				if count != want {
					t.Errorf("carry-on recorded warnings = %d, want %d", count, want)
				}
			}
			if found != 1 {
				t.Fatalf("carry-on records = %d, want 1", found)
			}
		})
	}
}

// resumingAgy resumes its conversation in place and tries a second
// continuation of prev while it runs.
type resumingAgy struct {
	scripted
	prev    string
	refused *error
}

func (s resumingAgy) ForksSessions() bool { return true }
func (s resumingAgy) Capabilities() agent.Capabilities {
	return agent.Capabilities{Modes: []agent.Mode{agent.ModeReadOnly, agent.ModeAuto, agent.ModeYolo}, Sessions: "resume"}
}
func (s resumingAgy) Run(ctx context.Context, task agent.Task, emit func(agent.Event)) agent.Result {
	p, err := followup.Make(followup.Request{RunID: s.prev})
	if err == nil {
		p.Release()
	}
	*s.refused = err
	res := s.scripted.Run(ctx, task, emit)
	res.Session = task.ForkSession
	return res
}

func TestRunReleasesAnAgyConversationAfterCarryingALimitedRunOn(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t)
	if err := prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: []string{"agy", "codex"}}); err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w, err := runlog.Create("agy", agent.Task{Prompt: "implement the parser", Dir: dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(agent.Result{Backend: "agy", Status: agent.StatusOK, Session: "conversation-1", Final: "Parser done."}); err != nil {
		t.Fatal(err)
	}
	var refused error
	orig, err := agent.Get("agy")
	if err != nil {
		t.Fatal(err)
	}
	agent.Register(resumingAgy{scripted{"agy", func(agent.Task) agent.Result {
		return agent.Result{Status: agent.StatusOK, Final: "finished", Turns: 1}
	}}, w.ID(), &refused})
	t.Cleanup(func() { agent.Register(orig) })

	code, err := cmdRun([]string{"-b", "codex", "--continue", w.ID(), "again"})
	if code != 0 || err != nil {
		t.Fatalf("code=%d err=%v: agy should have carried the limited run on", code, err)
	}
	if refused == nil || !strings.Contains(refused.Error(), "another hrn run") {
		t.Fatalf("the carry-on did not hold the conversation: %v", refused)
	}
	p, err := followup.Make(followup.Request{RunID: w.ID()})
	if err != nil {
		t.Fatalf("the conversation was not released after the carry-on: %v", err)
	}
	p.Release()
}

func TestRunCarriesOnOnTheLocalAPIWhenEveryPlanIsLimited(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t)
	agent.Register(scripted{"claude", func(agent.Task) agent.Result {
		return agent.Result{Status: agent.StatusLimited, Error: "You've hit your usage limit.", LimitResets: time.Now().Add(time.Hour)}
	}})
	var key atomic.Value
	key.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key.Store(r.Header.Get("x-api-key"))
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"role\":\"assistant\",\"model\":\"local\",\"usage\":{\"input_tokens\":5}}}\n\n"+
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n"+
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"local answer\"}}\n\n"+
			"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n"+
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\n"+
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer srv.Close()
	var decoy atomic.Int32
	paid := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { decoy.Add(1) }))
	defer paid.Close()
	t.Setenv("ANTHROPIC_BASE_URL", paid.URL)
	if err := prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: []string{"codex", "claude", "api"}, LocalAPI: srv.URL}); err != nil {
		t.Fatal(err)
	}
	_ = followup.Note("claude", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)}, "")
	code, err := cmdRun([]string{"-b", "codex", "-C", t.TempDir(), "--mode", "auto", "fix", "it"})
	if code != 0 || err != nil {
		t.Fatalf("code=%d err=%v: the local carry-on finished", code, err)
	}
	if k := key.Load().(string); k == "" || k == "sk-test-value" {
		t.Fatalf("the local endpoint got key %q", k)
	}
	recs, err := runlog.List(5)
	if err != nil || len(recs) != 2 {
		t.Fatalf("runs = %d (%v), want the limited one and its carry-on", len(recs), err)
	}
	carried := recs[0]
	if carried.Backend != "api" {
		carried = recs[1]
	}
	if carried.Backend != "api" || carried.Continues == "" || carried.Result.Status != agent.StatusOK || carried.Result.Final != "local answer" {
		t.Fatalf("carry-on: %s continues %q, %s %q", carried.Backend, carried.Continues, carried.Result.Status, carried.Result.Final)
	}
	// With both limits remembered, the next run starts on the local api.
	key.Store("")
	if code, err := cmdRun([]string{"-b", "codex", "-C", t.TempDir(), "again"}); code != 0 || err != nil || key.Load() == "" {
		t.Fatalf("code=%d err=%v: the moved run did not reach the local endpoint", code, err)
	}
	// A continuation inherits api; once a key is set it is refused, never sent on the key.
	for _, name := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "sk-test-value")
			code, err := cmdRun([]string{"--continue", carried.ID, "more"})
			if code == 0 || err == nil || !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), "sk-test-value") {
				t.Fatalf("code=%d err=%v", code, err)
			}
		})
	}
	if n := decoy.Load(); n != 0 {
		t.Fatalf("ANTHROPIC_BASE_URL got %d requests", n)
	}
}

func TestRunRoutesOrRefusesALimitedContinuationAccount(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t)
	agent.Register(scripted{"codex", func(agent.Task) agent.Result {
		return agent.Result{Status: agent.StatusOK, Final: "finished"}
	}})
	p := prefs.Prefs{Accounts: map[string][]prefs.Account{"claude": {
		{Name: "team-a", Home: t.TempDir()}, {Name: "team-b", Home: t.TempDir()},
	}}}
	if err := prefs.Save(runlog.Home(), p); err != nil {
		t.Fatal(err)
	}
	rec, err := runlog.Create("claude", agent.Task{Dir: t.TempDir()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rec.Close(agent.Result{Backend: "claude", Session: "saved", Account: "team-a", Status: agent.StatusOK}); err != nil {
		t.Fatal(err)
	}
	limited := agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)}
	if err := limits.NoteAccount("claude", "team-a", limited, ""); err != nil {
		t.Fatal(err)
	}
	args := []string{"--continue", rec.ID(), "finish"}
	if code, err := cmdRun(args); code != 0 || err != nil {
		t.Fatalf("routed continuation: %d, %v", code, err)
	}
	recs, err := runlog.List(5)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, run := range recs {
		if run.Continues == rec.ID() {
			found = run.Backend == "codex" && run.ContinueRoute == "transcript_transfer" &&
				strings.Contains(run.RouteNote, "claude@team-a is at its usage limit")
		}
	}
	if !found {
		t.Error("missing codex hand-over with the account limit reason")
	}
	if err := limits.Note("codex", limited); err != nil {
		t.Fatal(err)
	}
	code, err := cmdRun(args)
	if code != 2 || err == nil || !strings.Contains(err.Error(), "claude@team-a is at its usage limit") ||
		!strings.HasSuffix(err.Error(), "; use --fresh to continue on another account") {
		t.Fatalf("refused continuation: %d, %v", code, err)
	}
}

// nearlySpentCodex points CODEX_HOME at a session saying 2% of the 5h window is left.
func nearlySpentCodex(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	dir := filepath.Join(home, "sessions", "2026", "01", "01")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf(`{"timestamp":%q,"payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":98,"window_minutes":300,"resets_at":%d}}}}`,
		time.Now().Format(time.RFC3339), time.Now().Add(time.Hour).Unix())
	if err := os.WriteFile(filepath.Join(dir, "rollout.jsonl"), []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func saidInfo(t *testing.T, id, want string) bool {
	t.Helper()
	events, _ := runlog.Events(id)
	for _, e := range events {
		if e.Kind == agent.EventInfo && strings.Contains(e.Text, want) {
			return true
		}
	}
	return false
}

func TestRunOnANamedNearlySpentBackendStartsOnTheOtherOne(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t)
	nearlySpentCodex(t)
	cmdRun([]string{"-b", "codex", "-C", t.TempDir(), "fix", "it"})
	recs, _ := runlog.List(5)
	var first runlog.Record
	for _, r := range recs {
		if r.Continues == "" {
			first = r
		}
	}
	if first.Backend != "claude" {
		t.Fatalf("first run on %q, want claude: codex is nearly spent", first.Backend)
	}
	if !saidInfo(t, first.ID, "codex has 2.0% of its 5h window left") {
		t.Error("the run does not say why it started on claude")
	}
}

// pinnedRun is a run with retrieval on, bound to codex and model m-1 by its knowledge version.
func pinnedRun(dir string, extra ...string) []string {
	args := []string{"-b", "codex", "-m", "m-1", "--retrieval", "required", "--retrieval-tenant", "t", "--retrieval-project", "p",
		"--retrieval-revision", "0123456789012345678901234567890123456789", "--retrieval-version", "v-1", "-C", dir}
	return append(append(args, extra...), "fix", "it")
}

func TestARetrievalPinnedRunIsRefusedOnItsLimitedBackend(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	t.Setenv("HRN_SERVER_URL", "")
	standIn(t)
	if err := limits.Note("codex", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	code, err := cmdRun(pinnedRun(t.TempDir()))
	if code != 2 || err == nil {
		t.Fatalf("code=%d err=%v, want a refusal", code, err)
	}
	for _, want := range []string{"codex is at its usage limit", "to keep its retrieval pin", "--wait-limit", "--no-switch"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q does not say %q", err, want)
		}
	}
	if recs, _ := runlog.List(5); len(recs) != 0 {
		t.Fatalf("a refused run recorded %d runs, the first on %s", len(recs), recs[0].Backend)
	}
	// --no-switch is the way to try a limit that may have lifted.
	cmdRun(pinnedRun(t.TempDir(), "--no-switch"))
	if recs, _ := runlog.List(5); len(recs) != 1 || recs[0].Backend != "codex" || recs[0].Task.Model != "m-1" {
		t.Fatalf("--no-switch did not start it on codex with m-1: %+v", recs)
	}
}

func TestARetrievalPinnedRunIsRefusedWhenNoWaitCanStartIt(t *testing.T) {
	for name, tc := range map[string]struct {
		accounts bool
		extra    []string
		want     string
	}{
		"wait shorter than the reset": {extra: []string{"--mode", "auto", "--wait-limit", "1m"}, want: "not waiting"},
		"every account limited":       {accounts: true, want: "codex accounts are all at their usage limit"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HRN_HOME", t.TempDir())
			t.Setenv("HRN_SERVER_URL", "")
			standIn(t)
			t.Setenv(tools.GuardedVar, "") // the test is the operator, who may set wait_limit
			limited := agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)}
			if tc.accounts {
				p := prefs.Prefs{Accounts: map[string][]prefs.Account{"codex": {{Name: "a", Home: t.TempDir()}, {Name: "b", Home: t.TempDir()}}}}
				if err := prefs.Save(runlog.Home(), p); err != nil {
					t.Fatal(err)
				}
				for _, a := range []string{"a", "b"} {
					if err := limits.NoteAccount("codex", a, limited, ""); err != nil {
						t.Fatal(err)
					}
				}
			} else if err := limits.Note("codex", limited); err != nil {
				t.Fatal(err)
			}
			code, err := cmdRun(pinnedRun(t.TempDir(), tc.extra...))
			if code != 2 || err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "to keep its retrieval pin; ") ||
				!strings.Contains(err.Error(), "not started") {
				t.Fatalf("code=%d err=%v, want a refusal saying %q", code, err, tc.want)
			}
			if recs, _ := runlog.List(5); len(recs) != 0 {
				t.Fatalf("a refused run recorded %d runs", len(recs))
			}
		})
	}
}

func TestARetrievalPinnedRunWaitsOnlyForItsOwnResetBeforeItStarts(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	t.Setenv("HRN_SERVER_URL", "")
	standIn(t)
	t.Setenv(tools.GuardedVar, "") // the test is the operator, who may set wait_limit
	slept := fakeWait(t)
	var claudeCalls atomic.Int32
	agent.Register(scripted{"claude", func(agent.Task) agent.Result {
		claudeCalls.Add(1)
		return agent.Result{Status: agent.StatusOK, Final: "finished", Turns: 1}
	}})
	for b, in := range map[string]time.Duration{"codex": 50 * time.Second, "claude": 20 * time.Second} {
		if err := limits.Note(b, agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(in)}); err != nil {
			t.Fatal(err)
		}
	}
	cmdRun(pinnedRun(t.TempDir(), "--mode", "auto", "--wait-limit", "2m"))
	if claudeCalls.Load() != 0 {
		t.Fatal("the pinned run started on claude after claude's sooner reset")
	}
	if len(*slept) == 0 || (*slept)[0] < 50*time.Second+followup.WaitMargin-5*time.Second {
		t.Fatalf("slept %v, want a wait for codex's reset in 50s plus the margin", *slept)
	}
	if recs, _ := runlog.List(5); len(recs) == 0 || recs[len(recs)-1].Backend != "codex" || recs[len(recs)-1].Task.Model != "m-1" {
		t.Fatalf("runs %+v, want the first on codex with m-1", recs)
	}
}

func TestContinuingANearlySpentBackendGoesToTheOtherOne(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t)
	nearlySpentCodex(t)
	dir := t.TempDir()
	rec, err := runlog.Create("codex", agent.Task{Prompt: "first", Dir: dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rec.Close(agent.Result{Backend: "codex", Status: agent.StatusOK}); err != nil {
		t.Fatal(err)
	}
	if code, err := cmdRun([]string{"--continue", rec.ID(), "again"}); code != 0 || err != nil {
		t.Fatalf("code=%d err=%v", code, err)
	}
	// Runs started in one second do not sort by start, so the follow-up is found by what it continues.
	recs, _ := runlog.List(5)
	var follow runlog.Record
	for _, r := range recs {
		if r.Continues == rec.ID() {
			follow = r
		}
	}
	if follow.Backend != "claude" {
		t.Fatalf("follow-up on %s continuing %q, want claude continuing %s", follow.Backend, follow.Continues, rec.ID())
	}
	if !saidInfo(t, follow.ID, "codex has 2.0% of its 5h window left") {
		t.Error("the follow-up does not say why it started on claude")
	}
}

// fakeWait replaces the reset wait's sleep for one test and records what it was asked for.
func fakeWait(t *testing.T) *[]time.Duration {
	t.Helper()
	var slept []time.Duration
	orig := followup.WaitSleep
	followup.WaitSleep = func(ctx context.Context, d time.Duration) error {
		slept = append(slept, d)
		return ctx.Err()
	}
	t.Cleanup(func() { followup.WaitSleep = orig })
	return &slept
}

// limitedOnce is codex reaching its limit for a second, then finishing once it has reset.
func limitedOnce(t *testing.T, resets time.Duration) *atomic.Int32 {
	t.Helper()
	standIn(t)
	t.Setenv(tools.GuardedVar, "") // the test is the operator, who may set wait_limit
	var calls atomic.Int32
	agent.Register(scripted{"codex", func(agent.Task) agent.Result {
		if calls.Add(1) == 1 {
			return agent.Result{Status: agent.StatusLimited, Error: "You've hit your usage limit.", LimitResets: time.Now().Add(resets)}
		}
		return agent.Result{Status: agent.StatusOK, Final: "finished", Turns: 1}
	}})
	if err := limits.Note("claude", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	return &calls
}

func hasInfo(t *testing.T, id, want string) bool {
	t.Helper()
	events, err := runlog.Events(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.Kind == agent.EventInfo && strings.Contains(e.Text, want) {
			return true
		}
	}
	return false
}

func TestRunWaitsForTheResetWhenBothPlansAreOutThenCarriesOn(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	slept := fakeWait(t)
	calls := limitedOnce(t, 20*time.Second)
	code, err := cmdRun([]string{"-b", "codex", "-C", t.TempDir(), "--mode", "auto", "--wait-limit", "1m", "fix", "it"})
	if code != 0 || err != nil {
		t.Fatalf("code=%d err=%v: the run should wait for codex's reset and finish", code, err)
	}
	recs, err := runlog.List(5)
	if err != nil || len(recs) != 2 || calls.Load() != 2 {
		t.Fatalf("runs = %d (%v), calls = %d; want the limited run and one carry-on", len(recs), err, calls.Load())
	}
	carried := recs[0]
	if carried.Continues == "" {
		carried = recs[1]
	}
	if carried.Backend != "codex" || carried.Result.Status != agent.StatusOK || carried.Task.WaitLimit != agent.Duration(time.Minute) {
		t.Fatalf("carry-on: %s %s, wait_limit %s", carried.Backend, carried.Result.Status, carried.Task.WaitLimit)
	}
	if !hasInfo(t, carried.ID, "waited for codex's usage limit to reset") {
		t.Error("the carry-on does not record the wait")
	}
	if len(*slept) != 1 || (*slept)[0] > time.Minute {
		t.Errorf("slept %v, want one wait up to codex's reset", *slept)
	}
}

func TestRunWithoutWaitLimitStaysLimited(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	slept := fakeWait(t)
	calls := limitedOnce(t, time.Second)
	if code, _ := cmdRun([]string{"-b", "codex", "-C", t.TempDir(), "fix", "it"}); code != 1 || calls.Load() != 1 || len(*slept) != 0 {
		t.Fatalf("code=%d calls=%d: without --wait-limit the run ends limited", code, calls.Load())
	}
}

func TestRunWaitsBeforeStartingWhenBothPlansAreOut(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	slept := fakeWait(t)
	calls := limitedOnce(t, time.Second)
	calls.Store(1) // codex finishes at once: only its remembered limit is in the way
	if err := limits.Note("codex", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(20 * time.Second)}); err != nil {
		t.Fatal(err)
	}
	code, err := cmdRun([]string{"-b", "codex", "-C", t.TempDir(), "--wait-limit", "1m", "fix", "it"})
	if code != 0 || err != nil {
		t.Fatalf("code=%d err=%v", code, err)
	}
	recs, err := runlog.List(5)
	if err != nil || len(recs) != 1 || recs[0].Backend != "codex" {
		t.Fatalf("runs = %+v (%v), want one codex run after the wait", recs, err)
	}
	if !hasInfo(t, recs[0].ID, "waited for codex's usage limit to reset") {
		t.Error("the run does not record the wait")
	}
	if len(*slept) != 1 {
		t.Errorf("slept %v, want one wait before the start", *slept)
	}
}

func TestRunCanceledWhileWaitingToStartEndsWithoutARun(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	calls := limitedOnce(t, time.Second)
	if err := limits.Note("codex", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(20 * time.Second)}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	orig := followup.WaitSleep
	followup.WaitSleep = func(ctx context.Context, _ time.Duration) error { cancel(); return ctx.Err() }
	t.Cleanup(func() { followup.WaitSleep = orig })
	code, err := cmdRunContext(ctx, []string{"-b", "codex", "-C", t.TempDir(), "--wait-limit", "1m", "fix", "it"})
	if code == 0 || err == nil || !strings.Contains(err.Error(), "canceled while waiting") || calls.Load() != 0 {
		t.Fatalf("code=%d err=%v calls=%d, want the wait canceled before any run", code, err, calls.Load())
	}
	if recs, _ := runlog.List(5); len(recs) != 0 {
		t.Fatalf("%d runs recorded, want none", len(recs))
	}
}

func TestRunWaitsOnceWithinOneBoundForItsStartAndItsCarryOn(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	slept := fakeWait(t)
	calls := limitedOnce(t, 20*time.Second)
	// The wait before the start takes almost all of the minute, so the limited result cannot wait again.
	if err := limits.Note("codex", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(25 * time.Second)}); err != nil {
		t.Fatal(err)
	}
	code, _ := cmdRun([]string{"-b", "codex", "-C", t.TempDir(), "--wait-limit", "1m", "fix", "it"})
	if code != 1 || calls.Load() != 1 {
		t.Fatalf("code=%d calls=%d; want the run limited once, with no carry-on", code, calls.Load())
	}
	if len(*slept) != 1 || (*slept)[0] > time.Minute {
		t.Fatalf("slept %v, want only the wait before the start, within the minute", *slept)
	}
}

func TestRunDoesNotStartOnABackendDisabledDuringTheWait(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	calls := limitedOnce(t, time.Second)
	calls.Store(1)
	if err := prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: []string{"codex", "claude"}}); err != nil {
		t.Fatal(err)
	}
	if err := limits.Note("codex", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(20 * time.Second)}); err != nil {
		t.Fatal(err)
	}
	orig := followup.WaitSleep
	followup.WaitSleep = func(context.Context, time.Duration) error {
		return prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: []string{"claude"}})
	}
	t.Cleanup(func() { followup.WaitSleep = orig })
	code, err := cmdRun([]string{"-b", "codex", "-C", t.TempDir(), "--wait-limit", "1m", "fix", "it"})
	if code == 0 || err == nil || !strings.Contains(err.Error(), "no longer enabled") || calls.Load() != 1 {
		t.Fatalf("code=%d err=%v calls=%d; want codex refused after the wait, never started", code, err, calls.Load())
	}
	if recs, _ := runlog.List(5); len(recs) != 0 {
		t.Fatalf("%d runs recorded, want none", len(recs))
	}
}
