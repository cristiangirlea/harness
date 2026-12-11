package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/prefs/prefstest"
)

func TestA2AReviewRoundTrip(t *testing.T) {
	key := strings.Repeat("x", 32)
	calls := 0
	backend := func(ctx context.Context, input string) (string, error) {
		calls++
		if input != "Review this text" {
			t.Errorf("unexpected input")
		}
		return "A review", nil
	}
	clientIn, peerOut := io.Pipe()
	peerIn, clientOut := io.Pipe()
	finished := make(chan error, 1)
	go func() {
		err := reviewPeer(t.Context(), key, peerIn, peerOut, backend)
		peerOut.Close()
		finished <- err
	}()
	result, err := readReview(t.Context(), key, "Review this text", clientIn, clientOut)
	clientOut.Close()
	clientIn.Close()
	if peerErr := <-finished; peerErr != nil || err != nil || result != "A review" || calls != 1 {
		t.Fatalf("result=%q error=%v peer=%v calls=%d", result, err, peerErr, calls)
	}
}
func TestA2AReviewIsolation(t *testing.T) {
	key := strings.Repeat("k", 32)
	calls := 0
	s := reviewSession{key: key, backend: func(context.Context, string) (string, error) { calls++; return "", errors.New("private diagnostic") }}
	request := func(token, text string) (int, string) {
		data, _ := json.Marshal(reviewInput{Message: reviewMessage{"m", "ROLE_USER", []reviewPart{{text}}}})
		r, _ := http.NewRequest("POST", reviewOrigin+"/message:send", bytes.NewReader(data))
		r.Header.Set("Authorization", "Bearer "+token)
		code, v := s.dispatch(t.Context(), r)
		body, _ := json.Marshal(v)
		return code, string(body)
	}
	if c, _ := request("bad", "text"); c != 401 || calls != 0 {
		t.Fatal("unauthorized")
	}
	c, first := request(key, "text")
	if c != 200 || !strings.Contains(first, "TASK_STATE_FAILED") || strings.Contains(first, "diagnostic") {
		t.Fatal("error not sanitized")
	}
	if c, retry := request(key, "text"); c != 200 || retry != first {
		t.Fatal("retry changed task")
	}
	if c, _ := request(key, "changed"); c != 409 || calls != 1 {
		t.Fatal("replay or conflict invoked backend")
	}
}

