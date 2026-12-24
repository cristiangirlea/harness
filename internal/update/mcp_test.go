package update

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	parent   bool // the process that started the server still runs
	dies     bool // it ends together with the server
	busyFor  int  // refusals before the server is idle
	up       bool
	exe      string
	owner    string
}

func newSharedSite(t *testing.T) *sharedSite {
	s := &sharedSite{site: newSite(t), up: true, owner: currentOwner()}
	s.exe = s.b
	s.args = []string{"mcp", "--http", sharedAddr, "--token-file", filepath.Join(s.home, "token"), "--dir", s.home}
	return s
}

func (s *sharedSite) Processes() ([]Process, error) {
	procs := append([]Process{}, s.procs...)
	if (s.parent || s.replaced) && (s.up || !s.dies) {
		procs = append(procs, Process{PID: 6, Exe: "/bin/supervisor"})
	}
	if s.up {
		procs = append(procs, Process{PID: 21, Exe: s.exe, Args: s.args, PPID: 6, ParentName: "supervisor", Owner: s.owner})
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
			if s.busyFor > 0 {
				s.busyFor--
				return &BusyError{Running: s.busyFor + 1}
			}
			if s.stopErr == nil {
				s.up = false
			}
			return s.stopErr
		},
		Answers: func(context.Context, string) bool { return s.up || s.replaced || s.starter.exe == s.b },
		Wait:    10 * time.Millisecond,
		Up:      10 * time.Millisecond,
		Every:   time.Millisecond,
		Lost:    time.Millisecond,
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
	s.stopErr = &BusyError{Running: 2}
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
		{"mcp", "--http", sharedAddr, "--token-file", filepath.Join(t.TempDir(), "token"), "--dir", filepath.Join(t.TempDir(), "My"), "Project"},
		{"mcp", "--dir", filepath.Join(t.TempDir(), "My"), "Project", "--http", sharedAddr, "--token-file", filepath.Join(t.TempDir(), "token")},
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
	token := "sekrit-" + strings.Repeat("x", 32)
	status, body := http.StatusAccepted, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/stop" || r.Header.Get("Authorization") != "Bearer "+token {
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
	if err := os.WriteFile(file, []byte(token+"\r\n"), 0o600); err != nil {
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
	status, body = http.StatusAccepted, ""
	_, port, _ := net.SplitHostPort(addr)
	if err := StopMCP(context.Background(), "LocalHost:"+port, file); err != nil {
		t.Errorf("localhost: %v", err)
	}
	if err := StopMCP(context.Background(), addr, file+"-missing"); err == nil {
		t.Error("no token file, no error")
	}
	for _, other := range []string{"198.51.100.7:8745", "localhost:x@example.invalid", "127.0.0.1:1@example.invalid", "127.0.0.1:80/x", "127.0.0.1:", "127.0.0.1", ":8745"} {
		if err := StopMCP(context.Background(), other, file); err == nil || !strings.Contains(err.Error(), "loopback") {
			t.Errorf("%s: %v; want a refusal before the token is sent", other, err)
		}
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

func TestDialAddrNeverLooksUpLocalhost(t *testing.T) {
	for addr, want := range map[string]string{"localhost:1": "127.0.0.1:1", "LOCALHOST:1": "127.0.0.1:1", "[::1]:1": "[::1]:1", "127.0.0.1:1": "127.0.0.1:1"} {
		if got := dialAddr(addr); got != want {
			t.Errorf("%s: %s, want %s", addr, got, want)
		}
	}
}

func TestStopMCPSendsNothingButAValidToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("sent %q", r.Header.Get("Authorization"))
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "secret")
	for _, content := range []string{"hunter2\n", "", "machine example.invalid login me password hunter2hunter2hunter2\n"} {
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := StopMCP(context.Background(), strings.TrimPrefix(srv.URL, "http://"), file); err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%q: %v; want a refusal that does not quote it", content, err)
		}
	}
}

func TestStopMCPPrintsNoTextOfTheServersOwn(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		c.Read(make([]byte, 4096))
		c.Write([]byte("HTTP/1.1 418 \x1b[2Jowned\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"))
	}()
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte(strings.Repeat("a", 32)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := StopMCP(context.Background(), ln.Addr().String(), file); err == nil || err.Error() != "it answered 418 I'm a teapot" {
		t.Errorf("%q", err)
	}
}

