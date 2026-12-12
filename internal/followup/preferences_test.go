package followup

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/limits"
	"github.com/cristiangirlea/harness/internal/prefs"
	"github.com/cristiangirlea/harness/internal/prefs/prefstest"
	"github.com/cristiangirlea/harness/internal/runlog"
)

func TestMeteredPolicyUsesEnabledInstalledBackendsInOrder(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t, true, true)
	t.Setenv("CODEX_API_KEY", "test")
	for _, backend := range []stub{{"opencode", false}, {"gemini", true}} {
		orig, _ := agent.Get(backend.name)
		agent.Register(backend)
		t.Cleanup(func() { agent.Register(orig) })
	}
	p := prefs.Prefs{Billing: "metered"}
	if err := prefs.Save(runlog.Home(), p); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if ok, why := Ready("codex", now, nil); !ok || why != "" {
		t.Errorf("metered codex: %v, %q", ok, why)
	}
	if got := Partner("claude", now, nil); got != "codex" {
		t.Errorf("partner without enabled list = %q, want codex", got)
	}
	p.EnabledNames = []string{"claude", "opencode", "gemini", "codex"}
	if err := prefs.Save(runlog.Home(), p); err != nil {
		t.Fatal(err)
	}
	if got := planPair(p, "claude", now, nil); got != "gemini" {
		t.Errorf("partner = %q, want gemini", got)
	}
	if got := planPair(p, "claude", now, Spent{"gemini": true}); got != "codex" {
		t.Errorf("partner with gemini spent = %q, want codex", got)
	}
}

func TestMeteredAPIReadinessAndPartnerOrder(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t, true, true)
	orig, _ := agent.Get("api")
	agent.Register(stub{"api", true})
	t.Cleanup(func() { agent.Register(orig) })
	now := time.Now()
	for _, tc := range []struct {
		name, local, key string
		ceiling          float64
		spent            Spent
		want, partner    string
	}{
		{"no ceiling", "", "", 0, nil, "api would bill per token with no ceiling; set billing_max_cost_usd (hrn backends set --max-cost)", "codex"},
		{"ceiling", "", "", 2.5, nil, "", "api"},
		{"spent", "", "", 2.5, Spent{"api": true}, "api reached its usage limit earlier in this task", "codex"},
		{"local comes last", "http://localhost:8081", "", 2.5, nil, "", "codex"},
		{"local without a ceiling", "http://localhost:8081", "", 0, Spent{"codex": true}, "", "api"},
		{"key refuses local", "http://localhost:8081", "test", 2.5, nil, "local api: not used while ANTHROPIC_AUTH_TOKEN is set, since api would bill per token; unset it, or drop --local-api", "codex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ANTHROPIC_AUTH_TOKEN", tc.key)
			p := prefs.Prefs{Billing: "metered", BillingMaxCostUSD: tc.ceiling, LocalAPI: tc.local, EnabledNames: []string{"claude", "api", "codex"}}
			if err := prefs.Save(runlog.Home(), p); err != nil {
				t.Fatal(err)
			}
			if ok, why := Ready("api", now, tc.spent); ok != (tc.want == "") || why != tc.want {
				t.Errorf("Ready = %v, %q; want reason %q", ok, why, tc.want)
			}
			if got := Partner("claude", now, tc.spent); got != tc.partner {
				t.Errorf("partner = %q, want %q", got, tc.partner)
			}
		})
	}
	if err := prefs.Save(runlog.Home(), prefs.Prefs{Billing: "metered", EnabledNames: []string{"claude", "api"}}); err != nil {
		t.Fatal(err)
	}
	if got := Partner("claude", now, nil); got != "" {
		t.Errorf("partner without a ceiling = %q, want none", got)
	}
	agent.Register(stub{"api", false})
	if err := prefs.Save(runlog.Home(), prefs.Prefs{Billing: "metered", BillingMaxCostUSD: 1}); err != nil {
		t.Fatal(err)
	}
	if ok, why := Ready("api", now, nil); ok || why != "api is not installed" {
		t.Errorf("unavailable api: %v, %q", ok, why)
	}
	if got := Partner("claude", now, nil); got != "codex" {
		t.Errorf("partner without enabled list = %q, want codex", got)
	}
}

func TestBackendCopiesTheMeteredCeilingOnlyForNonlocalAPI(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	for _, name := range apiKeys {
		t.Setenv(name, "")
	}
	registered, _ := agent.Get("api")
	api := registered.(*agent.APIBackend)
	for _, tc := range []struct {
		p    prefs.Prefs
		want float64
	}{
		{prefs.Prefs{Billing: "plan"}, 0},
		{prefs.Prefs{Billing: "metered"}, 0},
		{prefs.Prefs{Billing: "metered", BillingMaxCostUSD: 2.5}, 2.5},
		{prefs.Prefs{Billing: "metered", BillingMaxCostUSD: 2.5, LocalAPI: "http://localhost:8081"}, 0},
	} {
		if err := prefs.Save(runlog.Home(), tc.p); err != nil {
			t.Fatal(err)
		}
		got, err := Backend("api")
		if err != nil {
			t.Fatal(err)
		}
		b := got.(*agent.APIBackend)
		if b.CostCeilingUSD != tc.want || api.CostCeilingUSD != 0 || (tc.want > 0 && b == api) {
			t.Errorf("prefs %+v: ceiling = %g, registered = %g, same backend = %v; want ceiling %g", tc.p, b.CostCeilingUSD, api.CostCeilingUSD, b == api, tc.want)
		}
		if tc.p.LocalAPI != "" && b.BaseURL != tc.p.LocalAPI {
			t.Errorf("local endpoint = %q, want %q", b.BaseURL, tc.p.LocalAPI)
		}
	}
}

