package update

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cristiangirlea/harness/internal/mcp"
)

// MCPRestarter holds the hooks that restart a shared MCP server.
type MCPRestarter struct {
	Stop    func(ctx context.Context, addr, tokenFile string) error
	Answers func(ctx context.Context, addr string) bool
	Idle    time.Duration // how long to wait for running calls to end; 0 gives up at once
	Every   time.Duration // between two questions to a busy server
	Lost    time.Duration // for a server to end that took a stop whose answer was lost
	Wait    time.Duration // for a supervisor to start the server again
	Up      time.Duration // for a server started here to answer
}

func (r *MCPRestarter) defaults() {
	if r.Stop == nil {
		r.Stop = StopMCP
	}
	if r.Answers == nil {
		r.Answers = answers
	}
	if r.Every == 0 {
		r.Every = 2 * time.Second
	}
	if r.Lost == 0 {
		// The server gives its open requests 5 seconds when it stops.
		r.Lost = 8 * time.Second
	}
	if r.Wait == 0 {
		// Supervisors that take the exit for a crash commonly back off for up to a minute.
		r.Wait = 90 * time.Second
	}
	if r.Up == 0 {
		r.Up = 30 * time.Second
	}
}

// BusyError is a server's refusal to stop while calls run; Running is 0 when it did not say how many.
type BusyError struct{ Running int }

func (e *BusyError) Error() string {
	switch {
	case e.Running > 1:
		return fmt.Sprintf("%d calls are running", e.Running)
	case e.Running == 1:
		return "1 call is running"
	}
	return "a call is running"
}

