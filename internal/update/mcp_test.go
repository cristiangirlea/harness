package update

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const sharedAddr = "127.0.0.1:8745"

// sharedSite is a site whose second hrn also runs one MCP server for every session.
// The fake server leaves the process list once it agrees to stop.
type sharedSite struct {
	*site
	args     []string
	stopErr  error
	asked    [][2]string
	replaced bool // a supervisor starts the server again
	up       bool
}

func newSharedSite(t *testing.T) *sharedSite {
	s := &sharedSite{site: newSite(t), up: true}
	s.args = []string{"mcp", "--http", sharedAddr, "--token-file", filepath.Join(s.home, "token"), "--dir", s.home}
	return s
}

func (s *sharedSite) Processes() ([]Process, error) {
	procs := append([]Process{}, s.procs...)
	if s.up {
		procs = append(procs, Process{PID: 21, Exe: s.b, Args: s.args, PPID: 6, ParentName: "supervisor"})
	} else if s.replaced {
		procs = append(procs, Process{PID: 22, Exe: s.b, Args: s.args, PPID: 6, ParentName: "supervisor"})
	}
	return procs, nil
}

func (s *sharedSite) options() Options {
	o := s.site.options()
	o.RestartMCP = true
	o.Lister = s
	o.MCP = MCPRestarter{
		Stop: func(_ context.Context, addr, tokenFile string) error {
			s.asked = append(s.asked, [2]string{addr, tokenFile})
			if s.stopErr == nil {
				s.up = false
			}
			return s.stopErr
		},
		Answers: func(context.Context, string) bool { return s.up || s.replaced || s.starter.exe == s.b },
		Wait:    10 * time.Millisecond,
	}
	return o
}

func (s *sharedSite) mustRun(o Options, wantCode int) string {
	s.t.Helper()
	code, err := s.run(o)
	if err != nil || code != wantCode {
		s.t.Fatalf("code %d, err %v; want code %d\n%s", code, err, wantCode, s.out.String())
	}
	return s.out.String()
}

func TestRestartMCPLeavesTheStartToTheSupervisor(t *testing.T) {
	s := newSharedSite(t)
	s.replaced = true
	out := s.mustRun(s.options(), 0)
	if want := [][2]string{{sharedAddr, filepath.Join(s.home, "token")}}; !reflect.DeepEqual(s.asked, want) {
		t.Errorf("asked %v; want %v", s.asked, want)
	}
	wantLines(t, out, "mcp server restarted on "+sharedAddr+" (pid 22, by its supervisor)",
		"still on the old build until their host restarts them:", "pid 12 hrn mcp --dir /w")
	if s.starter.exe != s.a {
		t.Errorf("started %q %v; want the watch only", s.starter.exe, s.starter.args)
	}
	if strings.Contains(out, "  pid 21 ") {
		t.Errorf("the restarted server is still listed as old:\n%s", out)
	}
}

func TestRestartMCPStartsTheServerWhenNothingElseDoes(t *testing.T) {
	s := newSharedSite(t)
	out := s.mustRun(s.options(), 0)
	log := filepath.Join(s.home, "mcp-8745.log")
	wantLines(t, out, "mcp server restarted on "+sharedAddr+" (pid 4242, log "+log+")")
	if s.starter.exe != s.b || !reflect.DeepEqual(s.starter.args, s.args) || s.starter.stdout != log {
		t.Errorf("started %s %v, log %s", s.starter.exe, s.starter.args, s.starter.stdout)
	}
}

func TestRestartMCPReportsAServerThatDoesNotComeBack(t *testing.T) {
	s := newSharedSite(t)
	o := s.options()
	o.MCP.Answers = func(context.Context, string) bool { return false }
	wantLines(t, s.mustRun(o, 1), "failed to restart mcp server", "nothing answers on "+sharedAddr)

	s = newSharedSite(t)
	s.procs = nil
	s.starter.startErr = errors.New("no such file")
	wantLines(t, s.mustRun(s.options(), 1), "failed to restart mcp server", "no such file", "start it by hand: hrn mcp --http "+sharedAddr)
}

func TestRestartMCPLeavesABusyServerRunning(t *testing.T) {
	s := newSharedSite(t)
	s.stopErr = errors.New("2 calls are running")
	out := s.mustRun(s.options(), 1)
	wantLines(t, out, "mcp server (pid 21) left running on the old build: 2 calls are running")
	if s.starter.exe == s.b {
		t.Error("started a second server beside the busy one")
	}
}

func TestRestartMCPNeedsPathsThatMeanTheSameHere(t *testing.T) {
	for _, args := range [][]string{
		{"mcp", "--http", sharedAddr, "--token-file", "token", "--dir", t.TempDir()},
		{"mcp", "--http", sharedAddr, "--token-file", filepath.Join(t.TempDir(), "token")},
		{"mcp", "--http", sharedAddr, "--token-file", filepath.Join(t.TempDir(), "token"), "--dir", t.TempDir(), "--retrieval-profile", "p.json"},
		{"mcp", "--http", sharedAddr, "--unknown"},
	} {
		s := newSharedSite(t)
		s.args = args
		wantLines(t, s.mustRun(s.options(), 1), "mcp server (pid 21) left running on the old build")
		if len(s.asked) != 0 {
			t.Errorf("%v: stopped a server it could not start again", args)
		}
	}
}

