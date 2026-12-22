package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

const testToken = "0123456789abcdef0123456789abcdef"

// testClient fails a test that would otherwise hang on a stream that never ends.
var testClient = &http.Client{Timeout: 30 * time.Second}

type httpPeer struct {
	t     *testing.T
	url   string
	h     *HTTPHandler
	close func() // stops the handler and waits for its requests; safe to call twice
}

func newHTTPPeer(t *testing.T, srv *Server) *httpPeer {
	t.Helper()
	h, err := NewHTTPHandler(srv, testToken)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	var once sync.Once
	p := &httpPeer{t: t, url: ts.URL + "/mcp", h: h}
	p.close = func() { once.Do(func() { h.Close(); ts.Close() }) }
	t.Cleanup(p.close)
	return p
}

func (p *httpPeer) request(ctx context.Context, method, session, body string, header map[string]string) *http.Response {
	p.t.Helper()
	req, err := http.NewRequestWithContext(ctx, method, p.url, strings.NewReader(body))
	if err != nil {
		p.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if session != "" {
		req.Header.Set("Mcp-Session-Id", session)
	}
	for k, v := range header {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	resp, err := testClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	return resp
}

func (p *httpPeer) post(session, body string) *http.Response {
	p.t.Helper()
	return p.request(context.Background(), http.MethodPost, session, body, nil)
}

// initialize opens a session declaring caps and returns its id.
func (p *httpPeer) initialize(caps string) string {
	p.t.Helper()
	resp := p.post("", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":`+caps+`,"clientInfo":{"name":"t","version":"1"}}}`)
	msgs := readEvents(p.t, resp)
	if resp.StatusCode != http.StatusOK || len(msgs) != 1 || msgs[0].Result == nil {
		p.t.Fatalf("initialize: status %d, messages %+v", resp.StatusCode, msgs)
	}
	if !strings.Contains(string(msgs[0].Result), `"protocolVersion":"2025-06-18"`) {
		p.t.Fatalf("initialize negotiated %s", msgs[0].Result)
	}
	id := resp.Header.Get("Mcp-Session-Id")
	if id == "" {
		p.t.Fatal("initialize returned no Mcp-Session-Id")
	}
	if r := p.post(id, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); r.StatusCode != http.StatusAccepted {
		p.t.Fatalf("notifications/initialized: status %d", r.StatusCode)
	}
	return id
}

// readEvents reads a whole SSE or JSON response body as messages.
func readEvents(t *testing.T, resp *http.Response) []message {
	t.Helper()
	defer resp.Body.Close()
	var out []message
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		var m message
		if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
			t.Fatal(err)
		}
		return append(out, m)
	}
	r := bufio.NewReader(resp.Body)
	for {
		m, err := nextEvent(r)
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, *m)
	}
}

func nextEvent(r *bufio.Reader) (*message, error) {
	var data string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" && data != "" {
			var m message
			if err := json.Unmarshal([]byte(data), &m); err != nil {
				return nil, err
			}
			return &m, nil
		}
		if rest, ok := strings.CutPrefix(line, "data: "); ok {
			data += rest
		}
	}
}

func TestHTTPRefusesARequestWithoutItsToken(t *testing.T) {
	p := newHTTPPeer(t, echoServer())
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`
	for name, auth := range map[string]string{
		"missing":      "",
		"wrong":        "Bearer " + strings.Repeat("x", len(testToken)),
		"longer":       "Bearer " + testToken + "x",
		"no scheme":    testToken,
		"other scheme": "Basic " + testToken,
	} {
		resp := p.request(context.Background(), http.MethodPost, "", body, map[string]string{"Authorization": auth})
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s token: status %d, want 401", name, resp.StatusCode)
		}
		if resp.Header.Get("Mcp-Session-Id") != "" {
			t.Errorf("%s token: a session was opened", name)
		}
	}
}

func TestHTTPRefusesAForeignHostOrOrigin(t *testing.T) {
	p := newHTTPPeer(t, echoServer())
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`
	for name, h := range map[string]map[string]string{
		"host":        {"Host": "evil.example"},
		"origin":      {"Origin": "http://evil.example"},
		"null origin": {"Origin": "null"},
		"lookalike":   {"Origin": "http://localhost.evil.example"},
	} {
		req, _ := http.NewRequest(http.MethodPost, p.url, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+testToken)
		req.Header.Set("Accept", "application/json, text/event-stream")
		for k, v := range h {
			if k == "Host" {
				req.Host = v
			} else {
				req.Header.Set(k, v)
			}
		}
		resp, err := testClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", name, resp.StatusCode)
		}
	}
	resp := p.request(context.Background(), http.MethodPost, "", body, map[string]string{"Origin": "http://localhost:3000"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("a localhost origin: status %d, want 200", resp.StatusCode)
	}
}