func TestRestartMCPFindsAServerWhoseBinaryAnEarlierUpdateReplaced(t *testing.T) {
	s := newSharedSite(t)
	s.replaced = true
	s.versionMap[s.candidate] = oldLine
	s.version = fakeVersion(t, s.versionMap)
	s.exe = filepath.Join(filepath.Dir(s.b), exe("hrn-b1f6e3a23456-20261015-0900.prev"))
	fakeHrn(t, s.exe, "older")
	o := s.options()
	o.Lister = listerFunc(func() ([]Process, error) {
		procs, err := s.Processes()
		for i := range procs {
			procs[i].Start = time.Now().Add(time.Hour) // the file name alone says it is old
		}
		return procs, err
	})
	out := s.mustRun(o, 0)
	wantLines(t, out, "already current", "mcp server restarted on "+sharedAddr+" (pid 22, by its supervisor)")
	if len(s.asked) != 1 {
		t.Errorf("asked %v\n%s", s.asked, out)
	}
}

func TestRestartMCPLeavesAnotherUsersServerAlone(t *testing.T) {
	for _, owner := range []string{"someone else", ""} {
		s := newSharedSite(t)
		s.owner = owner
		wantLines(t, s.mustRun(s.options(), 1), "mcp server (pid 21) left running on the old build: it does not belong to the user running the update")
		if len(s.asked) != 0 || s.starter.exe == s.b {
			t.Errorf("owner %q: asked %v, started %s", owner, s.asked, s.starter.exe)
		}
	}
}

func TestRestartMCPDoesNotTakeAnotherProgramForTheServer(t *testing.T) {
	s := newSharedSite(t)
	o := s.options()
	o.MCP.Answers = func(context.Context, string) bool { return true }
	wantLines(t, s.mustRun(o, 1), "failed to restart mcp server: another program answers on "+sharedAddr)
	if s.starter.exe == s.b {
		t.Error("started a server on a port that is taken")
	}
}

func TestRestartMCPSaysWhenProcessesCannotBeListed(t *testing.T) {
	s := newSharedSite(t)
	o := s.options()
	o.Lister = listerFunc(func() ([]Process, error) { return nil, errors.New("no access") })
	wantLines(t, s.mustRun(o, 1), "could not list processes: no access", "no mcp server was restarted")
	s = newSharedSite(t)
	o = s.options()
	o.RestartMCP = false
	o.Lister = listerFunc(func() ([]Process, error) { return nil, errors.New("no access") })
	s.mustRun(o, 0)
}

func TestRollbackRestartsTheMCPServerToo(t *testing.T) {
	s := newSharedSite(t)
	s.replaced = true
	s.mustRun(s.site.options(), 0)
	o := s.options()
	o.Source, o.Rollback = Source{}, true
	wantLines(t, s.mustRun(o, 0), "rolled back "+s.b, "mcp server restarted on "+sharedAddr)
}

func TestRestartMCPOnANewerBuildKeepsItAndRestartsTheServer(t *testing.T) {
	s := newSharedSite(t)
	s.replaced = true
	s.fromMain(s.a, s.b)
	before := s.contents(s.b)
	out := s.mustRun(s.releaseOptions(s.options()), 0)
	wantLines(t, out, s.b+" is newer than the release, left alone", "mcp server restarted on "+sharedAddr)
	if s.contents(s.b) != before || len(s.asked) != 1 {
		t.Errorf("asked %v\n%s", s.asked, out)
	}
}

func TestRestartMCPWaitsForRunningCalls(t *testing.T) {
	s := newSharedSite(t)
	s.replaced, s.busyFor = true, 3
	o := s.options()
	o.MCP.Idle = time.Minute
	out := s.mustRun(o, 0)
	wantLines(t, out, "mcp server (pid 21) is busy: 3 calls are running; waiting up to 1m0s, Ctrl+C leaves it on the old build",
		"mcp server restarted on "+sharedAddr+" (pid 22, by its supervisor)")
	if len(s.asked) != 4 || strings.Count(out, "is busy") != 1 {
		t.Errorf("asked %d times; want 4, and one line about it\n%s", len(s.asked), out)
	}
}