func TestA2AReviewPeerBounds(t *testing.T) {
	key := strings.Repeat("b", 32)
	never := func(context.Context, string) (string, error) {
		t.Error("backend called")
		return "", nil
	}
	if err := reviewPeer(t.Context(), "short", strings.NewReader(""), io.Discard, never); err == nil {
		t.Fatal("short key accepted")
	}
	large := "POST /message:send HTTP/1.1\r\nHost: hrn.invalid\r\nContent-Length: " + strconv.Itoa(reviewWire+1) + "\r\n\r\n"
	chunked := "POST /message:send HTTP/1.1\r\nHost: hrn.invalid\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n"
	pipelined := "GET /tasks/x HTTP/1.1\r\nHost: hrn.invalid\r\n\r\nGET /tasks/y HTTP/1.1\r\nHost: hrn.invalid\r\n\r\n"
	headers := "GET /tasks/x HTTP/1.1\r\nHost: hrn.invalid\r\nX-Fill: " + strings.Repeat("a", reviewFrame) + "\r\n\r\n"
	for name, in := range map[string]string{"large": large, "chunked": chunked, "pipelined": pipelined, "headers": headers, "garbage": "not http\r\n\r\n"} {
		if err := reviewPeer(t.Context(), key, strings.NewReader(in), io.Discard, never); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	var out bytes.Buffer
	foreign := "GET /.well-known/agent-card.json HTTP/1.1\r\nHost: attacker.example\r\n\r\n"
	if err := reviewPeer(t.Context(), key, strings.NewReader(foreign), &out, never); err != nil || !strings.HasPrefix(out.String(), "HTTP/1.1 403") {
		t.Fatalf("foreign host: %v %q", err, out.String())
	}
}

func sendReview(t *testing.T, s *reviewSession, key, body string) int {
	t.Helper()
	r, _ := http.NewRequest("POST", reviewOrigin+"/message:send", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+key)
	code, _ := s.dispatch(t.Context(), r)
	return code
}

func TestA2AReviewDispatchRejects(t *testing.T) {
	key := strings.Repeat("d", 32)
	s := reviewSession{key: key, backend: func(context.Context, string) (string, error) {
		t.Error("backend called")
		return "", nil
	}}
	msg := func(fields string) string {
		return `{` + fields + `"message":{"messageId":"m","role":"ROLE_USER","parts":[{"text":"x"}]}}`
	}
	for name, body := range map[string]string{
		"immediate":   msg(`"configuration":{"returnImmediately":true},`),
		"output mode": msg(`"configuration":{"acceptedOutputModes":["image/png"]},`),
		"role":        `{"message":{"messageId":"m","role":"ROLE_AGENT","parts":[{"text":"x"}]}}`,
		"two parts":   `{"message":{"messageId":"m","role":"ROLE_USER","parts":[{"text":"x"},{"text":"y"}]}}`,
		"empty text":  `{"message":{"messageId":"m","role":"ROLE_USER","parts":[{"text":"  "}]}}`,
		"long id":     `{"message":{"messageId":"` + strings.Repeat("i", 129) + `","role":"ROLE_USER","parts":[{"text":"x"}]}}`,
		"no id":       `{"message":{"messageId":"","role":"ROLE_USER","parts":[{"text":"x"}]}}`,
		"long text":   `{"message":{"messageId":"m","role":"ROLE_USER","parts":[{"text":"` + strings.Repeat("t", reviewLimit+1) + `"}]}}`,
		"unknown":     msg(`"extra":1,`),
		"trailing":    msg(``) + `{}`,
		"not json":    `[`,
	} {
		if code := sendReview(t, &s, key, body); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
	for _, path := range []string{"/tasks/x", "/tasks/"} {
		r, _ := http.NewRequest("GET", reviewOrigin+path, nil)
		r.Header.Set("Authorization", "Bearer "+key)
		if code, _ := s.dispatch(t.Context(), r); code != 404 {
			t.Errorf("GET %s before a send: %d", path, code)
		}
	}
}

// peerPipes runs reviewPeer with backend and returns the client's ends.
func peerPipes(t *testing.T, key string, backend reviewer) (io.Reader, io.WriteCloser, <-chan error) {
	clientIn, peerOut := io.Pipe()
	peerIn, clientOut := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := reviewPeer(t.Context(), key, peerIn, peerOut, backend)
		peerOut.Close()
		peerIn.Close()
		done <- err
	}()
	return clientIn, clientOut, done
}

func TestA2AReviewFailedBackend(t *testing.T) {
	key := strings.Repeat("f", 32)
	in, out, done := peerPipes(t, key, func(context.Context, string) (string, error) { return "", errors.New("private") })
	result, err := readReview(t.Context(), key, "text", in, out)
	out.Close()
	if err == nil || !strings.Contains(err.Error(), "did not complete") || result != "" {
		t.Fatalf("result %q, error %v", result, err)
	}
	<-done
}

func TestA2AReviewEscapedTextAtTheLimit(t *testing.T) {
	key := strings.Repeat("e", 32)
	text := strings.Repeat(`<"&`, reviewLimit/3)
	in, out, done := peerPipes(t, key, func(_ context.Context, got string) (string, error) {
		if got != text {
			t.Error("text changed in transit")
		}
		return strings.Repeat("<", reviewLimit), nil
	})
	result, err := readReview(t.Context(), key, text, in, out)
	out.Close()
	if peerErr := <-done; err != nil || peerErr != nil || result != strings.Repeat("<", reviewLimit) {
		t.Fatalf("error %v, peer %v, %d bytes", err, peerErr, len(result))
	}
}

// hostilePeer answers the first request with head, then writes fill until the pipe closes.
func hostilePeer(head, fill string) (*io.PipeReader, *io.PipeWriter) {
	clientIn, peerOut := io.Pipe()
	peerIn, clientOut := io.Pipe()
	go func() {
		reader := bufio.NewReader(peerIn)
		if req, err := http.ReadRequest(reader); err == nil {
			io.Copy(io.Discard, req.Body)
			_, err = io.WriteString(peerOut, head)
			for err == nil && fill != "" {
				_, err = io.WriteString(peerOut, fill)
			}
		}
		peerOut.Close()
		io.Copy(io.Discard, reader)
	}()
	return clientIn, clientOut
}

func TestA2AReviewHostilePeer(t *testing.T) {
	key := strings.Repeat("h", 32)
	endless := strings.Repeat("a", 4096)
	for name, c := range map[string]struct{ head, fill string }{
		"task id":        {"HTTP/1.1 200 OK\r\nContent-Length: 38\r\n\r\n" + `{"task":{"id":"../x","contextId":"c"}}`, ""},
		"endless header": {"HTTP/1.1 200 OK\r\nX-Fill: ", endless},
		"endless drain":  {"HTTP/1.1 404 Not Found\r\nContent-Length: 1000000000000\r\n\r\n", endless},
		"large body":     {"HTTP/1.1 200 OK\r\nContent-Length: " + strconv.Itoa(reviewWire+10) + "\r\n\r\n" + strings.Repeat(" ", reviewWire+10), ""},
	} {
		in, out := hostilePeer(c.head, c.fill)
		done := make(chan error, 1)
		go func() {
			_, err := readReview(t.Context(), key, "text", in, out)
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s accepted", name)
			}
		case <-time.After(10 * time.Second):
			t.Errorf("%s: the client kept reading", name)
		}
		out.Close()
		in.Close()
	}
}

