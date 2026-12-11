package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/nowindow"
)

const reviewOrigin = "http://hrn.invalid"
const reviewLimit = 64 << 10

// JSON escaping can grow text sixfold (`<` becomes \u003c); the envelope and headers fit in the rest.
const reviewWire = 6*reviewLimit + 4096
const reviewFrame = reviewWire + 16<<10

type reviewPart struct {
	Text string `json:"text"`
}
type reviewMessage struct {
	ID    string       `json:"messageId"`
	Role  string       `json:"role"`
	Parts []reviewPart `json:"parts"`
}
type reviewConfig struct {
	ReturnImmediately   bool     `json:"returnImmediately,omitempty"`
	AcceptedOutputModes []string `json:"acceptedOutputModes,omitempty"`
}
type reviewInput struct {
	Configuration *reviewConfig `json:"configuration,omitempty"`
	Message       reviewMessage `json:"message"`
}
type reviewStatus struct {
	State   string         `json:"state"`
	Message *reviewMessage `json:"message,omitempty"`
}
type reviewTask struct {
	ID        string       `json:"id"`
	ContextID string       `json:"contextId"`
	Status    reviewStatus `json:"status"`
}
type reviewResult struct {
	Task reviewTask `json:"task"`
}
type reviewer func(context.Context, string) (string, error)

// reviewPolicy refuses the review, saying why on stderr, unless the merged organisation and
// user preferences allow Claude on its native plan login.
func reviewPolicy(stderr io.Writer) error {
	err := checkReviewPolicy(stderr)
	if err != nil {
		fmt.Fprintln(stderr, "hrn a2a review-peer:", err)
	}
	return err
}

func checkReviewPolicy(stderr io.Writer) error {
	layers, err := cliBackendLayers(stderr)
	if err != nil {
		return err
	}
	p := layers.Effective
	if err := p.Check("claude"); err != nil {
		return err
	}
	if p.ProviderTarget("claude") != "" || len(p.Accounts["claude"]) != 0 {
		return errors.New("review requires the native Claude plan login, without a provider or named accounts")
	}
	return nil
}

func textReviewTask(dir, text string) agent.Task {
	task := agent.Task{Dir: dir, Prompt: "Review the following supplied text. Give actionable feedback.\n\n" + text, NoTools: true, ChildEnv: []string{"HRN_A2A_TOKEN="}}
	task.Mode = agent.ModeReadOnly
	task.NoSkills = true
	task.MaxTurns = 1
	return task
}

func claudeTextReview(ctx context.Context, text string) (string, error) {
	// The peer's stderr reaches the operator (over SSH too); stdout is the HTTP stream.
	if err := reviewPolicy(os.Stderr); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "hrn-text-review-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	result := agent.NewClaudeBackend().Run(ctx, textReviewTask(dir, text), func(agent.Event) {})
	if result.Status != agent.StatusOK || strings.TrimSpace(result.Final) == "" || len(result.Final) > reviewLimit {
		return "", errors.New("review unavailable")
	}
	return result.Final, nil
}

type reviewSession struct {
	key     string
	backend reviewer
	input   reviewInput
	task    reviewTask
}