func TestChooseAndAfterUseOnlyAnEnabledInstalledPartner(t *testing.T) {
	for _, tc := range []struct {
		name      string
		enabled   []string
		installed bool
		want      string
	}{
		{"preference order", []string{"gemini", "claude", "codex"}, true, "claude"},
		{"skip uninstalled", []string{"agy", "claude", "codex"}, false, "claude"},
		{"disabled partner", []string{"codex"}, true, ""},
		{"uninstalled partner", []string{"agy", "codex"}, false, ""},
		{"no preference", nil, true, "claude"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HRN_HOME", t.TempDir())
			standIn(t, true, true)
			orig, _ := agent.Get("agy")
			agent.Register(stub{"agy", tc.installed})
			t.Cleanup(func() { agent.Register(orig) })
			// Remember the limit before a preference can remove its partner.
			res := agent.Result{Backend: "codex", Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)}
			if err := Note("codex", res, ""); err != nil {
				t.Fatal(err)
			}
			if tc.enabled != nil {
				if err := prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: tc.enabled}); err != nil {
					t.Fatal(err)
				}
			}
			if got := Partner("codex", time.Now(), nil); got != tc.want {
				t.Errorf("partner %q, want %q", got, tc.want)
			}
			want := tc.want
			if want == "" {
				want = "codex"
			}
			if got, _ := Choose("codex", ""); got != want {
				t.Errorf("choice %q, want %q", got, want)
			}
			prev := agent.Task{Prompt: "hello", Dir: t.TempDir()}
			id := limitedRun(t, prev)
			next, why, err := After(id, "codex", prev, res, Waits{})
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if next != nil {
					t.Fatalf("unexpected carry-on: %+v", next)
				}
			} else if next == nil || next.To != tc.want {
				t.Fatalf("carry-on %+v, %s", next, why)
			}
		})
	}
}

func TestAnEnabledAPIBackendCannotBecomeABilledCarryOn(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t, true, true)
	orig, _ := agent.Get("api")
	agent.Register(stub{"api", true})
	t.Cleanup(func() { agent.Register(orig) })
	if err := prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: []string{"codex", "api"}}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := Ready("api", time.Now(), nil); ok {
		t.Fatal("api always bills per token")
	}
	if pick, _, _ := Pick("codex", "", time.Now(), Spent{"codex": true}); pick != "codex" {
		t.Fatalf("switched to %s", pick)
	}
}

func TestALimitIsRememberedWhenThePreferenceHasNoPartner(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t, true, true)
	if err := prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: []string{"codex"}}); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(time.Hour).Truncate(time.Second)
	if err := Note("codex", agent.Result{Status: agent.StatusLimited, LimitResets: until}, ""); err != nil {
		t.Fatal(err)
	}
	if got := limits.Until("codex", time.Now()); !got.Equal(until) {
		t.Fatalf("remembered %v, want %v", got, until)
	}
}

func TestAnEnabledAPIAheadOfAPlanBackendIsSkippedAsAPartner(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	standIn(t, true, true)
	orig, _ := agent.Get("api")
	agent.Register(stub{"api", true})
	t.Cleanup(func() { agent.Register(orig) })
	res := agent.Result{Backend: "codex", Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)}
	if err := Note("codex", res, ""); err != nil {
		t.Fatal(err)
	}
	if err := prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: []string{"codex", "api", "claude"}}); err != nil {
		t.Fatal(err)
	}
	if got := Partner("codex", time.Now(), nil); got != "claude" {
		t.Fatalf("partner %q, want claude: api bills per token and must be passed over", got)
	}
	if got, _ := Choose("codex", ""); got != "claude" {
		t.Fatalf("choice %q, want claude", got)
	}
	prev := agent.Task{Prompt: "hello", Dir: t.TempDir()}
	next, why, err := After(limitedRun(t, prev), "codex", prev, res, Waits{})
	if err != nil {
		t.Fatal(err)
	}
	if next == nil || next.To != "claude" {
		t.Fatalf("carry-on %+v, %s", next, why)
	}
}

