package limits

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/cristiangirlea/harness/internal/kernel"
)

func TestAccountLimitsKeepOldBackendKey(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	now := time.Now().Truncate(time.Second)
	res := kernel.Result{Status: kernel.StatusLimited, LimitResets: now.Add(time.Hour)}

	old := fmt.Sprintf(`{"codex":{"until":%q,"reason":"old limit"}}`, res.LimitResets.Format(time.RFC3339))
	if err := os.WriteFile(path(), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	res.LimitResets = now.Add(2 * time.Hour)
	if err := NoteAccount("codex", "team-a", res, ""); err != nil {
		t.Fatal(err)
	}
	if got := Until("codex", now); !got.Equal(now.Add(time.Hour)) {
		t.Fatalf("backend limit: %v", got)
	}
	if got := UntilModel("codex", "", "gpt", now); !got.Equal(now.Add(time.Hour)) {
		t.Fatalf("old limit for a named model: %v", got)
	}
	if got := UntilAccount("codex", "team-a", now); !got.Equal(res.LimitResets) {
		t.Fatalf("account limit: %v", got)
	}
	if !UntilAccount("codex", "team-b", now).IsZero() || !UntilAccount("codex", "team-a", res.LimitResets).IsZero() {
		t.Fatal("unrelated or expired limit")
	}
}

func TestModelLimits(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	now := time.Now()
	reset := now.Add(time.Hour)
	res := kernel.Result{Status: kernel.StatusLimited, LimitResets: reset, LimitModel: "Fable"}
	for _, account := range []string{"", "team-a"} {
		requested := "claude-fable-5-2"
		if account == "team-a" {
			requested = ""
		}
		if err := NoteAccount("claude", account, res, requested); err != nil {
			t.Fatal(err)
		}
		if e := load()[accountKey("claude", account)+"#fable"]; !e.Until.Equal(reset) || e.Model != "Fable" || e.DefaultModel != (requested == "") {
			t.Errorf("account %q: stored entry = %+v", account, e)
		}
		for _, model := range []string{"FABLE", "claude-fable-5-2", "sonnet", ""} {
			want := time.Time{}
			if model == "FABLE" || model == "claude-fable-5-2" || model == "" && requested == "" {
				want = reset
			}
			if got := UntilModel("claude", account, model, now); !got.Equal(want) {
				t.Errorf("account %q model %q: reset = %v, want %v", account, model, got, want)
			}
		}
		if got := UntilAccount("claude", account, now); !got.IsZero() {
			t.Errorf("account %q: plan reset = %v", account, got)
		}
	}
	if got := Status("claude", now); got != "" {
		t.Errorf("Status = %q", got)
	}
	for _, planReset := range []time.Time{now.Add(time.Minute), now.Add(2 * time.Hour)} {
		if err := Note("claude", kernel.Result{Status: kernel.StatusLimited, LimitResets: planReset}); err != nil {
			t.Fatal(err)
		}
		want := reset
		if planReset.After(reset) {
			want = planReset
		}
		if got := UntilModel("claude", "", "fable", now); !got.Equal(want) {
			t.Errorf("combined reset = %v, want %v", got, want)
		}
	}
}

func TestModelLimitOverwriteKeepsDefaultUntilExpiry(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	now := time.Now()
	res := kernel.Result{Status: kernel.StatusLimited, LimitModel: "Fable", LimitResets: now.Add(time.Hour)}
	if err := NoteAccount("claude", "", res, ""); err != nil {
		t.Fatal(err)
	}
	res.LimitResets = now.Add(2 * time.Hour)
	if err := NoteAccount("claude", "", res, "claude-fable-5-2"); err != nil {
		t.Fatal(err)
	}
	if got := UntilModel("claude", "", "", now); !got.Equal(res.LimitResets) {
		t.Errorf("default model reset = %v, want %v", got, res.LimitResets)
	}
	expired := res
	expired.LimitResets = now.Add(-time.Hour)
	if err := NoteAccount("claude", "", expired, ""); err != nil {
		t.Fatal(err)
	}
	if err := NoteAccount("claude", "", res, "claude-fable-5-2"); err != nil {
		t.Fatal(err)
	}
	if got := UntilModel("claude", "", "", now); !got.IsZero() {
		t.Errorf("expired default model reset carried forward: %v", got)
	}
}

func TestLoadsLiteralPlanWideLimits(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	raw := []byte(`{"claude":{"until":"2026-12-11T13:00:00Z"},"claude@team-a":{"until":"2026-12-11T14:00:00Z","reason":"usage limit"}}`)
	if err := os.WriteFile(path(), raw, 0600); err != nil {
		t.Fatal(err)
	}
	for account, reset := range map[string]time.Time{"": now.Add(time.Hour), "team-a": now.Add(2 * time.Hour)} {
		for _, model := range []string{"", "fable", "opus"} {
			if got := UntilModel("claude", account, model, now); !got.Equal(reset) {
				t.Errorf("account %q model %q: reset = %v, want %v", account, model, got, reset)
			}
		}
	}
}