func TestRestartMCPGivesUpOnAServerThatStaysBusy(t *testing.T) {
	s := newSharedSite(t)
	s.stopErr = &BusyError{Running: 1}
	o := s.options()
	o.MCP.Idle = 20 * time.Millisecond
	wantLines(t, s.mustRun(o, 1), "mcp server (pid 21) left running on the old build: still busy after 20ms: 1 call is running")
	if s.starter.exe == s.b {
		t.Error("started a second server beside the busy one")
	}
}

func TestRestartMCPStopsWaitingWhenInterrupted(t *testing.T) {
	s := newSharedSite(t)
	s.stopErr = &BusyError{Running: 1}
	ctx, cancel := context.WithCancel(context.Background())
	o := s.options()
	o.MCP.Idle = time.Hour
	stop := o.MCP.Stop
	o.MCP.Stop = func(c context.Context, addr, file string) error {
		if len(s.asked) == 2 {
			cancel()
		}
		return stop(c, addr, file)
	}
	s.out.Reset()
	code, err := Run(ctx, &s.out, o)
	if err != nil || code != 1 {
		t.Fatalf("code %d, err %v", code, err)
	}
	wantLines(t, s.out.String(), "left running on the old build: no longer waiting for running calls")
	if s.starter.exe == s.b {
		t.Error("started a server after the interruption")
	}
}

func TestRestartMCPCarriesOnWhenTheBusyServerGoesAwayByItself(t *testing.T) {
	s := newSharedSite(t)
	s.replaced = true
	o := s.options()
	o.MCP.Idle = time.Minute
	o.MCP.Stop = func(context.Context, string, string) error {
		if !s.up {
			t.Error("asked the server that replaced the busy one to stop")
		}
		s.up = false
		return &BusyError{Running: 1}
	}
	wantLines(t, s.mustRun(o, 0), "mcp server restarted on "+sharedAddr+" (pid 22, by its supervisor)")
}

func TestRestartMCPDoesNotStartASecondServerBesideASlowSupervisor(t *testing.T) {
	s := newSharedSite(t)
	s.parent = true
	o := s.options()
	o.MCP.Wait = time.Minute
	asked := 0
	o.MCP.Answers = func(context.Context, string) bool {
		if s.up {
			return true
		}
		if asked++; asked == 3 {
			s.replaced = true
		}
		return s.replaced
	}
	out := s.mustRun(o, 0)
	wantLines(t, out, "mcp server (pid 21) stopped; waiting up to 1m0s for its supervisor to start it again", "(pid 22, by its supervisor)")
	if s.starter.exe == s.b {
		t.Error("started a server while its supervisor was about to")
	}
}

func TestRestartMCPStartsAtOnceWhenNothingIsLeftToDoIt(t *testing.T) {
	s := newSharedSite(t)
	o := s.options()
	o.MCP.Wait = time.Hour
	out := s.mustRun(o, 0)
	wantLines(t, out, "mcp server (pid 21) stopped; what started it is gone, so it is started here", "(pid 4242, log ")
	if strings.Contains(out, "supervisor") {
		t.Errorf("speaks of a supervisor:\n%s", out)
	}
}

func TestAProcessThatTookTheParentsIDIsNoSupervisor(t *testing.T) {
	server := Process{PID: 21, PPID: 6, Start: stamp}
	for _, tc := range []struct {
		procs []Process
		want  bool
	}{
		{[]Process{{PID: 6, Start: stamp.Add(-time.Hour)}}, true},
		{[]Process{{PID: 6}}, true},
		{[]Process{{PID: 6, Start: stamp.Add(time.Hour)}}, false},
		{[]Process{{PID: 7, Start: stamp.Add(-time.Hour)}}, false},
		{nil, false},
	} {
		if got := parentRuns(server, tc.procs); got != tc.want {
			t.Errorf("%+v: %v, want %v", tc.procs, got, tc.want)
		}
	}
}

func TestStopMCPSaysHowBusyTheServerIs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		w.Write([]byte(`{"running":2}`))
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte(strings.Repeat("a", 32)), 0o600); err != nil {
		t.Fatal(err)
	}
	var busy *BusyError
	if err := StopMCP(context.Background(), strings.TrimPrefix(srv.URL, "http://"), file); !errors.As(err, &busy) || busy.Running != 2 {
		t.Errorf("%v; want a busy server with 2 calls", err)
	}
}