func (s *reviewSession) dispatch(ctx context.Context, r *http.Request) (int, any) {
	if r.Host != "hrn.invalid" {
		return 403, nil
	}
	if r.Method == "GET" && r.URL.Path == "/.well-known/agent-card.json" {
		return 200, map[string]any{"name": "HRN", "version": "0.3", "description": "One text-only Claude Code review per authenticated process session.", "supportedInterfaces": []any{map[string]string{"url": reviewOrigin, "protocolVersion": "1.0", "protocolBinding": "HTTP+JSON"}}, "capabilities": struct{}{}, "defaultInputModes": []string{"text/plain"}, "defaultOutputModes": []string{"text/plain"}, "skills": []any{map[string]any{"id": "text-review", "name": "Text review", "description": "Review one supplied text.", "tags": []string{"review"}}}, "securitySchemes": map[string]any{"local": map[string]any{"httpAuthSecurityScheme": map[string]string{"scheme": "Bearer"}}}, "securityRequirements": []any{map[string]any{"schemes": map[string]any{"local": map[string]any{"list": []string{}}}}}}
	}
	if len(s.key) < 32 || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+s.key)) != 1 {
		return 401, nil
	}
	if r.Method == "GET" && s.task.ID != "" && r.URL.Path == "/tasks/"+s.task.ID {
		return 200, s.task
	}
	if r.Method != "POST" || r.URL.Path != "/message:send" {
		return 404, nil
	}
	var input reviewInput
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF {
		return 400, nil
	}
	if c := input.Configuration; c != nil && (c.ReturnImmediately || (len(c.AcceptedOutputModes) > 0 && !slices.Contains(c.AcceptedOutputModes, "text/plain"))) {
		return 400, nil
	}
	m := input.Message
	if m.Role != "ROLE_USER" || len(m.ID) == 0 || len(m.ID) > 128 || len(m.Parts) != 1 || strings.TrimSpace(m.Parts[0].Text) == "" || len(m.Parts[0].Text) > reviewLimit {
		return 400, nil
	}
	if s.task.ID != "" {
		if m.ID != s.input.Message.ID || m.Parts[0] != s.input.Message.Parts[0] {
			return 409, nil
		}
		return 200, reviewResult{s.task}
	}
	s.input = input
	s.task = reviewTask{ID: rand.Text(), ContextID: rand.Text(), Status: reviewStatus{State: "TASK_STATE_FAILED"}}
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	output, err := s.backend(runCtx, m.Parts[0].Text)
	if err == nil {
		s.task.Status = reviewStatus{State: "TASK_STATE_COMPLETED", Message: &reviewMessage{ID: rand.Text(), Role: "ROLE_AGENT", Parts: []reviewPart{{output}}}}
	}
	return 200, reviewResult{s.task}
}

// Each authenticated pipe owns one review, its retry cache and its result.
func reviewPeer(ctx context.Context, key string, in io.Reader, out io.Writer, backend reviewer) error {
	if len(key) < 32 {
		return errors.New("a2a: set a private HRN_A2A_TOKEN of at least 32 characters")
	}
	session := reviewSession{key: key, backend: backend}
	stream := bufio.NewReader(in)
	for {
		// Bound the complete request including headers before parsing it.
		limited := &io.LimitedReader{R: stream, N: reviewFrame}
		reader := bufio.NewReader(limited)
		req, err := http.ReadRequest(reader)
		if err == io.EOF {
			return nil
		}
		if err != nil || req.ContentLength > reviewWire || req.ContentLength < 0 || len(req.TransferEncoding) > 0 {
			return errors.New("a2a: invalid HTTP request")
		}
		code, value := session.dispatch(ctx, req)
		if err = req.Body.Close(); err != nil || limited.N == 0 {
			return errors.New("a2a: incomplete request")
		}
		if reader.Buffered() != 0 {
			return errors.New("a2a: pipelining unsupported")
		}
		data := []byte{}
		if value != nil {
			data, err = json.Marshal(value)
			if err != nil {
				return err
			}
		}
		res := http.Response{StatusCode: code, ProtoMajor: 1, ProtoMinor: 1, Header: http.Header{"Content-Type": {"application/json"}, "Cache-Control": {"no-store"}}, ContentLength: int64(len(data)), Body: io.NopCloser(bytes.NewReader(data))}
		if err = res.Write(out); err != nil {
			return err
		}
	}
}