func TestMCPServersAreOnlyListedWithoutTheFlag(t *testing.T) {
	s := newSharedSite(t)
	o := s.options()
	o.RestartMCP = false
	out := s.mustRun(o, 0)
	wantLines(t, out, "still on the old build until their host restarts them:", "pid 12 hrn mcp", "pid 21 hrn mcp --http "+sharedAddr,
		"add --restart-mcp to restart the shared ones (--http) when no call is running")
	if len(s.asked) != 0 {
		t.Errorf("asked %v without the flag", s.asked)
	}

	s = newSharedSite(t)
	s.up = false
	o = s.options()
	o.RestartMCP = false
	if out := s.mustRun(o, 0); strings.Contains(out, "--restart-mcp") {
		t.Errorf("offers a restart with no shared server running:\n%s", out)
	}
}

func TestRestartMCPDryRunAsksNothing(t *testing.T) {
	s := newSharedSite(t)
	o := s.options()
	o.DryRun = true
	wantLines(t, s.mustRun(o, 0), "would restart mcp server (pid 21) on "+sharedAddr+" if no call is running", "dry run: nothing changed")
	if len(s.asked) != 0 {
		t.Errorf("a dry run asked %v", s.asked)
	}
}

func TestRestartMCPLeavesAServerWhoseBinaryWasNotReplaced(t *testing.T) {
	s := newSharedSite(t)
	o := s.options()
	real := o.Version
	calls := 0
	o.Version = func(ctx context.Context, path string) (Version, error) {
		if path == s.b {
			if calls++; calls > 1 {
				return Version{}, errors.New("does not start")
			}
		}
		return real(ctx, path)
	}
	wantLines(t, s.mustRun(o, 1), "failed "+s.b, "mcp server (pid 21) left running on the old build: "+s.b+" was not replaced")
	if len(s.asked) != 0 {
		t.Errorf("asked %v", s.asked)
	}
}

func TestRestartMCPWhenHrnIsAlreadyCurrentTouchesOnlyOlderServers(t *testing.T) {
	info := func(s *sharedSite) time.Time {
		i, err := os.Stat(s.b)
		if err != nil {
			t.Fatal(err)
		}
		return i.ModTime()
	}
	for _, tc := range []struct {
		name  string
		start func(installed time.Time) time.Time
		want  bool
	}{
		{"started before the install", func(i time.Time) time.Time { return i.Add(-time.Hour) }, true},
		{"started after it", func(i time.Time) time.Time { return i.Add(time.Hour) }, false},
	} {
		s := newSharedSite(t)
		s.replaced = true
		s.versionMap[s.candidate] = oldLine
		s.version = fakeVersion(t, s.versionMap)
		o := s.options()
		started := tc.start(info(s))
		o.Lister = listerFunc(func() ([]Process, error) {
			procs, err := s.Processes()
			for i := range procs {
				procs[i].Start = started
			}
			return procs, err
		})
		out := s.mustRun(o, 0)
		wantLines(t, out, "already current")
		if got := len(s.asked) == 1; got != tc.want {
			t.Errorf("%s: asked %v\n%s", tc.name, s.asked, out)
		}
		if !tc.want && strings.Contains(out, "still on the old build") {
			t.Errorf("%s: lists a server of this build as old:\n%s", tc.name, out)
		}
		if len(s.starter.stopped) != 0 {
			t.Errorf("%s: restarted a current watch", tc.name)
		}
	}
}

type listerFunc func() ([]Process, error)

func (f listerFunc) Processes() ([]Process, error) { return f() }

func TestStopMCPSendsTheTokenAndReadsTheAnswer(t *testing.T) {
	status, body := http.StatusAccepted, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/stop" || r.Header.Get("Authorization") != "Bearer sekrit-token" {
			t.Errorf("%s %s %v", r.Method, r.URL.Path, r.Header)
		}
		if status == http.StatusFound {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("sekrit-token\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		status     int
		body, want string
	}{
		{http.StatusAccepted, "", ""},
		{http.StatusConflict, `{"running":1}`, "1 call is running"},
		{http.StatusConflict, `{"running":3}`, "3 calls are running"},
		{http.StatusConflict, `?`, "a call is running"},
		{http.StatusNotFound, "", "too old to say whether it is idle"},
		{http.StatusUnauthorized, "", "401"},
		{http.StatusFound, "", "302"},
	} {
		status, body = tc.status, tc.body
		err := StopMCP(context.Background(), addr, file)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%d %s: %v; want %q", tc.status, tc.body, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), "sekrit") {
			t.Errorf("the error holds the token: %v", err)
		}
	}
	if err := StopMCP(context.Background(), addr, file+"-missing"); err == nil {
		t.Error("no token file, no error")
	}
	if err := StopMCP(context.Background(), "198.51.100.7:8745", file); err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Errorf("another machine's address: %v; want a refusal before the token is sent", err)
	}
}

func TestAnswersTellsAnOpenPortFromAClosedOne(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if !answers(context.Background(), addr) {
		t.Error("an open port does not answer")
	}
	ln.Close()
	if answers(context.Background(), addr) {
		t.Error("a closed port answers")
	}
}