func TestRestartMCPDryRunSaysThatItWouldWait(t *testing.T) {
	s := newSharedSite(t)
	o := s.options()
	o.DryRun, o.MCP.Idle = true, time.Minute
	wantLines(t, s.mustRun(o, 0), "would restart mcp server (pid 21) on "+sharedAddr+" once no call is running, waiting up to 1m0s")
}

func TestRestartMCPLeavesTheStartToASupervisorThatGoesWithTheServer(t *testing.T) {
	for name, byItself := range map[string]bool{"after the stop": false, "while it was busy": true} {
		s := newSharedSite(t)
		s.parent, s.dies = true, true
		o := s.options()
		o.MCP.Idle, o.MCP.Wait = time.Minute, time.Minute
		asked := 0
		if byItself {
			o.MCP.Stop = func(context.Context, string, string) error { s.up = false; return &BusyError{Running: 1} }
		}
		o.MCP.Answers = func(context.Context, string) bool {
			if asked++; asked == 3 {
				s.replaced = true
			}
			return s.replaced
		}
		wantLines(t, s.mustRun(o, 0), "waiting up to 1m0s for its supervisor", "(pid 22, by its supervisor)")
		if s.starter.exe == s.b {
			t.Errorf("%s: started a server beside the supervisor's", name)
		}
	}
}

func TestRestartMCPAsksAgainAfterALostAnswer(t *testing.T) {
	s := newSharedSite(t)
	s.replaced = true
	o := s.options()
	o.MCP.Idle = time.Minute
	answers := []error{&BusyError{Running: 1}, &url.Error{Op: "Post", Err: context.DeadlineExceeded}, &BusyError{Running: 1}, nil}
	o.MCP.Stop = func(context.Context, string, string) error {
		err := answers[0]
		answers = answers[1:]
		s.up = err != nil
		return err
	}
	wantLines(t, s.mustRun(o, 0), "mcp server restarted on "+sharedAddr)
	if len(answers) != 0 {
		t.Errorf("%d answers not asked for", len(answers))
	}
}

func TestRestartMCPDoesNotWaitOnAnswersThatAreNotBusy(t *testing.T) {
	for _, err := range []error{&url.Error{Op: "Post", Err: errors.New("connection refused")}, errors.New("it answered 401 Unauthorized")} {
		s := newSharedSite(t)
		s.stopErr = err
		o := s.options()
		o.MCP.Idle = time.Hour
		wantLines(t, s.mustRun(o, 1), "left running on the old build: "+err.Error())
		if len(s.asked) != 1 {
			t.Errorf("%v: asked %d times", err, len(s.asked))
		}
	}
}

func TestRestartMCPGivesEveryServerItsOwnTimeToFinish(t *testing.T) {
	s := newSharedSite(t)
	s.replaced = true
	second := Process{PID: 31, Exe: s.b, Args: []string{"mcp", "--http", "127.0.0.1:8746", "--token-file", s.args[4], "--dir", s.home}, PPID: 6, Owner: currentOwner()}
	secondUp, busy := true, 1
	o := s.options()
	o.Lister = listerFunc(func() ([]Process, error) {
		procs, err := s.Processes()
		q := second
		if !secondUp {
			q.PID = 32
		}
		return append(procs, q), err
	})
	o.MCP.Idle = time.Second
	stop := o.MCP.Stop
	o.MCP.Stop = func(ctx context.Context, addr, file string) error {
		if addr == sharedAddr {
			time.Sleep(1100 * time.Millisecond) // longer than the time for calls
			return stop(ctx, addr, file)
		}
		if busy--; busy >= 0 {
			return &BusyError{Running: 1}
		}
		secondUp = false
		return nil
	}
	wantLines(t, s.mustRun(o, 0), "mcp server restarted on "+sharedAddr, "mcp server restarted on 127.0.0.1:8746 (pid 32, by its supervisor)")
}

func TestRestartMCPSeesThatAnotherProgramTookTheServersID(t *testing.T) {
	s := newSharedSite(t)
	o := s.options()
	o.MCP.Idle = time.Minute
	o.Lister = listerFunc(func() ([]Process, error) {
		procs, err := s.Processes()
		if !s.up {
			procs = append(procs, Process{PID: 21, Exe: "/bin/other", Args: []string{"--serve"}})
		}
		return procs, err
	})
	o.MCP.Stop = func(context.Context, string, string) error { s.up = false; return &BusyError{Running: 1} }
	wantLines(t, s.mustRun(o, 0), "mcp server restarted on "+sharedAddr+" (pid 4242")
}

