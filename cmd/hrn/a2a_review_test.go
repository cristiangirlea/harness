package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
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
	large := "POST /message:send HTTP/1.1\r\nHost: hrn.invalid\r\nContent-Length: 70000\r\n\r\n"
	chunked := "POST /message:send HTTP/1.1\r\nHost: hrn.invalid\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n"
	pipelined := "GET /tasks/x HTTP/1.1\r\nHost: hrn.invalid\r\n\r\nGET /tasks/y HTTP/1.1\r\nHost: hrn.invalid\r\n\r\n"
	headers := "GET /tasks/x HTTP/1.1\r\nHost: hrn.invalid\r\nX-Fill: " + strings.Repeat("a", 2*reviewLimit) + "\r\n\r\n"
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