func TestHTTPSessionsOpenServeAndEnd(t *testing.T) {
	p := newHTTPPeer(t, echoServer())
	list := `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`

	if resp := p.post("", list); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("no session id: status %d, want 400", resp.StatusCode)
	}
	if resp := p.post("not-a-session", list); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown session: status %d, want 404", resp.StatusCode)
	}

	id := p.initialize(`{}`)
	msgs := readEvents(t, p.post(id, list))
	if len(msgs) != 1 || !strings.Contains(string(msgs[0].Result), `"name":"echo"`) {
		t.Fatalf("tools/list: %+v", msgs)
	}

	if other := p.initialize(`{}`); other == id {
		t.Fatal("two sessions share an id")
	}

	if resp := p.request(context.Background(), http.MethodGet, id, "", nil); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET: status %d, want 405", resp.StatusCode)
	}
	if resp := p.request(context.Background(), http.MethodDelete, "", "", nil); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("DELETE without a session: status %d, want 400", resp.StatusCode)
	}
	if resp := p.request(context.Background(), http.MethodDelete, id, "", nil); resp.StatusCode != http.StatusNoContent {
		t.Errorf("DELETE: status %d, want 204", resp.StatusCode)
	}
	if resp := p.post(id, list); resp.StatusCode != http.StatusNotFound {
		t.Errorf("a deleted session: status %d, want 404", resp.StatusCode)
	}
}

func TestHTTPToolCallStreamsProgressThenTheResult(t *testing.T) {
	p := newHTTPPeer(t, echoServer())
	id := p.initialize(`{}`)
	resp := p.post(id, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"echo","arguments":{"text":"hi"},"_meta":{"progressToken":"p1"}}}`)
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type %q, want text/event-stream", ct)
	}
	msgs := readEvents(t, resp)
	if len(msgs) != 2 || msgs[0].Method != "notifications/progress" || string(msgs[1].ID) != "7" {
		t.Fatalf("want progress then the result, got %+v", msgs)
	}
	if !strings.Contains(string(msgs[1].Result), "echo: hi") {
		t.Fatalf("result %s", msgs[1].Result)
	}
}

func TestHTTPToolCallAnswersPlainJSON(t *testing.T) {
	srv := echoServer()
	for _, tool := range askServer(t).tools {
		srv.AddTool(tool)
	}
	p := newHTTPPeer(t, srv)
	id := p.initialize(`{"elicitation":{}}`)
	jsonOnly := map[string]string{"Accept": "application/json"}

	resp := p.request(context.Background(), http.MethodPost, id, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo","arguments":{"text":"hi"},"_meta":{"progressToken":"p1"}}}`, jsonOnly)
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type %q, want application/json", ct)
	}
	msgs := readEvents(t, resp)
	if len(msgs) != 1 || string(msgs[0].ID) != "3" || !strings.Contains(string(msgs[0].Result), "echo: hi") {
		t.Fatalf("plain JSON answer: %+v", msgs)
	}

	// Without a stream the tool cannot ask its question: it fails at once instead of waiting.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	msgs = readEvents(t, p.request(ctx, http.MethodPost, id, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"ask"}}`, jsonOnly))
	if len(msgs) != 1 || !strings.Contains(string(msgs[0].Result), `"isError":true`) {
		t.Fatalf("a question without a stream: %+v", msgs)
	}
}

func TestHTTPToolAsksTheClientOnItsStream(t *testing.T) {
	p := newHTTPPeer(t, askServer(t))
	id := p.initialize(`{"elicitation":{}}`)
	resp := p.post(id, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"ask"}}`)
	defer resp.Body.Close()
	r := bufio.NewReader(resp.Body)

	q, err := nextEvent(r)
	if err != nil || q.Method != "elicitation/create" || !q.hasID() {
		t.Fatalf("want the tool's question first, got %+v (%v)", q, err)
	}
	answer := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"action":"accept","content":{"approve":true}}}`, q.ID)
	if a := p.post(id, answer); a.StatusCode != http.StatusAccepted {
		t.Fatalf("answer: status %d", a.StatusCode)
	}
	res, err := nextEvent(r)
	if err != nil || string(res.ID) != "5" || !strings.Contains(string(res.Result), "accept:true") {
		t.Fatalf("result %+v (%v)", res, err)
	}
}