func TestA2AReviewTaskShape(t *testing.T) {
	task := textReviewTask("review-dir", "the text")
	if task.Dir != "review-dir" || !strings.HasSuffix(task.Prompt, "\n\nthe text") || !task.NoTools || !task.NoSkills ||
		task.Mode != agent.ModeReadOnly || task.MaxTurns != 1 || !slices.Contains(task.ChildEnv, "HRN_A2A_TOKEN=") || task.Gate {
		t.Fatalf("%+v", task)
	}
}

func TestA2AReviewPolicy(t *testing.T) {
	accounts := filepath.Join(prefstest.TempDir(t), "account")
	if err := os.MkdirAll(accounts, 0700); err != nil {
		t.Fatal(err)
	}
	accountJSON, _ := json.Marshal(map[string]any{"accounts": map[string]any{"claude": []map[string]string{{"name": "a", "home": accounts}}}})
	for _, c := range []struct {
		name, org, user, want string
	}{
		{"open", "", "", ""},
		{"user enables claude", "", `{"enabled":["claude"]}`, ""},
		{"org disables claude", `{"enabled":["codex"]}`, "", "disabled"},
		{"user disables claude", "", `{"enabled":["codex"]}`, "disabled"},
		{"org provider", `{"billing":"metered","providers":{"claude":{"target":"bedrock"}}}`, "", "native Claude plan"},
		{"named accounts", "", string(accountJSON), "native Claude plan"},
		{"malformed org", `{`, "", "backends.json"},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := prefstest.TempDir(t)
			t.Setenv("HRN_HOME", home)
			org := prefstest.OrgPath(t)
			if c.org != "" {
				prefstest.Write(t, org, c.org)
			}
			if c.user != "" {
				prefstest.Write(t, filepath.Join(home, "backends.json"), c.user)
			}
			var stderr bytes.Buffer
			err := reviewPolicy(&stderr)
			if c.want == "" {
				if err != nil || stderr.Len() != 0 {
					t.Fatalf("refused: %v, stderr %q", err, stderr.String())
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(stderr.String(), "hrn a2a review-peer: "+err.Error()) {
				t.Fatalf("error %v, stderr %q, want %q", err, stderr.String(), c.want)
			}
		})
	}
}