func TestRestartMCPWaitsForASupervisorItCannotSee(t *testing.T) {
	s := newSharedSite(t)
	s.procs = nil // no watch, so the second listing is the one before the stop
	o := s.options()
	lists := 0
	o.Lister = listerFunc(func() ([]Process, error) {
		if lists++; lists == 2 {
			return nil, errors.New("no access")
		}
		return s.Processes()
	})
	wantLines(t, s.mustRun(o, 0), "for its supervisor to start it again")
}

func TestRestartMCPRefusesToWaitForItsOwnCall(t *testing.T) {
	s := newSharedSite(t)
	o := s.options()
	o.MCP.Idle = time.Hour
	o.Lister = listerFunc(func() ([]Process, error) {
		procs, err := s.Processes()
		return append(procs, Process{PID: 50, PPID: 21}, Process{PID: 51, PPID: 50}, Process{PID: os.Getpid(), PPID: 51}), err
	})
	wantLines(t, s.mustRun(o, 1), "left running on the old build: this update runs inside one of its calls; run it from a terminal")
	if len(s.asked) != 0 {
		t.Errorf("asked %v", s.asked)
	}
}

func TestRunsInsideFollowsOnlyRealParents(t *testing.T) {
	at := func(m int) time.Time { return stamp.Add(time.Duration(m) * time.Minute) }
	procs := []Process{{PID: 1, PPID: 1}, {PID: 21, PPID: 1, Start: at(0)}, {PID: 50, PPID: 21, Start: at(1)}, {PID: 51, PPID: 50, Start: at(2)},
		{PID: 60, PPID: 61, Start: at(1)}, {PID: 61, PPID: 21, Start: at(5)}}
	for pid, want := range map[int]bool{51: true, 50: true, 60: false, 1: false, 99: false} {
		if got := runsInside(pid, 21, procs); got != want {
			t.Errorf("pid %d inside 21: %v, want %v", pid, got, want)
		}
	}
}

// lostAnswer is what a stop that timed out returns; the server may still have taken it.
var lostAnswer = &url.Error{Op: "Post", Err: context.DeadlineExceeded}

func TestRestartMCPNoticesAStopWhoseAnswerWasLost(t *testing.T) {
	for name, set := range map[string]func(*Options, *[]error){
		"first question":  func(o *Options, a *[]error) { o.MCP.Idle, *a = time.Minute, []error{lostAnswer} },
		"without waiting": func(o *Options, a *[]error) { o.MCP.Idle, *a = 0, []error{lostAnswer} },
		"when time ran out": func(o *Options, a *[]error) {
			o.MCP.Idle, *a = time.Second, []error{&BusyError{Running: 1}, lostAnswer}
			o.MCP.Every = 1100 * time.Millisecond
		},
	} {
		s := newSharedSite(t)
		s.replaced = true
		o := s.options()
		o.MCP.Lost = time.Minute
		var answers []error
		set(&o, &answers)
		listsLeft := -1
		o.Lister = listerFunc(func() ([]Process, error) {
			if listsLeft > 0 {
				if listsLeft--; listsLeft == 0 {
					s.up = false
				}
			}
			return s.Processes()
		})
		o.MCP.Stop = func(context.Context, string, string) error {
			err := answers[0]
			if answers = answers[1:]; len(answers) == 0 {
				listsLeft = 2 // it stops a moment later
			}
			return err
		}
		if out := s.mustRun(o, 0); !strings.Contains(out, "mcp server restarted on "+sharedAddr) {
			t.Errorf("%s:\n%s", name, out)
		}
	}
}

func TestRestartMCPTellsTheTruthWhenInterruptedDuringAQuestion(t *testing.T) {
	for name, tc := range map[string]struct {
		answer     error
		want, wont string
	}{
		"it agreed":  {nil, "failed to restart mcp server: ", "left running"},
		"it is busy": {&BusyError{Running: 1}, "left running on the old build: no longer waiting for running calls", "is busy"},
	} {
		s := newSharedSite(t)
		ctx, cancel := context.WithCancel(context.Background())
		o := s.options()
		o.MCP.Idle = time.Hour
		o.MCP.Stop = func(c context.Context, _, _ string) error {
			cancel()
			if c.Err() != nil {
				return &url.Error{Op: "Post", Err: c.Err()}
			}
			s.up = tc.answer != nil
			return tc.answer
		}
		s.out.Reset()
		if code, err := Run(ctx, &s.out, o); err != nil || code != 1 {
			t.Fatalf("%s: code %d, err %v", name, code, err)
		}
		wantLines(t, s.out.String(), tc.want)
		if strings.Contains(s.out.String(), tc.wont) {
			t.Errorf("%s: says %q:\n%s", name, tc.wont, s.out.String())
		}
	}
}