func TestHTTPSessionsKeepTheirOwnCapabilities(t *testing.T) {
	p := newHTTPPeer(t, askServer(t))
	_ = p.initialize(`{"elicitation":{}}`)
	plain := p.initialize(`{}`)
	msgs := readEvents(t, p.post(plain, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"ask"}}`))
	if len(msgs) != 1 || !strings.Contains(string(msgs[0].Result), "no elicitation") {
		t.Fatalf("a session without elicitation was asked: %+v", msgs)
	}
}

// slowServer offers "wait", which blocks until its context ends and reports that on stopped.
func slowServer(started, stopped chan struct{}) *Server {
	s := NewServer(Implementation{Name: "slow", Version: "1"}, "")
	var once sync.Once
	s.AddTool(Tool{Name: "wait", Handler: func(ctx context.Context, _ Call) (CallResult, error) {
		close(started)
		<-ctx.Done()
		once.Do(func() { close(stopped) })
		return CallResult{}, ctx.Err()
	}})
	return s
}

func waitFor(t *testing.T, ch chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal(what)
	}
}

func TestHTTPCancelledNotificationStopsTheHandler(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	p := newHTTPPeer(t, slowServer(started, stopped))
	id := p.initialize(`{}`)
	go func() {
		resp := p.post(id, `{"jsonrpc":"2.0","id":"w1","method":"tools/call","params":{"name":"wait"}}`)
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}()
	waitFor(t, started, "the tool did not start")
	if r := p.post(id, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"w1"}}`); r.StatusCode != http.StatusAccepted {
		t.Fatalf("cancel: status %d", r.StatusCode)
	}
	waitFor(t, stopped, "notifications/cancelled did not reach the handler")
}

func TestHTTPClientLeavingStopsTheHandler(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	p := newHTTPPeer(t, slowServer(started, stopped))
	id := p.initialize(`{}`)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, p.url, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"wait"}}`))
		req.Header.Set("Authorization", "Bearer "+testToken)
		req.Header.Set("Mcp-Session-Id", id)
		req.Header.Set("Accept", "text/event-stream")
		// Hold the stream open until the client leaves, so only cancel can stop the tool.
		if resp, err := testClient.Do(req); err == nil {
			<-ctx.Done()
			resp.Body.Close()
		}
	}()
	waitFor(t, started, "the tool did not start")
	select {
	case <-stopped:
		t.Fatal("the tool stopped while the client was still there")
	case <-time.After(200 * time.Millisecond):
	}
	cancel()
	waitFor(t, stopped, "the client went away but the handler kept running")
}

func TestHTTPCloseStopsRunningHandlers(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	p := newHTTPPeer(t, slowServer(started, stopped))
	id := p.initialize(`{}`)
	go func() {
		resp := p.post(id, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"wait"}}`)
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}()
	waitFor(t, started, "the tool did not start")
	p.h.Close()
	waitFor(t, stopped, "Close left a handler running")
}

func TestHTTPLongCallSendsHeadersAtOnceAndKeepsTheStreamAlive(t *testing.T) {
	old := httpKeepalive
	httpKeepalive = 20 * time.Millisecond
	t.Cleanup(func() { httpKeepalive = old })
	release := make(chan struct{})
	srv := NewServer(Implementation{Name: "slow", Version: "1"}, "")
	srv.AddTool(Tool{Name: "hold", Handler: func(ctx context.Context, _ Call) (CallResult, error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return CallResult{Content: []Content{TextContent("done")}}, nil
	}})
	p := newHTTPPeer(t, srv)
	id := p.initialize(`{}`)

	// The response headers arrive while the tool still runs.
	resp := p.post(id, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"hold"}}`)
	defer resp.Body.Close()
	r := bufio.NewReader(resp.Body)
	line, err := r.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, ":") {
		t.Fatalf("want a keep-alive comment while the tool runs, got %q (%v)", line, err)
	}
	close(release)
	res, err := nextEvent(r)
	if err != nil || string(res.ID) != "9" || !strings.Contains(string(res.Result), "done") {
		t.Fatalf("result %+v (%v)", res, err)
	}
}

func TestHTTPRefusesBatchesBadJSONAndLargeBodies(t *testing.T) {
	p := newHTTPPeer(t, echoServer())
	id := p.initialize(`{}`)
	for name, tc := range map[string]struct {
		body string
		want int
	}{
		"batch":     {`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, http.StatusBadRequest},
		"bad json":  {`{"jsonrpc":`, http.StatusBadRequest},
		"empty":     {``, http.StatusBadRequest},
		"too large": {`{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"` + strings.Repeat("a", maxHTTPBody) + `"}}`, http.StatusRequestEntityTooLarge},
	} {
		resp := p.post(id, tc.body)
		resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Errorf("%s: status %d, want %d", name, resp.StatusCode, tc.want)
		}
	}
	resp := p.request(context.Background(), http.MethodPost, id, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"MCP-Protocol-Version": "1999-01-01"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("unsupported protocol version: status %d, want 400", resp.StatusCode)
	}
	resp = p.request(context.Background(), http.MethodPost, id, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"MCP-Protocol-Version": ProtocolVersion})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("a supported protocol version: status %d, want 200", resp.StatusCode)
	}
}