func TestA2AAskRefusesBeforeStarting(t *testing.T) {
	never := func(context.Context, string) (*exec.Cmd, error) {
		t.Error("peer started")
		return nil, errors.New("no")
	}
	key := strings.Repeat("a", 32)
	for _, c := range []struct {
		name, token, input string
		args               []string
	}{
		{"option alias", key, "text", []string{"-oProxyCommand=x"}},
		{"user alias", key, "text", []string{"user@host"}},
		{"two aliases", key, "text", []string{"a", "b"}},
		{"short token", "short", "text", nil},
		{"empty input", key, " \n", nil},
		{"large input", key, strings.Repeat("x", reviewLimit+1), nil},
		{"not utf-8", key, "caf\xe9", nil},
	} {
		t.Setenv("HRN_A2A_TOKEN", c.token)
		if err := askReview(c.args, strings.NewReader(c.input), io.Discard, io.Discard, never); err == nil {
			t.Errorf("%s accepted", c.name)
		}
	}
}

func TestA2AReviewSSHCommand(t *testing.T) {
	t.Setenv("HRN_A2A_TOKEN", strings.Repeat("s", 32))
	cmd, err := reviewCommand(t.Context(), "build-host")
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(cmd.Args[1:], " ")
	for _, want := range []string{"-T -x ", "BatchMode=yes", "StrictHostKeyChecking=yes", "ClearAllForwardings=yes", "ForwardAgent=no", "PermitLocalCommand=no", "-- build-host hrn a2a review-peer"} {
		if !strings.Contains(args, want) {
			t.Errorf("ssh arguments %q lack %q", args, want)
		}
	}
	if !strings.HasSuffix(args, "-- build-host hrn a2a review-peer") || cmd.Env[len(cmd.Env)-1] != "HRN_A2A_TOKEN=" {
		t.Fatalf("args %q, last env %q", args, cmd.Env[len(cmd.Env)-1])
	}
}

// TestHelperA2AReviewPeer is not a test: the test binary runs as "hrn a2a review-peer" with a fake backend.
func TestHelperA2AReviewPeer(t *testing.T) {
	if os.Getenv("HRN_TEST_A2A_PEER") != "1" {
		return
	}
	fmt.Fprintln(os.Stderr, "peer diagnostic")
	err := reviewPeer(context.Background(), os.Getenv("HRN_A2A_TOKEN"), os.Stdin, os.Stdout, func(_ context.Context, text string) (string, error) {
		return "review of " + text + "\x1b]52;c;eA==\x07", nil
	})
	if err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestA2AAskLocalRoundTrip(t *testing.T) {
	t.Setenv("HRN_A2A_TOKEN", strings.Repeat("r", 32))
	start := func(ctx context.Context, alias string) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHelperA2AReviewPeer$")
		cmd.Env = append(os.Environ(), "HRN_TEST_A2A_PEER=1")
		return cmd, nil
	}
	var stdout, stderr bytes.Buffer
	if err := askReview(nil, strings.NewReader("draft"), &stdout, &stderr, start); err != nil {
		t.Fatal(err)
	}
	if got := stdout.String(); !strings.HasPrefix(got, "review of draft") || strings.ContainsRune(got, 0x1b) || strings.ContainsRune(got, 0x07) {
		t.Fatalf("stdout %q", got)
	}
	if !strings.Contains(stderr.String(), "peer diagnostic") {
		t.Fatalf("peer stderr lost: %q", stderr.String())
	}
	t.Setenv("HRN_A2A_TOKEN", strings.Repeat("w", 32))
	failing := func(ctx context.Context, alias string) (*exec.Cmd, error) {
		cmd, _ := start(ctx, alias)
		cmd.Env = append(cmd.Env, "HRN_A2A_TOKEN="+strings.Repeat("o", 32))
		return cmd, nil
	}
	if err := askReview(nil, strings.NewReader("draft"), io.Discard, io.Discard, failing); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("mismatched token: %v", err)
	}
}
