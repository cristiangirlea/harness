package main

import (
	"encoding/json"
	"github.com/cristiangirlea/harness/internal/owner"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestA2AHTTPBoundary(t *testing.T) {
	key := strings.Repeat("x", 32)
	handler := a2aStatusHandler("127.0.0.1:12345", key, owner.LocalViewer(), "allowed")
	for _, c := range []struct {
		method, path, token string
		status              int
	}{
		{"GET", "/.well-known/agent-card.json", "", 200}, {"GET", "/tasks/allowed", "", 401}, {"GET", "/tasks/other", key, 404}, {"POST", "/tasks/allowed:cancel", key, 405}, {"POST", "/message:send", key, 405},
	} {
		r := httptest.NewRequest(c.method, "http://127.0.0.1:12345"+c.path, nil)
		if c.token != "" {
			r.Header.Set("Authorization", "Bearer "+c.token)
		}
		rw := httptest.NewRecorder()
		handler.ServeHTTP(rw, r)
		if rw.Code != c.status || strings.Contains(rw.Body.String(), key) {
			t.Fatalf("%s %s: %d", c.method, c.path, rw.Code)
		}
	}
}

func TestA2AOwnership(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HRN_HOME", home)
	t.Setenv("HRN_OWNER", "local:reader")
	const id = "selected"
	const addr = "127.0.0.1:12345"
	key := strings.Repeat("k", 32)
	dir := filepath.Join(home, "runs", id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "task.json")
	viewer := owner.LocalViewer()
	missing := checkA2AStatus(key, id, viewer)
	if missing == nil {
		t.Fatal("startup accepted a missing record")
	}
	handler := a2aStatusHandler(addr, key, viewer, id)
	read := func() (int, string) {
		r := httptest.NewRequest("GET", "http://"+addr+"/tasks/"+id, nil)
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	missingCode, missingBody := read()
	if missingCode != 404 || missingBody != "" {
		t.Fatal("unexpected missing response")
	}
	for _, item := range []struct {
		name, principal string
		allowed         bool
	}{
		{"owned", "local:reader", true}, {"reassigned", "user:other", false}, {"legacy", "", true},
	} {
		t.Run(item.name, func(t *testing.T) {
			data, err := json.Marshal(struct {
				Owner string `json:"owner,omitempty"`
			}{item.principal})
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(file, data, 0600); err != nil {
				t.Fatal(err)
			}
			err = checkA2AStatus(key, id, viewer)
			code, body := read()
			if item.allowed {
				if err != nil || code != 200 || !strings.Contains(body, "TASK_STATE_WORKING") {
					t.Fatalf("allowed: %v, %d", err, code)
				}
			} else if err == nil || err.Error() != missing.Error() || code != missingCode || body != missingBody {
				t.Fatalf("startup or read disclosed an inaccessible record")
			}
		})
	}
}