// StopMCP asks the hrn mcp server on a loopback address to stop, which it refuses while a call runs.
func StopMCP(ctx context.Context, addr, tokenFile string) error {
	// The port is checked too: in localhost:x@host, a URL reads host as the server.
	host, port, err := net.SplitHostPort(addr)
	if err != nil || !mcp.IsLoopbackHost(host) {
		return fmt.Errorf("%q is not a loopback address", addr)
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return fmt.Errorf("%q is not a loopback address with a port", addr)
	}
	token, err := mcp.ReadTokenFile(tokenFile)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+dialAddr(addr)+mcp.HTTPStopPath, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	// The token may go to this address only, so no redirect is followed.
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusAccepted:
		return nil
	case http.StatusConflict:
		var busy struct {
			Running int `json:"running"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1024)).Decode(&busy)
		return &BusyError{Running: busy.Running}
	case http.StatusNotFound:
		return errors.New("it is too old to say whether it is idle; restart it by hand this once")
	}
	// Not resp.Status: its text is whatever holds the port, sent to a terminal.
	return fmt.Errorf("it answered %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
}

// dialAddr turns localhost into the address the server binds for it, as another program may hold ::1.
func dialAddr(addr string) string {
	if host, port, err := net.SplitHostPort(addr); err == nil && strings.EqualFold(host, "localhost") {
		return net.JoinHostPort("127.0.0.1", port)
	}
	return addr
}

func answers(ctx context.Context, addr string) bool {
	d := net.Dialer{Timeout: time.Second}
	c, err := d.DialContext(ctx, "tcp", dialAddr(addr))
	if err != nil {
		return false
	}
	c.Close()
	return true
}

type sharedServer struct {
	addr, tokenFile string
	paths           []string // must be absolute for the arguments to mean the same from here
	bad             error    // why the arguments could not be read
}

// sharedServerOf reads an hrn mcp command line; stdio servers belong to their host and are not shared.
func sharedServerOf(p Process) (sharedServer, bool) {
	var s sharedServer
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&s.addr, "http", "", "")
	fs.StringVar(&s.tokenFile, "token-file", "", "")
	dir := fs.String("dir", ".", "")
	profile := fs.String("retrieval-profile", "", "")
	fs.Bool("allow-dangerous-runs", false, "")
	s.bad = fs.Parse(p.Args[1:])
	if s.bad == nil && fs.NArg() > 0 {
		// ps shows a path with a space as two arguments.
		s.bad = fmt.Errorf("unexpected %q", fs.Arg(0))
	}
	s.paths = []string{*dir, s.tokenFile}
	if *profile != "" {
		s.paths = append(s.paths, *profile)
	}
	shared := s.addr != ""
	for _, a := range fs.Args() {
		name, _, _ := strings.Cut(a, "=")
		shared = shared || name == "--http" || name == "-http"
	}
	return s, shared
}

// fixed says why the server could not be started again from here, before anything is stopped.
func (s sharedServer) fixed() string {
	if s.bad != nil {
		return "its arguments were not understood: " + s.bad.Error()
	}
	for _, path := range s.paths {
		if !filepath.IsAbs(path) {
			return "it was started with a relative path; give --dir, --token-file and --retrieval-profile as full paths"
		}
	}
	return ""
}

// mcpServers restarts the shared servers when asked, lists the rest and returns how many restarts failed.
func (o *Options) mcpServers(ctx context.Context, out io.Writer, procs []Process, hrn []string, done, current map[string]bool) (failed int) {
	var listed []Process
	offer := false
	for _, p := range procs {
		target, aside := mcpTarget(p.Exe, hrn)
		if current[target] && !aside && !startedBefore(p, target) {
			continue
		}
		s, shared := sharedServerOf(p)
		if !shared || !o.RestartMCP {
			listed = append(listed, p)
			offer = offer || shared
			continue
		}
		left := func(why string) {
			fmt.Fprintf(out, "mcp server (pid %d) left running on the old build: %s\n", p.PID, why)
			failed++
		}
		// The arguments decide what starts and who holds its token, so another account's are not run here.
		if p.Owner == "" || p.Owner != currentOwner() {
			left("it does not belong to the user running the update")
			continue
		}
		if !done[target] && !current[target] {
			left(target + " was not replaced")
			continue
		}
		if why := s.fixed(); why != "" {
			left(why)
			continue
		}
		if o.DryRun {
			when := "if no call is running"
			if o.MCP.Idle > 0 {
				when = fmt.Sprintf("once no call is running, waiting up to %s", o.MCP.Idle)
			}
			fmt.Fprintf(out, "would restart mcp server (pid %d) on %s %s\n", p.PID, s.addr, when)
			continue
		}
		supervised, err := o.stopWhenIdle(ctx, out, p, s)
		if err != nil {
			left(err.Error())
			continue
		}
		var wait time.Duration
		if supervised {
			wait = o.MCP.Wait
			fmt.Fprintf(out, "mcp server (pid %d) stopped; waiting up to %s for its supervisor to start it again\n", p.PID, wait)
		} else {
			fmt.Fprintf(out, "mcp server (pid %d) stopped; what started it is gone, so it is started here\n", p.PID)
		}
		how, err := o.startMCP(ctx, p, s.addr, target, hrn, wait)
		if err != nil {
			fmt.Fprintf(out, "failed to restart mcp server: %v; start it by hand: hrn %s\n", err, strings.Join(p.Args, " "))
			failed++
			continue
		}
		fmt.Fprintf(out, "mcp server restarted on %s (%s)\n", s.addr, how)
	}
	if len(listed) > 0 {
		fmt.Fprintln(out, "still on the old build until their host restarts them:")
		for _, p := range listed {
			fmt.Fprintf(out, "  %s\n", DescribeProcess(p))
		}
	}
	if offer {
		fmt.Fprintln(out, "add --restart-mcp to restart the shared ones (--http) when no call is running")
	}
	return failed
}

func startedBefore(p Process, target string) bool {
	info, err := os.Stat(target)
	return p.Start.IsZero() || err != nil || p.Start.Before(info.ModTime())
}

// stopWhenIdle asks again until the running calls have ended; the server decides, so none is cut off.
// It asks only while p itself is listed, as another server may hold the address by then, and says
// whether what started p was last seen running, since a wrapper can end together with it.
func (o *Options) stopWhenIdle(ctx context.Context, out io.Writer, p Process, s sharedServer) (supervised bool, err error) {
	deadline := time.Now().Add(o.MCP.Idle)
	supervised = true
	for waiting := false; ; {
		if procs, lerr := o.Lister.Processes(); lerr == nil {
			i := slices.IndexFunc(procs, p.same)
			if i < 0 {
				return supervised, nil
			}
			if runsInside(os.Getpid(), p.PID, procs) {
				return supervised, errors.New("this update runs inside one of its calls; run it from a terminal")
			}
			supervised = parentRuns(procs[i], procs)
		}
		if ctx.Err() != nil {
			return supervised, errors.New("no longer waiting for running calls")
		}
		// Not cancelled with ctx: once asked, only the answer says whether the server goes on.
		err := o.MCP.Stop(context.WithoutCancel(ctx), s.addr, s.tokenFile)
		if err == nil {
			return supervised, nil
		}
		var busy *BusyError
		var lost *url.Error
		isBusy, isLost := errors.As(err, &busy), errors.As(err, &lost)
		timeUp := !time.Now().Before(deadline)
		// A busy machine can lose one answer; the server's own answers other than busy are final.
		if !(isBusy || isLost && waiting) || timeUp || ctx.Err() != nil {
			switch {
			case isLost && o.endsSoon(ctx, p):
				return supervised, nil
			case ctx.Err() != nil:
				return supervised, errors.New("no longer waiting for running calls")
			case o.MCP.Idle > 0 && (isBusy || isLost && waiting):
				return supervised, fmt.Errorf("still busy after %s: %w", o.MCP.Idle, err)
			}
			return supervised, err
		}
		if !waiting {
			waiting = true
			fmt.Fprintf(out, "mcp server (pid %d) is busy: %v; waiting up to %s, Ctrl+C leaves it on the old build\n", p.PID, err, o.MCP.Idle)
		}
		select {
		case <-ctx.Done():
			return supervised, errors.New("no longer waiting for running calls")
		case <-time.After(o.MCP.Every):
		}
	}
}

// endsSoon gives a server that may have taken the stop the time to end its work.
func (o *Options) endsSoon(ctx context.Context, p Process) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), o.MCP.Lost)
	defer cancel()
	return waitGone(ctx, o.Lister, p.PID, p.same) == nil
}

// same tells p from another program that got its id during a long wait. A listing can lack the
// arguments for a moment; then only a clearly later start speaks against it.
func (p Process) same(q Process) bool {
	if q.PID != p.PID {
		return false
	}
	if len(q.Args) == 0 {
		return q.Start.IsZero() || p.Start.IsZero() || q.Start.Before(p.Start.Add(5*time.Second))
	}
	return slices.Equal(q.Args, p.Args)
}

// runsInside says that pid was started, through any number of processes, by of.
func runsInside(pid, of int, procs []Process) bool {
	byID := map[int]Process{}
	for _, p := range procs {
		byID[p.PID] = p
	}
	for range procs {
		p, ok := byID[pid]
		if !ok || !parentRuns(p, procs) {
			return false
		}
		if p.PPID == of {
			return true
		}
		pid = p.PPID
	}
	return false
}

// parentRuns says that what started p is still there; a younger process only took over its id.
func parentRuns(p Process, procs []Process) bool {
	return slices.ContainsFunc(procs, func(q Process) bool {
		return q.PID == p.PPID && (q.Start.IsZero() || p.Start.IsZero() || !q.Start.After(p.Start))
	})
}

// startMCP leaves the start to a supervisor for wait: two servers would fight over the port.
func (o *Options) startMCP(ctx context.Context, p Process, addr, target string, hrn []string, wait time.Duration) (how string, err error) {
	gone, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := waitGone(gone, o.Lister, p.PID, p.same); err != nil {
		return "", err
	}
	if o.awaitMCP(ctx, addr, wait) {
		procs, _ := o.Lister.Processes()
		for _, q := range MCPServersOf(procs, hrn) {
			if s, _ := sharedServerOf(q); s.addr == addr {
				return fmt.Sprintf("pid %d, by its supervisor", q.PID), nil
			}
		}
		return "", fmt.Errorf("another program answers on %s", addr)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	log := filepath.Join(o.Home, "mcp.log")
	if _, port, err := net.SplitHostPort(addr); err == nil {
		log = filepath.Join(o.Home, "mcp-"+port+".log")
	}
	pid, err := o.Restarter.Start(target, p.Args, log, log)
	if err != nil {
		return "", err
	}
	if !o.awaitMCP(ctx, addr, o.MCP.Up) {
		return "", fmt.Errorf("started pid %d, but nothing answers on %s (log %s)", pid, addr, log)
	}
	return fmt.Sprintf("pid %d, log %s", pid, log), nil
}

func (o *Options) awaitMCP(ctx context.Context, addr string, wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for {
		if o.MCP.Answers(ctx, addr) {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(200 * time.Millisecond):
		}
	}
}
