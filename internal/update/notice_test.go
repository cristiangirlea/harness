package update

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNoticeSaysWhenANewerReleaseExists(t *testing.T) {
	for _, tc := range []struct {
		current, latest string
		want            bool
	}{
		{"0.4.0", "v0.5.0", true},
		{"0.9.0", "v0.10.0", true},
		{"0.4.0", "v0.4.1", true},
		{"0.4.0", "v1.0.0", true},
		{"0.4.0", "v0.4.0", false},
		{"0.5.0", "v0.4.9", false},
		{"0.10.0", "v0.9.0", false},
		{"0.4.0", "v0.5.0-rc1", false},
		{"0.4.0", "0.5.0", false},
		{"0.4.0", "v0.5.0\x1b[2J", false},
		{"0.4.0", "", false},
		{"dev", "v0.5.0", false},
	} {
		n := Notice{Home: t.TempDir(), Current: tc.current, Latest: func(context.Context) (string, error) { return tc.latest, nil }}
		got := n.Line(context.Background())
		want := ""
		if tc.want {
			want = "hrn " + tc.latest + " is available (this is " + tc.current + "): run hrn update"
		}
		if got != want {
			t.Errorf("%s with %q out: %q; want %q", tc.current, tc.latest, got, want)
		}
	}
}

func TestNoticeAsksOnceADay(t *testing.T) {
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	asked, latest := 0, "v0.5.0"
	n := Notice{Home: filepath.Join(t.TempDir(), "not", "there", "yet"), Current: "0.4.0", Now: func() time.Time { return now },
		Latest: func(context.Context) (string, error) { asked++; return latest, nil }}
	step := func(d time.Duration, wantAsked int, wantTag string) {
		t.Helper()
		now = now.Add(d)
		if got := n.Line(context.Background()); asked != wantAsked || !strings.Contains(got, wantTag+" is available") {
			t.Errorf("asked %d times, said %q; want %d and %s", asked, got, wantAsked, wantTag)
		}
	}
	step(0, 1, "v0.5.0")
	latest = "v0.6.0"
	step(23*time.Hour, 1, "v0.5.0")
	step(2*time.Hour, 2, "v0.6.0")
	// A clock that was ahead must not silence the check until it catches up.
	latest = "v0.7.0"
	step(-48*time.Hour, 3, "v0.7.0")
}

func TestNoticeKeepsQuietWhenTheCheckFailsAndWaitsADay(t *testing.T) {
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	asked := 0
	home := t.TempDir()
	n := Notice{Home: home, Current: "0.4.0", Now: func() time.Time { return now },
		Latest: func(context.Context) (string, error) { asked++; return "", errors.New("offline") }}
	for range 2 {
		if got := n.Line(context.Background()); got != "" {
			t.Errorf("a failed check said %q", got)
		}
	}
	if asked != 1 {
		t.Errorf("asked %d times in one day; want 1", asked)
	}

	n.Latest = func(context.Context) (string, error) { return "v0.5.0", nil }
	now = now.Add(25 * time.Hour)
	if n.Line(context.Background()) == "" {
		t.Fatal("no notice once the check works")
	}
	n.Latest = func(context.Context) (string, error) { return "", errors.New("offline") }
	now = now.Add(25 * time.Hour)
	if got := n.Line(context.Background()); !strings.Contains(got, "v0.5.0") {
		t.Errorf("a failed check forgot the known release: %q", got)
	}
}

func TestNoticeSurvivesABrokenCache(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "update-check.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	n := Notice{Home: home, Current: "0.4.0", Latest: func(context.Context) (string, error) { return "v0.5.0", nil }}
	if got := n.Line(context.Background()); !strings.Contains(got, "v0.5.0") {
		t.Errorf("%q", got)
	}
}

func TestNoticeGivesUpOnASlowServer(t *testing.T) {
	n := Notice{Home: t.TempDir(), Current: "0.4.0", Latest: func(ctx context.Context) (string, error) {
		if end, ok := ctx.Deadline(); !ok || time.Until(end) > 2*time.Second {
			t.Errorf("the check may take until %v; want at most 2 seconds", end)
		}
		return "", context.DeadlineExceeded
	}}
	if got := n.Line(context.Background()); got != "" {
		t.Errorf("%q", got)
	}
}

func TestLatestTagSendsNoTokenItWasNotGivenAndRefusesForeignRedirects(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("followed a redirect to another host")
	}))
	defer elsewhere.Close()
	redirect := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a := r.Header.Get("Authorization"); a != "" {
			t.Errorf("sent %q", a)
		}
		if redirect {
			http.Redirect(w, r, elsewhere.URL, http.StatusFound)
			return
		}
		w.Write([]byte(`{"tag_name":"v0.5.0"}`))
	}))
	defer srv.Close()
	src := ReleaseSource{API: srv.URL + "/latest"}
	if tag, err := src.LatestTag(context.Background()); err != nil || tag != "v0.5.0" {
		t.Errorf("tag %q, %v", tag, err)
	}
	redirect = true
	if tag, err := src.LatestTag(context.Background()); err == nil {
		t.Errorf("a foreign redirect answered %q", tag)
	}
}

func TestNoticeAsksNothingWhenItCannotRememberTheAnswer(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	n := Notice{Home: filepath.Join(file, "below"), Current: "0.4.0", Latest: func(context.Context) (string, error) {
		t.Error("asked, and would ask again every time")
		return "v0.5.0", nil
	}}
	if got := n.Line(context.Background()); got != "" {
		t.Errorf("%q", got)
	}
}

func TestNoticeRemembersAnInterruptedCheck(t *testing.T) {
	home := t.TempDir()
	n := Notice{Home: home, Current: "0.4.0", Latest: func(context.Context) (string, error) {
		if _, err := os.Stat(filepath.Join(home, "update-check.json")); err != nil {
			t.Errorf("nothing written before asking: %v", err)
		}
		return "", errors.New("interrupted")
	}}
	n.Line(context.Background())
}