func TestHTTPNeedsAToken(t *testing.T) {
	if _, err := NewHTTPHandler(echoServer(), ""); err == nil {
		t.Fatal("an empty token was accepted")
	}
}

func TestIsLoopbackHost(t *testing.T) {
	for host, want := range map[string]bool{
		"127.0.0.1": true, "127.0.0.1:8745": true, "localhost": true, "LOCALHOST:1": true,
		"[::1]:80": true, "::1": true, "": false, "0.0.0.0": false, "10.0.0.1:80": false,
		"example.invalid": false, "localhost.example.invalid": false, "[::]:80": false,
	} {
		if got := IsLoopbackHost(host); got != want {
			t.Errorf("IsLoopbackHost(%q) = %v, want %v", host, got, want)
		}
	}
}

func setFor[T any](t *testing.T, v *T, to T) {
	old := *v
	*v = to
	t.Cleanup(func() { *v = old })
}

// startCall posts a tools/call on its own stream and keeps reading it until the test ends.
func (p *httpPeer) startCall(session, body string) {
	go func() {
		resp := p.post(session, body)
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}()
}

func TestHTTPAnIdleSessionExpires(t *testing.T) {
	setFor(t, &httpSessionIdle, 50*time.Millisecond)
	p := newHTTPPeer(t, echoServer())
	id := p.initialize(`{}`)
	time.Sleep(150 * time.Millisecond)
	if resp := p.post(id, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("an expired session: status %d, want 404", resp.StatusCode)
	}
}