func TestTheChoiceContinuesPastALimitedOrMeteredPartner(t *testing.T) {
	for _, tc := range []struct {
		name    string
		limited []string
		metered string
		want    string
	}{
		{"claude and codex limited", []string{"claude", "codex"}, "", "agy"},
		{"codex metered", []string{"claude"}, "CODEX_API_KEY", "agy"},
		{"all limited", []string{"claude", "codex", "agy"}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HRN_HOME", t.TempDir())
			standIn(t, true, true)
			if tc.metered != "" {
				t.Setenv(tc.metered, "set")
			}
			orig, _ := agent.Get("agy")
			agent.Register(stub{"agy", true})
			t.Cleanup(func() { agent.Register(orig) })
			if err := prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: []string{"claude", "codex", "agy"}}); err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			for _, name := range tc.limited {
				if err := Note(name, agent.Result{Status: agent.StatusLimited, LimitResets: now.Add(time.Hour)}, ""); err != nil {
					t.Fatal(err)
				}
			}
			pick, why, both := Pick("claude", "", now, nil)
			stay := tc.want == ""
			if stay && (pick != "claude" || !both || !strings.Contains(why, "usage limit")) {
				t.Errorf("Pick = %q, %q, both out %v; want claude kept, all out", pick, why, both)
			}
			if !stay && (pick != tc.want || both) {
				t.Errorf("Pick = %q, %q, both out %v; want %s", pick, why, both, tc.want)
			}
			if got, _ := Choose("claude", ""); got != tc.want && !(stay && got == "claude") {
				t.Errorf("Choose = %q, want %q", got, tc.want)
			}
			if got := Partner("claude", now, Spent{"agy": true}); got == "agy" {
				t.Error("a backend spent in the caller's work was chosen")
			}
			prev := agent.Task{Prompt: "hello", Dir: t.TempDir()}
			res := agent.Result{Backend: "codex", Status: agent.StatusLimited, LimitResets: now.Add(time.Hour)}
			next, why, err := After(limitedRun(t, prev), "codex", prev, res, Waits{})
			if err != nil {
				t.Fatal(err)
			}
			if stay && (next != nil || !strings.Contains(why, "stays limited")) {
				t.Errorf("carry-on %+v, %q; want none", next, why)
			}
			if !stay && (next == nil || next.To != tc.want) {
				t.Errorf("carry-on %+v, %q; want %s", next, why, tc.want)
			}
		})
	}
}

func TestAutomaticPartnersExcludeMeteredBackends(t *testing.T) {
	for _, name := range []string{"gemini", "opencode"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HRN_HOME", t.TempDir())
			standIn(t, true, true)
			orig, err := agent.Get(name)
			if err != nil {
				t.Fatal(err)
			}
			agent.Register(stub{name, true})
			t.Cleanup(func() { agent.Register(orig) })
			if err := prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: []string{"codex", name}}); err != nil {
				t.Fatal(err)
			}
			want := name + " can bill per token; automatic carry-on uses claude, codex or agy only"
			if ok, reason := Ready(name, time.Now(), nil); ok || reason != want {
				t.Errorf("Ready(%q) = %v, %q; want false, %q", name, ok, reason, want)
			}
			if got := Partner("codex", time.Now(), nil); got != "" {
				t.Errorf("Partner = %q, want no partner", got)
			}
		})
	}
}

func TestNoteReportsAMalformedPreferenceFile(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	if err := os.WriteFile(filepath.Join(runlog.Home(), "backends.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := Note("codex", agent.Result{Status: agent.StatusLimited, LimitResets: time.Now().Add(time.Hour)}, "")
	if err == nil || !strings.Contains(err.Error(), "backends.json") {
		t.Fatalf("got %v", err)
	}
}

func TestAnAgyLimitWithNoPartnerEndsLimitedAndIsRemembered(t *testing.T) {
	for _, enabled := range [][]string{nil, {"agy"}, {"agy", "claude"}} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			t.Setenv("HRN_HOME", t.TempDir())
			standIn(t, false, false)
			if enabled != nil {
				if err := prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: enabled}); err != nil {
					t.Fatal(err)
				}
			}
			until := time.Now().Add(167 * time.Hour).Truncate(time.Second)
			res := agent.Result{Backend: "agy", Status: agent.StatusLimited, LimitResets: until}
			prev := agent.Task{Prompt: "hello", Dir: t.TempDir()}
			next, why, err := After(limitedRun(t, prev), "agy", prev, res, Waits{})
			if err != nil || next != nil {
				t.Fatalf("carry-on %+v, %q, %v; want none without a partner", next, why, err)
			}
			if got := limits.Until("agy", time.Now()); !got.Equal(until) {
				t.Fatalf("remembered %v, want %v", got, until)
			}
		})
	}
}

func TestOrganisationPlanPolicyControlsLimitCarryOn(t *testing.T) {
	t.Setenv("HRN_HOME", prefstest.TempDir(t))
	path := prefstest.OrgPath(t)
	standIn(t, true, true)
	original, _ := agent.Get("gemini")
	agent.Register(stub{"gemini", true})
	t.Cleanup(func() { agent.Register(original) })
	if err := prefs.Save(runlog.Home(), prefs.Prefs{EnabledNames: []string{"claude", "gemini", "codex"}, Billing: "metered"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if got := Partner("claude", now, nil); got != "gemini" {
		t.Fatalf("metered partner = %q", got)
	}
	prefstest.Write(t, path, `{"billing":"plan","locked":["billing"]}`)
	if got := Partner("claude", now, nil); got != "codex" {
		t.Fatalf("plan partner = %q", got)
	}
}