func TestRestartMCPKeepsWaitingWhenOneListingLacksTheArguments(t *testing.T) {
	s := newSharedSite(t)
	s.replaced, s.busyFor = true, 4
	o := s.options()
	o.MCP.Idle = time.Minute
	o.Lister = listerFunc(func() ([]Process, error) {
		procs, err := s.Processes()
		for i := range procs {
			if procs[i].PID == 21 && len(s.asked) == 2 {
				procs[i].Args = nil
			}
		}
		return procs, err
	})
	wantLines(t, s.mustRun(o, 0), "mcp server restarted on "+sharedAddr+" (pid 22, by its supervisor)")
	if len(s.asked) != 5 {
		t.Errorf("asked %d times, want 5", len(s.asked))
	}
}

func TestSameTellsAProcessFromTheNextWithItsID(t *testing.T) {
	p := Process{PID: 21, Args: []string{"mcp"}, Start: stamp}
	for _, tc := range []struct {
		q    Process
		want bool
	}{
		{Process{PID: 21, Args: []string{"mcp"}, Start: stamp}, true},
		{Process{PID: 21, Args: []string{"mcp"}, Start: stamp.Add(time.Hour)}, true}, // the clock stepped
		{Process{PID: 21, Start: stamp}, true},
		{Process{PID: 21}, true},
		{Process{PID: 21, Start: stamp.Add(time.Hour)}, false},
		{Process{PID: 21, Args: []string{"--serve"}, Start: stamp}, false},
		{Process{PID: 22, Args: []string{"mcp"}, Start: stamp}, false},
	} {
		if got := p.same(tc.q); got != tc.want {
			t.Errorf("%+v: %v, want %v", tc.q, got, tc.want)
		}
	}
}

func TestRestartMCPStopsNoServerAfterAnInterruption(t *testing.T) {
	const secondAddr = "127.0.0.1:8746"
	for name, during := range map[string]string{"a question to another server": "question", "the listing before the question": "listing"} {
		s := newSharedSite(t)
		s.procs = nil // no watch, so the second listing is the one before the stop
		ctx, cancel := context.WithCancel(context.Background())
		o := s.options()
		o.MCP.Idle = time.Hour
		var asked []string
		o.MCP.Stop = func(_ context.Context, addr, _ string) error {
			asked = append(asked, addr)
			cancel()
			return &BusyError{Running: 1}
		}
		lists := 0
		o.Lister = listerFunc(func() ([]Process, error) {
			if lists++; lists == 2 && during == "listing" {
				cancel()
			}
			procs, err := s.Processes()
			return append(procs, Process{PID: 31, Exe: s.b, Args: []string{"mcp", "--http", secondAddr, "--token-file", s.args[4], "--dir", s.home}, Owner: currentOwner()}), err
		})
		s.out.Reset()
		if code, err := Run(ctx, &s.out, o); err != nil || code != 1 {
			t.Fatalf("%s: code %d, err %v", name, code, err)
		}
		want := 0
		if during == "question" {
			want = 1
		}
		if len(asked) != want || strings.Count(s.out.String(), "left running on the old build: no longer waiting") != 2 {
			t.Errorf("%s: asked %v, want %d\n%s", name, asked, want, s.out.String())
		}
	}
}

func TestRestartMCPReportsAFinalAnswerAfterABusyOne(t *testing.T) {
	s := newSharedSite(t)
	s.busyFor, s.stopErr = 1, errors.New("it answered 401 Unauthorized")
	o := s.options()
	o.MCP.Idle = time.Hour
	out := s.mustRun(o, 1)
	wantLines(t, out, "left running on the old build: it answered 401 Unauthorized")
	if strings.Contains(out, "still busy") {
		t.Errorf("calls a refusal busy:\n%s", out)
	}
}