func TestHTTPKeepsSessionsWithRunningCalls(t *testing.T) {
	for _, name := range []string{"sweep", "same client", "eviction"} {
		t.Run(name, func(t *testing.T) {
			setFor(t, &httpSessionIdle, time.Minute)
			setFor(t, &maxHTTPSessions, 2)
			started, release := make(chan struct{}), make(chan struct{})
			srv := NewServer(Implementation{Name: "slow", Version: "1"}, "")
			srv.AddTool(Tool{Name: "hold", Handler: func(ctx context.Context, _ Call) (CallResult, error) {
				close(started)
				select {
				case <-release:
					return CallResult{Content: []Content{TextContent("done")}}, ctx.Err()
				case <-ctx.Done():
					return CallResult{}, ctx.Err()
				}
			}})
			p := newHTTPPeer(t, srv)
			id := p.initialize(`{}`)
			var idle string
			age := 2 * httpSessionIdle
			if name == "eviction" {
				idle = p.initialize(`{}`)
				age = httpSessionIdle / 2
			}
			resp := p.post(id, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"hold"}}`)
			defer resp.Body.Close()
			waitFor(t, started, "the tool did not start")
			p.h.mu.Lock()
			sess := p.h.sessions[id]
			sess.mu.Lock()
			sess.used = time.Now().Add(-age)
			sess.mu.Unlock()
			p.h.mu.Unlock()

			if name != "same client" {
				p.initialize(`{}`)
			}
			complete := func() {
				close(release)
				if msgs := readEvents(t, resp); len(msgs) != 1 || !strings.Contains(string(msgs[0].Result), "done") {
					t.Fatalf("running call did not complete successfully: %+v", msgs)
				}
			}
			if name == "sweep" {
				complete()
			}
			ping := `{"jsonrpc":"2.0","id":3,"method":"ping"}`
			r := p.post(id, ping)
			r.Body.Close()
			if r.StatusCode != http.StatusOK {
				t.Fatalf("ping after %s: status %d, want 200", name, r.StatusCode)
			}
			if idle != "" {
				r := p.post(idle, ping)
				r.Body.Close()
				if r.StatusCode != http.StatusNotFound {
					t.Errorf("idle session at capacity: status %d, want 404", r.StatusCode)
				}
			}
			if name != "sweep" {
				complete()
			}
		})
	}
}

func TestHTTPANewSessionSweepsExpiredIdleOnes(t *testing.T) {
	setFor(t, &httpSessionIdle, 50*time.Millisecond)
	p := newHTTPPeer(t, echoServer())
	id := p.initialize(`{}`)
	time.Sleep(150 * time.Millisecond)
	p.initialize(`{}`)
	p.h.mu.Lock()
	_, kept := p.h.sessions[id]
	p.h.mu.Unlock()
	if kept {
		t.Fatal("an expired session with no call survived another client's initialize")
	}
}

func TestHTTPCapEvictsTheOldestBusySessionWhenAllAreBusy(t *testing.T) {
	setFor(t, &httpSessionIdle, time.Minute)
	setFor(t, &maxHTTPSessions, 2)
	started, release := make(chan struct{}, 2), make(chan struct{})
	srv := NewServer(Implementation{Name: "slow", Version: "1"}, "")
	srv.AddTool(Tool{Name: "hold", Handler: func(ctx context.Context, _ Call) (CallResult, error) {
		started <- struct{}{}
		select {
		case <-release:
			return CallResult{Content: []Content{TextContent("done")}}, nil
		case <-ctx.Done():
			return CallResult{}, ctx.Err()
		}
	}})
	p := newHTTPPeer(t, srv)
	call := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"hold"}}`
	older, newer := p.initialize(`{}`), p.initialize(`{}`)
	respOlder := p.post(older, call)
	defer respOlder.Body.Close()
	<-started
	respNewer := p.post(newer, call)
	defer respNewer.Body.Close()
	<-started
	p.h.mu.Lock()
	sess := p.h.sessions[older]
	sess.mu.Lock()
	sess.used = time.Now().Add(-30 * time.Second)
	sess.mu.Unlock()
	p.h.mu.Unlock()

	p.initialize(`{}`)
	if body, _ := io.ReadAll(respOlder.Body); strings.Contains(string(body), "done") {
		t.Fatalf("the evicted session's call finished: %s", body)
	}
	close(release)
	if msgs := readEvents(t, respNewer); len(msgs) != 1 || !strings.Contains(string(msgs[0].Result), "done") {
		t.Fatalf("the newer busy session's call did not complete: %+v", msgs)
	}
}

func TestHTTPEndingASessionStopsItsCalls(t *testing.T) {
	for name, end := range map[string]func(t *testing.T, p *httpPeer, id string){
		"delete": func(t *testing.T, p *httpPeer, id string) {
			if r := p.request(context.Background(), http.MethodDelete, id, "", nil); r.StatusCode != http.StatusNoContent {
				t.Fatalf("DELETE: status %d", r.StatusCode)
			}
		},
		"eviction": func(_ *testing.T, p *httpPeer, _ string) {
			p.initialize(`{}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			if name == "eviction" {
				// Set before the server starts, so it is restored only after the server's handlers end.
				setFor(t, &maxHTTPSessions, 1)
			}
			started, stopped := make(chan struct{}), make(chan struct{})
			p := newHTTPPeer(t, slowServer(started, stopped))
			id := p.initialize(`{}`)
			p.startCall(id, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"wait"}}`)
			waitFor(t, started, "the tool did not start")
			end(t, p, id)
			waitFor(t, stopped, "the session ended but its call kept running")
		})
	}
}

func TestHTTPInitializeWithBadParamsOpensNoSession(t *testing.T) {
	p := newHTTPPeer(t, echoServer())
	for _, params := range []string{`"x"`, `null`, `[]`} {
		resp := p.post("", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":`+params+`}`)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest || resp.Header.Get("Mcp-Session-Id") != "" {
			t.Fatalf("params %s: status %d, session %q", params, resp.StatusCode, resp.Header.Get("Mcp-Session-Id"))
		}
	}
	p.h.mu.Lock()
	n := len(p.h.sessions)
	p.h.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d sessions open after a failed initialize", n)
	}
}

func TestHTTPToolsListAnswersPlainJSON(t *testing.T) {
	p := newHTTPPeer(t, echoServer())
	id := p.initialize(`{}`)
	for _, accept := range []string{"application/json", "application/json, text/event-stream;q=0"} {
		resp := p.request(context.Background(), http.MethodPost, id, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, map[string]string{"Accept": accept})
		if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Fatalf("Accept %q: Content-Type %q", accept, ct)
		}
		if msgs := readEvents(t, resp); len(msgs) != 1 || !strings.Contains(string(msgs[0].Result), `"name":"echo"`) {
			t.Fatalf("Accept %q: %+v", accept, msgs)
		}
	}
}

func TestAcceptsEventStream(t *testing.T) {
	for accept, want := range map[string]bool{
		"application/json, text/event-stream":       true,
		"text/event-stream;q=0.5":                   true,
		"TEXT/EVENT-STREAM":                         true,
		"application/json, text/event-stream;q=0":   false,
		"application/json, text/event-stream; q=0.": false,
		"text/event-stream;q=x":                     false,
		"application/json":                          false,
		"":                                          false,
	} {
		if got := acceptsEventStream([]string{accept}); got != want {
			t.Errorf("acceptsEventStream(%q) = %v, want %v", accept, got, want)
		}
	}
}

