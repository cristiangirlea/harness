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
