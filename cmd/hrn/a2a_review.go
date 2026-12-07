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

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/prefs"
	"github.com/cristiangirlea/harness/internal/runlog"
)

const reviewOrigin = "http://hrn.invalid"
const reviewLimit = 64 << 10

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

func claudeTextReview(ctx context.Context, text string) (string, error) {
	p, err := prefs.Load(runlog.Home())
	if err != nil || !p.Enabled("claude") || p.ProviderTarget("claude") != "" || len(p.Accounts["claude"]) != 0 {
		return "", errors.New("review requires an enabled native Claude plan login")
	}
	dir, err := os.MkdirTemp("", "hrn-text-review-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	task := agent.Task{Dir: dir, Prompt: "Review the following supplied text. Give actionable feedback.\n\n" + text, NoTools: true, ChildEnv: []string{"HRN_A2A_TOKEN="}}
	task.Mode = agent.ModeReadOnly
	task.NoSkills = true
	task.MaxTurns = 1
	result := agent.NewClaudeBackend().Run(ctx, task, func(agent.Event) {})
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
		limited := &io.LimitedReader{R: stream, N: 2 * reviewLimit}
		reader := bufio.NewReader(limited)
		req, err := http.ReadRequest(reader)
		if err == io.EOF {
			return nil
		}
		if err != nil || req.ContentLength > reviewLimit || req.ContentLength < 0 || len(req.TransferEncoding) > 0 {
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
	reader := bufio.NewReader(in)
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
		res, err := http.ReadResponse(reader, req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return fmt.Errorf("a2a: peer returned HTTP %d", res.StatusCode)
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, 4*reviewLimit+1))
		if err != nil || len(raw) > 4*reviewLimit {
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

func askReview(args []string) error {
	if len(args) > 1 || (len(args) == 1 && !reviewAlias.MatchString(args[0])) {
		return errors.New("usage: hrn a2a ask [SSH_ALIAS] < text")
	}
	key := os.Getenv("HRN_A2A_TOKEN")
	if len(key) < 32 {
		return errors.New("a2a: missing session token")
	}
	data, err := io.ReadAll(io.LimitReader(os.Stdin, reviewLimit+1))
	if err != nil || len(data) > reviewLimit || len(bytes.TrimSpace(data)) == 0 {
		return errors.New("a2a: expected bounded review text on stdin")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, exe, "a2a", "review-peer")
	if len(args) == 1 {
		cmd = exec.CommandContext(ctx, "ssh", "-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ClearAllForwardings=yes", "-o", "ForwardAgent=no", "--", args[0], "hrn a2a review-peer")
	}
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
	_, err = fmt.Fprintln(os.Stdout, result)
	return err
}