func TestHTTPMatchesIDsHoweverTheyAreEscaped(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	srv := slowServer(started, stopped)
	for _, tool := range echoServer().tools {
		srv.AddTool(tool)
	}
	p := newHTTPPeer(t, srv)
	id := p.initialize(`{}`)

	resp := p.request(context.Background(), http.MethodPost, id, `{"jsonrpc":"2.0","id":"a<b","method":"tools/call","params":{"name":"echo","arguments":{"text":"hi"}}}`, map[string]string{"Accept": "application/json"})
	if msgs := readEvents(t, resp); resp.StatusCode != http.StatusOK || len(msgs) != 1 || !strings.Contains(string(msgs[0].Result), "echo: hi") {
		t.Fatalf("an id with <: status %d, %+v", resp.StatusCode, msgs)
	}

	p.startCall(id, `{"jsonrpc":"2.0","id":"q1","method":"tools/call","params":{"name":"wait"}}`)
	waitFor(t, started, "the tool did not start")
	// The cancel spells q as the JSON escape u0071 (rune 92 is a backslash), the call spells it plainly.
	p.post(id, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"`+string(rune(92))+`u00711"}}`)
	waitFor(t, stopped, "a cancel spelling the id another way did not reach the call")
}

func TestHTTPRefusesASecondCallWithARunningID(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	p := newHTTPPeer(t, slowServer(started, stopped))
	id := p.initialize(`{}`)
	call := `{"jsonrpc":"2.0","id":"w1","method":"tools/call","params":{"name":"wait"}}`
	p.startCall(id, call)
	waitFor(t, started, "the tool did not start")
	resp := p.post(id, call)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a duplicate running id: status %d, want 400", resp.StatusCode)
	}
	p.post(id, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"w1"}}`)
	waitFor(t, stopped, "the first call was lost")
}

func TestHTTPMalformedRepliesLeaveTheQuestionOpen(t *testing.T) {
	p := newHTTPPeer(t, askServer(t))
	id := p.initialize(`{"elicitation":{}}`)
	resp := p.post(id, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"ask"}}`)
	defer resp.Body.Close()
	r := bufio.NewReader(resp.Body)
	q, err := nextEvent(r)
	if err != nil || q.Method != "elicitation/create" {
		t.Fatalf("want the question, got %+v (%v)", q, err)
	}
	for _, bad := range []string{
		`{"jsonrpc":"2.0","id":` + string(q.ID) + `}`,
		`{"jsonrpc":"2.0","id":` + string(q.ID) + `,"result":{},"error":{"code":1,"message":"x"}}`,
		`{"id":` + string(q.ID) + `,"result":{"action":"decline"}}`,
		`{"jsonrpc":"2.0"}`,
	} {
		if r := p.post(id, bad); r.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", bad, r.StatusCode)
		}
	}
	p.post(id, `{"jsonrpc":"2.0","id":`+string(q.ID)+`,"result":{"action":"accept","content":{"approve":true}}}`)
	if res, err := nextEvent(r); err != nil || !strings.Contains(string(res.Result), "accept:true") {
		t.Fatalf("result %+v (%v)", res, err)
	}
}

func TestHTTPSessionsAnswerOnlyTheirOwnQuestions(t *testing.T) {
	p := newHTTPPeer(t, askServer(t))
	ask := func(session string) *bufio.Reader {
		resp := p.post(session, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"ask"}}`)
		t.Cleanup(func() { resp.Body.Close() })
		r := bufio.NewReader(resp.Body)
		if q, err := nextEvent(r); err != nil || q.Method != "elicitation/create" {
			t.Fatalf("want the question, got %+v (%v)", q, err)
		}
		return r
	}
	a, b := p.initialize(`{"elicitation":{}}`), p.initialize(`{"elicitation":{}}`)
	ra, rb := ask(a), ask(b)
	// Both sessions numbered their question 1: an answer must reach only its own session.
	p.post(a, `{"jsonrpc":"2.0","id":1,"result":{"action":"accept","content":{"approve":true}}}`)
	if res, err := nextEvent(ra); err != nil || !strings.Contains(string(res.Result), "accept:true") {
		t.Fatalf("session a: %+v (%v)", res, err)
	}
	p.post(b, `{"jsonrpc":"2.0","id":1,"result":{"action":"decline"}}`)
	if res, err := nextEvent(rb); err != nil || !strings.Contains(string(res.Result), "decline:false") {
		t.Fatalf("session b: %+v (%v)", res, err)
	}
}

