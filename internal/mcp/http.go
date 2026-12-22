package mcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// HTTPPath is where HTTPHandler answers.
const HTTPPath = "/mcp"

// HTTPStopPath is where a POST asks the server to stop, which it does only while no call runs.
const HTTPStopPath = "/stop"

const maxHTTPBody = 4 << 20

var (
	// httpKeepalive spaces the comments that stop clients and proxies from dropping a quiet stream.
	httpKeepalive = 25 * time.Second
	// httpIOWait bounds a body upload and each stream write, so a stalled client cannot hold a handler.
	httpIOWait      = 30 * time.Second
	httpSessionIdle = 24 * time.Hour
	maxHTTPSessions = 256
)

// httpBeforeHandle lets a test pause a registered request just before it reaches the server.
var httpBeforeHandle = func() {}

var (
	errSessionEnded = errors.New("the session has ended")
	errAnswered     = errors.New("the request has been answered")
)

// HTTPHandler serves a Server over MCP Streamable HTTP to loopback clients that present the token.
// Each POST carries one message; a request's own messages travel on its SSE response.
type HTTPHandler struct {
	server *Server
	auth   []byte

	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.Mutex
	sessions map[string]*httpSession
	calls    int // still running, those of ended sessions included
	stopping bool
	stopped  chan struct{}
}

type httpSession struct {
	state *connState

	mu       sync.Mutex
	used     time.Time
	ended    bool
	inflight map[string]context.CancelFunc
}

// ReadTokenFile takes the file's one line; a trailing line break is allowed, inner space is not.
func ReadTokenFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("--token-file: %w", err)
	}
	token := strings.TrimRight(string(data), "\r\n")
	if len(token) < 32 || strings.IndexFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) >= 0 {
		return "", errors.New("--token-file must hold one token of at least 32 visible ASCII characters")
	}
	return token, nil
}

// NewHTTPHandler refuses an empty token: the server runs tools for whoever reaches it.
func NewHTTPHandler(s *Server, token string) (*HTTPHandler, error) {
	if token == "" {
		return nil, errors.New("an HTTP MCP server needs a token")
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &HTTPHandler{server: s, auth: []byte("Bearer " + token), ctx: ctx, cancel: cancel, sessions: map[string]*httpSession{}, stopped: make(chan struct{})}, nil
}

// Stopping is closed once the handler has agreed to stop; from then on it starts no call.
func (h *HTTPHandler) Stopping() <-chan struct{} { return h.stopped }

// Close cancels every running handler and ends all sessions.
func (h *HTTPHandler) Close() {
	h.cancel()
	h.mu.Lock()
	all := h.sessions
	h.sessions = map[string]*httpSession{}
	h.mu.Unlock()
	for _, s := range all {
		s.end()
	}
}

// IsLoopbackHost reports whether a host, with or without a port, names this machine's loopback.
func IsLoopbackHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (h *HTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Armed before any refusal: the server drains an unread body before it answers.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(httpIOWait))
	if r.URL.Path != HTTPPath && r.URL.Path != HTTPStopPath {
		http.NotFound(w, r)
		return
	}
	// A web page that resolves its own name to 127.0.0.1 must not reach the tools.
	if !IsLoopbackHost(r.Host) {
		http.Error(w, "forbidden host", http.StatusForbidden)
		return
	}
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		if err != nil || u.Host == "" || !IsLoopbackHost(u.Host) {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), h.auth) != 1 {
		w.Header().Set("WWW-Authenticate", "Bearer")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.URL.Path == HTTPStopPath {
		h.stop(w, r)
		return
	}
	if v := r.Header.Get("MCP-Protocol-Version"); v != "" && !versionSupported(v) {
		http.Error(w, "unsupported MCP-Protocol-Version", http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodPost:
		h.post(w, r, rc)
	case http.MethodDelete:
		h.delete(w, r)
	default:
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// stop decides and refuses later calls under one lock, so no call can start in between.
func (h *HTTPHandler) stop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	h.mu.Lock()
	calls, first := h.calls, !h.stopping
	if calls == 0 {
		h.stopping = true
	}
	h.mu.Unlock()
	if calls > 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]int{"running": calls})
		return
	}
	w.WriteHeader(http.StatusAccepted)
	if first {
		close(h.stopped)
	}
}