func readReview(ctx context.Context, key, text string, in io.Reader, out io.Writer) (string, error) {
	limited := &io.LimitedReader{R: in}
	reader := bufio.NewReader(limited)
	exchange := func(method, path string, data []byte, target any) error {
		req, err := http.NewRequestWithContext(ctx, method, reviewOrigin+path, bytes.NewReader(data))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("A2A-Version", "1.0")
		req.Header.Set("Content-Type", "application/json")
		if err = req.Write(out); err != nil {
			return err
		}
		// A hostile peer must not grow headers or a drained body without bound.
		limited.N = reviewFrame
		res, err := http.ReadResponse(reader, req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return fmt.Errorf("a2a: peer returned HTTP %d", res.StatusCode)
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, reviewWire+1))
		if err != nil || len(raw) > reviewWire {
			return errors.New("invalid peer response")
		}
		return json.Unmarshal(raw, target)
	}
	data, err := json.Marshal(reviewInput{Message: reviewMessage{rand.Text(), "ROLE_USER", []reviewPart{{text}}}})
	if err != nil {
		return "", err
	}
	var sent reviewResult
	if err = exchange("POST", "/message:send", data, &sent); err != nil {
		return "", err
	}
	if !reviewAlias.MatchString(sent.Task.ID) {
		return "", errors.New("invalid task ID")
	}
	var task reviewTask
	if err = exchange("GET", "/tasks/"+sent.Task.ID, nil, &task); err != nil {
		return "", err
	}
	m := task.Status.Message
	if task.ID != sent.Task.ID || task.ContextID != sent.Task.ContextID || task.Status.State != "TASK_STATE_COMPLETED" || m == nil || m.Role != "ROLE_AGENT" || len(m.Parts) != 1 {
		return "", errors.New("a2a: review did not complete")
	}
	return m.Parts[0].Text, nil
}

var reviewAlias = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

// reviewCommand starts the peer as a child of this executable, or on alias's host over SSH.
func reviewCommand(ctx context.Context, alias string) (*exec.Cmd, error) {
	if alias != "" {
		cmd := exec.CommandContext(ctx, "ssh", "-T", "-x", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ClearAllForwardings=yes", "-o", "ForwardAgent=no", "-o", "PermitLocalCommand=no", "--", alias, "hrn a2a review-peer")
		nowindow.Set(cmd)
		// The token travels in the Authorization header, never to ssh or its configured commands.
		cmd.Env = append(os.Environ(), "HRN_A2A_TOKEN=")
		return cmd, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, exe, "a2a", "review-peer")
	nowindow.Set(cmd)
	return cmd, nil
}

func askReview(args []string, stdin io.Reader, stdout, stderr io.Writer, start func(context.Context, string) (*exec.Cmd, error)) error {
	if len(args) > 1 || (len(args) == 1 && !reviewAlias.MatchString(args[0])) {
		return errors.New("usage: hrn a2a ask [SSH_ALIAS] < text")
	}
	key := os.Getenv("HRN_A2A_TOKEN")
	if len(key) < 32 {
		return errors.New("a2a: set a private HRN_A2A_TOKEN of at least 32 characters")
	}
	data, err := io.ReadAll(io.LimitReader(stdin, reviewLimit+1))
	if err != nil || len(data) > reviewLimit || len(bytes.TrimSpace(data)) == 0 {
		return errors.New("a2a: expected bounded review text on stdin")
	}
	// JSON would replace invalid bytes, changing the text and its size on the way.
	if !utf8.Valid(data) {
		return errors.New("a2a: expected UTF-8 review text on stdin")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	alias := ""
	if len(args) == 1 {
		alias = args[0]
	}
	cmd, err := start(ctx, alias)
	if err != nil {
		return err
	}
	cmd.Stderr = stderr
	to, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	from, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	result, err := readReview(ctx, key, string(data), from, to)
	to.Close()
	if err != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if err != nil {
		return err
	}
	if waitErr != nil {
		return waitErr
	}
	// The review is model text a peer controls: no terminal control sequences reach the screen.
	_, err = fmt.Fprintln(stdout, printable(result))
	return err
}