// rawPost sends a request by hand, so a test can stall the upload or stop reading the answer.
func rawPost(t *testing.T, p *httpPeer, auth, session string, contentLength int, body string) net.Conn {
	t.Helper()
	u, _ := url.Parse(p.url)
	c, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	fmt.Fprintf(c, "POST /mcp HTTP/1.1\r\nHost: %s\r\nAuthorization: %s\r\nMcp-Session-Id: %s\r\nAccept: application/json, text/event-stream\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", u.Host, auth, session, contentLength, body)
	return c
}

func TestHTTPAStalledUploadIsRefused(t *testing.T) {
	setFor(t, &httpIOWait, 200*time.Millisecond)
	p := newHTTPPeer(t, echoServer())
	id := p.initialize(`{}`)
	for auth, want := range map[string]int{"Bearer " + testToken: http.StatusBadRequest, "Bearer wrong": http.StatusUnauthorized} {
		c := rawPost(t, p, auth, id, 100, `{"jsonrpc"`)
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		resp, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil {
			t.Fatalf("%s: no answer to a stalled upload: %v", auth, err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("%s: status %d, want %d", auth, resp.StatusCode, want)
		}
	}
}

func TestHTTPAClientThatStopsReadingStopsTheCall(t *testing.T) {
	setFor(t, &httpIOWait, 200*time.Millisecond)
	stopped := make(chan struct{})
	srv := NewServer(Implementation{Name: "flood", Version: "1"}, "")
	srv.AddTool(Tool{Name: "flood", Handler: func(ctx context.Context, call Call) (CallResult, error) {
		chunk := strings.Repeat("x", 64<<10)
		for ctx.Err() == nil {
			call.Progress(chunk)
		}
		close(stopped)
		return CallResult{}, ctx.Err()
	}})
	p := newHTTPPeer(t, srv)
	id := p.initialize(`{}`)
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"flood","_meta":{"progressToken":"p"}}}`
	rawPost(t, p, "Bearer "+testToken, id, len(body), body) // and never read the answer
	waitFor(t, stopped, "a client that stopped reading held the call")
}

func TestHTTPDeleteBeforeDispatchNeverStartsTheCall(t *testing.T) {
	for name, accept := range map[string]string{"sse": "application/json, text/event-stream", "json": "application/json"} {
		t.Run(name, func(t *testing.T) {
			started, stopped := make(chan struct{}), make(chan struct{})
			p := newHTTPPeer(t, slowServer(started, stopped))
			id := p.initialize(`{}`)
			reached, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			setFor(t, &httpBeforeHandle, func() { close(reached); <-release })
			// Cleanups run newest first: free the paused request, wait for the handlers, then restore the hook.
			t.Cleanup(p.close)
			t.Cleanup(func() { once.Do(func() { close(release) }) })
			answer := make(chan *http.Response, 1)
			go func() {
				req, _ := http.NewRequest(http.MethodPost, p.url, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"wait"}}`))
				req.Header.Set("Authorization", "Bearer "+testToken)
				req.Header.Set("Mcp-Session-Id", id)
				req.Header.Set("Accept", accept)
				if resp, err := testClient.Do(req); err == nil {
					answer <- resp
				}
			}()
			waitFor(t, reached, "the call was not registered")
			if r := p.request(context.Background(), http.MethodDelete, id, "", nil); r.StatusCode != http.StatusNoContent {
				t.Fatalf("DELETE: status %d", r.StatusCode)
			}
			once.Do(func() { close(release) })
			var msgs []message
			select {
			case resp := <-answer:
				msgs = readEvents(t, resp)
			case <-time.After(5 * time.Second):
				t.Fatal("no answer to the cancelled call")
			}
			select {
			case <-started:
				t.Fatal("a call started after its session was deleted")
			default:
			}
			if len(msgs) != 1 || string(msgs[0].ID) != "1" || msgs[0].Error == nil {
				t.Fatalf("want a JSON-RPC error for the cancelled call, got %+v", msgs)
			}
		})
	}
}