func (h *HTTPHandler) post(w http.ResponseWriter, r *http.Request, rc *http.ResponseController) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxHTTPBody))
	if err != nil {
		// The deadline stays: the server drains an unread body before it answers.
		w.Header().Set("Connection", "close")
		if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "read body", http.StatusBadRequest)
		return
	}
	_ = rc.SetReadDeadline(time.Time{})
	body = bytes.TrimSpace(body)
	var m message
	if len(body) == 0 || body[0] != '{' || json.Unmarshal(body, &m) != nil {
		writeRPCError(w, nil, CodeParseError, "send one JSON-RPC message per request")
		return
	}
	if m.JSONRPC != "2.0" || m.isResponse() && (m.Result == nil) == (m.Error == nil) {
		writeRPCError(w, m.ID, CodeInvalidRequest, "not a JSON-RPC 2.0 request, notification or response")
		return
	}

	var sess *httpSession
	if m.Method == "initialize" && m.isRequest() {
		var p initializeParams
		if !bytes.HasPrefix(bytes.TrimSpace(m.Params), []byte("{")) || json.Unmarshal(m.Params, &p) != nil {
			writeRPCError(w, m.ID, CodeInvalidParams, "initialize: params must be an object")
			return
		}
		var id string
		id, sess = h.newSession()
		w.Header().Set("Mcp-Session-Id", id)
	} else {
		id := r.Header.Get("Mcp-Session-Id")
		if id == "" {
			http.Error(w, "Mcp-Session-Id is required after initialize", http.StatusBadRequest)
			return
		}
		if sess = h.session(id); sess == nil {
			http.Error(w, "unknown session", http.StatusNotFound)
			return
		}
	}

	switch {
	case m.isRequest():
		h.serve(w, r, rc, sess, &m)
	case m.isNotification():
		if m.Method == "notifications/cancelled" {
			var p cancelledParams
			if json.Unmarshal(m.Params, &p) == nil {
				sess.cancelRequest(idKey(p.RequestID))
			}
		}
		w.WriteHeader(http.StatusAccepted)
	case m.isResponse():
		(&conn{connState: sess.state}).route(&m)
		w.WriteHeader(http.StatusAccepted)
	default:
		writeRPCError(w, m.ID, CodeInvalidRequest, "not a request, notification or response")
	}
}

// serve answers one request; its notifications and questions to the client share its response.
func (h *HTTPHandler) serve(w http.ResponseWriter, r *http.Request, rc *http.ResponseController, sess *httpSession, m *message) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stopAfter := context.AfterFunc(h.ctx, cancel)
	defer stopAfter()
	key := idKey(m.ID)
	// Serialize call registration and completion with eviction so the chosen session stays eligible.
	h.mu.Lock()
	if h.stopping {
		h.mu.Unlock()
		http.Error(w, "the server is stopping", http.StatusServiceUnavailable)
		return
	}
	err := sess.start(key, cancel)
	if err == nil {
		h.calls++
	}
	h.mu.Unlock()
	if err != nil {
		if errors.Is(err, errSessionEnded) {
			http.Error(w, "unknown session", http.StatusNotFound)
			return
		}
		writeRPCError(w, m.ID, CodeInvalidRequest, err.Error())
		return
	}
	defer func() {
		h.mu.Lock()
		sess.finish(key)
		h.calls--
		h.mu.Unlock()
	}()

	var out httpOut
	c := &codec{}
	if acceptsEventStream(r.Header.Values("Accept")) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		sse := &sseOut{w: w, rc: rc, cancel: cancel}
		out = sse
		// Headers go out now: a long tool call must not look like a server that never answers.
		w.WriteHeader(http.StatusOK)
		_ = sse.send(nil)
		quit, done := make(chan struct{}), make(chan struct{})
		// The ticker must be gone before the handler returns: nothing may write to w after that.
		defer func() { close(quit); <-done }()
		go func() {
			defer close(done)
			tick := time.NewTicker(httpKeepalive)
			defer tick.Stop()
			for {
				select {
				case <-quit:
					return
				case <-tick.C:
					c.mu.Lock()
					_ = sse.send([]byte(": keep-alive\n\n"))
					c.mu.Unlock()
				}
			}
		}()
	} else {
		out = &jsonOut{key: key}
	}
	c.w = out
	httpBeforeHandle()
	// A DELETE or shutdown since start must not let the call begin.
	if ctx.Err() == nil {
		h.server.handle(ctx, &conn{codec: c, connState: sess.state}, m)
	} else {
		_ = c.fail(m.ID, CodeInvalidRequest, "the request was cancelled before it started")
	}
	// A tool's stray goroutine must not write once this request is answered.
	c.mu.Lock()
	out.finish(w)
	c.mu.Unlock()
}

// acceptsEventStream reports whether an Accept header takes text/event-stream with a quality above zero.
func acceptsEventStream(values []string) bool {
	for _, v := range values {
		for part := range strings.SplitSeq(v, ",") {
			media, params, _ := strings.Cut(part, ";")
			if !strings.EqualFold(strings.TrimSpace(media), "text/event-stream") {
				continue
			}
			q := 1.0
			for p := range strings.SplitSeq(params, ";") {
				k, val, ok := strings.Cut(strings.TrimSpace(p), "=")
				if ok && strings.EqualFold(strings.TrimSpace(k), "q") {
					if q, ok = parseQuality(val); !ok {
						q = 0
					}
				}
			}
			if q > 0 {
				return true
			}
		}
	}
	return false
}

func parseQuality(s string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return f, err == nil
}

// idKey spells a JSON-RPC id one way, so an id matches however the client escaped it.
func idKey(raw json.RawMessage) string {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return string(raw)
	}
	out, err := json.Marshal(v)
	if err != nil {
		return string(raw)
	}
	return string(out)
}

type httpOut interface {
	io.Writer
	finish(w http.ResponseWriter)
}

