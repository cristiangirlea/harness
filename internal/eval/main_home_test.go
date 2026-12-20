package eval

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A temporary HRN_HOME, so no test reads the user's records or backends.json
// (#379); a test may still set its own with t.Setenv. A helper process, the
// test binary standing in for a CLI, keeps what it was started with.
func TestMain(m *testing.M) {
	helper := slices.ContainsFunc(os.Args, func(a string) bool { return strings.HasPrefix(a, "-test.run=^TestHelper") })
	if helper {
		os.Exit(m.Run())
	}
	home, err := os.MkdirTemp("", "hrn-test-home-")
	if err != nil {
		panic(err)
	}
	os.Setenv("HRN_HOME", home)
	// A pinned run checks codex's quota in its sessions; the user's must not fail a test's run.
	os.Setenv("CODEX_HOME", filepath.Join(home, "codex"))
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

// The tests never read or write the real ~/.hrn: backends.json there could
// disable the backend a test names (#379).
func TestTheTestsRunAgainstATemporaryHRNHome(t *testing.T) {
	home := os.Getenv("HRN_HOME")
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	got, err := filepath.EvalSymlinks(home)
	if home == "" || err != nil || !strings.HasPrefix(got, tmp) {
		t.Fatalf("HRN_HOME = %q, want a directory under %s", home, tmp)
	}
}

// The user's own codex quota could fail a pinned run before its backend starts.
func TestTheTestsReadCodexSessionsFromTheTemporaryHome(t *testing.T) {
	if got, want := os.Getenv("CODEX_HOME"), filepath.Join(os.Getenv("HRN_HOME"), "codex"); got != want {
		t.Fatalf("CODEX_HOME = %q, want %q", got, want)
	}
}