// stop posts to the stop path and returns the status and body.
func (p *httpPeer) stop(method string, header map[string]string) (int, string) {
	p.t.Helper()
	q := *p
	q.url = strings.TrimSuffix(p.url, HTTPPath) + HTTPStopPath
	resp := q.request(context.Background(), method, "", "", header)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		p.t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

func (p *httpPeer) stopping() bool {
	select {
	case <-p.h.Stopping():
		return true
	default:
		return false
	}
}

func TestHTTPAnIdleServerStopsAndTakesNoNewCall(t *testing.T) {
	p := newHTTPPeer(t, echoServer())
	id := p.initialize(`{}`)
	for range 2 { // asking twice is harmless
		if code, _ := p.stop(http.MethodPost, nil); code != http.StatusAccepted {
			t.Fatalf("status %d, want 202", code)
		}
	}
	if !p.stopping() {
		t.Fatal("the server agreed to stop and did not say so")
	}
	for _, r := range []*http.Response{
		p.post(id, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`),
		p.post("", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{}}}`),
	} {
		r.Body.Close()
		if r.StatusCode != http.StatusServiceUnavailable {
			t.Errorf("a call after the stop: status %d, want 503", r.StatusCode)
		}
	}
}

func TestHTTPABusyServerRefusesToStop(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	p := newHTTPPeer(t, slowServer(started, stopped))
	id := p.initialize(`{}`)
	p.startCall(id, `{"jsonrpc":"2.0","id":"w1","method":"tools/call","params":{"name":"wait"}}`)
	waitFor(t, started, "the tool did not start")
	if code, body := p.stop(http.MethodPost, nil); code != http.StatusConflict || strings.TrimSpace(body) != `{"running":1}` {
		t.Fatalf("status %d, body %q; want 409 naming one call", code, body)
	}
	if p.stopping() {
		t.Fatal("a refused stop still stops the server")
	}
	select {
	case <-stopped:
		t.Fatal("the refused stop cancelled the call")
	default:
	}

	p.post(id, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"w1"}}`).Body.Close()
	waitFor(t, stopped, "the call did not end")
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if code, _ := p.stop(http.MethodPost, nil); code == http.StatusAccepted {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the server still counts a call that ended")
		}
	}
}

// A call whose session was ended is still winding down, so the server is not idle yet.
func TestHTTPCountsACallWhoseSessionEnded(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	srv := NewServer(Implementation{Name: "slow", Version: "1"}, "")
	srv.AddTool(Tool{Name: "stubborn", Handler: func(context.Context, Call) (CallResult, error) {
		close(started)
		<-release
		return CallResult{}, nil
	}})
	p := newHTTPPeer(t, srv)
	defer close(release)
	id := p.initialize(`{}`)
	p.startCall(id, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"stubborn"}}`)
	waitFor(t, started, "the tool did not start")
	p.request(context.Background(), http.MethodDelete, id, "", nil).Body.Close()
	if code, _ := p.stop(http.MethodPost, nil); code != http.StatusConflict {
		t.Fatalf("status %d with a call still running, want 409", code)
	}
}

func TestHTTPStopNeedsTheTokenAndALoopbackCaller(t *testing.T) {
	p := newHTTPPeer(t, echoServer())
	for _, tc := range []struct {
		method string
		header map[string]string
		want   int
	}{
		{http.MethodPost, map[string]string{"Authorization": ""}, http.StatusUnauthorized},
		{http.MethodPost, map[string]string{"Authorization": "Bearer wrong"}, http.StatusUnauthorized},
		{http.MethodPost, map[string]string{"Origin": "http://evil.invalid"}, http.StatusForbidden},
		{http.MethodGet, nil, http.StatusMethodNotAllowed},
	} {
		if code, _ := p.stop(tc.method, tc.header); code != tc.want {
			t.Errorf("%s %v: status %d, want %d", tc.method, tc.header, code, tc.want)
		}
	}
	if p.stopping() {
		t.Fatal("a refused request stopped the server")
	}
}

func TestHTTPAPanicOrARepeatedIDLeavesTheServerStoppable(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	srv := NewServer(Implementation{Name: "slow", Version: "1"}, "")
	srv.AddTool(Tool{Name: "boom", Handler: func(context.Context, Call) (CallResult, error) { panic("boom") }})
	srv.AddTool(Tool{Name: "hold", Handler: func(context.Context, Call) (CallResult, error) {
		close(started)
		<-release
		return CallResult{}, nil
	}})
	p := newHTTPPeer(t, srv)
	id := p.initialize(`{}`)
	r := p.post(id, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"boom"}}`)
	_, _ = io.Copy(io.Discard, r.Body)
	r.Body.Close()

	hold := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"hold"}}`
	running := p.post(id, hold)
	defer running.Body.Close()
	waitFor(t, started, "the tool did not start")
	r = p.post(id, hold)
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("a repeated id: status %d, want 400", r.StatusCode)
	}
	if code, body := p.stop(http.MethodPost, nil); code != http.StatusConflict || !strings.Contains(body, `"running":1`) {
		t.Fatalf("status %d, body %q; want one running call", code, body)
	}
	close(release)
	_, _ = io.Copy(io.Discard, running.Body)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if code, _ := p.stop(http.MethodPost, nil); code == http.StatusAccepted {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("a call that ended is still counted")
		}
	}
}