// sseOut sends each codec line as one SSE event.
type sseOut struct {
	w      http.ResponseWriter
	rc     *http.ResponseController
	cancel context.CancelFunc
	done   bool
}

func (o *sseOut) Write(p []byte) (int, error) {
	var b bytes.Buffer
	b.WriteString("event: message\ndata: ")
	b.Write(bytes.TrimRight(p, "\n"))
	b.WriteString("\n\n")
	if err := o.send(b.Bytes()); err != nil {
		return 0, err
	}
	return len(p), nil
}

// send writes and flushes within httpIOWait; a client that stops reading cancels the call.
func (o *sseOut) send(b []byte) error {
	if o.done {
		return errAnswered
	}
	_ = o.rc.SetWriteDeadline(time.Now().Add(httpIOWait))
	_, err := o.w.Write(b)
	if err == nil {
		err = o.rc.Flush()
	}
	if err != nil {
		o.cancel()
	}
	return err
}

func (o *sseOut) finish(http.ResponseWriter) {
	o.done = true
	_ = o.rc.SetWriteDeadline(time.Time{})
}

// jsonOut keeps only the answer: a client reading plain JSON cannot be sent anything else.
type jsonOut struct {
	key    string
	answer []byte
	done   bool
}

func (o *jsonOut) Write(p []byte) (int, error) {
	if o.done {
		return 0, errAnswered
	}
	var m message
	if err := json.Unmarshal(p, &m); err != nil {
		return 0, err
	}
	if m.isRequest() {
		return 0, errors.New("this client reads plain JSON and cannot be asked")
	}
	if m.isResponse() && idKey(m.ID) == o.key {
		o.answer = bytes.TrimRight(p, "\n")
	}
	return len(p), nil
}

func (o *jsonOut) finish(w http.ResponseWriter) {
	o.done = true
	if o.answer == nil {
		http.Error(w, "no answer", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(o.answer)
}

func writeRPCError(w http.ResponseWriter, id json.RawMessage, code int, msg string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	data, _ := json.Marshal(&message{JSONRPC: "2.0", ID: id, Error: &Error{Code: code, Message: msg}})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = w.Write(data)
}

func (h *HTTPHandler) newSession() (string, *httpSession) {
	var b [16]byte
	_, _ = rand.Read(b[:])
	id := hex.EncodeToString(b[:])
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	s := &httpSession{state: newConnState(), used: now, inflight: map[string]context.CancelFunc{}}
	var oldestID string
	var oldest time.Time
	var oldestActive bool
	for sid, other := range h.sessions {
		used, active, live := other.lastUse(now)
		if !live {
			delete(h.sessions, sid)
			other.end()
			continue
		}
		if oldestID == "" || oldestActive && !active || oldestActive == active && used.Before(oldest) {
			oldestID, oldest, oldestActive = sid, used, active
		}
	}
	if len(h.sessions) >= maxHTTPSessions {
		h.sessions[oldestID].end()
		delete(h.sessions, oldestID)
	}
	h.sessions[id] = s
	return id, s
}

// session finds a live session and marks it used; an idle one past httpSessionIdle is ended.
func (h *HTTPHandler) session(id string) *httpSession {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[id]
	if s != nil && !s.touch(time.Now()) {
		delete(h.sessions, id)
		s.end()
		return nil
	}
	return s
}

func (h *HTTPHandler) delete(w http.ResponseWriter, r *http.Request) {
	id := r.Header.Get("Mcp-Session-Id")
	if id == "" {
		http.Error(w, "Mcp-Session-Id is required", http.StatusBadRequest)
		return
	}
	h.mu.Lock()
	s := h.sessions[id]
	delete(h.sessions, id)
	h.mu.Unlock()
	if s == nil {
		http.Error(w, "unknown session", http.StatusNotFound)
		return
	}
	s.end()
	w.WriteHeader(http.StatusNoContent)
}

func (s *httpSession) lastUse(now time.Time) (used time.Time, active, live bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	active = len(s.inflight) != 0
	return s.used, active, !s.ended && (active || now.Sub(s.used) <= httpSessionIdle)
}

func (s *httpSession) touch(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended || len(s.inflight) == 0 && now.Sub(s.used) > httpSessionIdle {
		return false
	}
	s.used = now
	return true
}

// end cancels the session's running calls; no call starts on it afterwards.
func (s *httpSession) end() {
	s.mu.Lock()
	s.ended = true
	calls := s.inflight
	s.inflight = map[string]context.CancelFunc{}
	s.mu.Unlock()
	for _, cancel := range calls {
		cancel()
	}
}

func (s *httpSession) start(key string, cancel context.CancelFunc) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return errSessionEnded
	}
	if _, dup := s.inflight[key]; dup {
		return errors.New("a request with this id is still running")
	}
	s.inflight[key] = cancel
	return nil
}

func (s *httpSession) finish(key string) {
	s.mu.Lock()
	delete(s.inflight, key)
	s.used = time.Now()
	s.mu.Unlock()
}

func (s *httpSession) cancelRequest(key string) {
	s.mu.Lock()
	cancel := s.inflight[key]
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}
