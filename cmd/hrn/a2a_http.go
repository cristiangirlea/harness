package main

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"time"

	"github.com/cristiangirlea/harness/internal/kernel"
	"github.com/cristiangirlea/harness/internal/owner"
	"github.com/cristiangirlea/harness/internal/runlog"
)

func checkA2AStatus(key, id string, viewer owner.Viewer) error {
	if len(key) < 32 || os.Getenv("HRN_HOME") == "" || !regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_-]{0,127}$`).MatchString(id) {
		return errors.New("a2a: set HRN_HOME, a strong HRN_A2A_TOKEN and one run ID")
	}
	if _, err := runlog.LoadFor(viewer, id); err != nil {
		return errors.New("a2a: allowed run is unavailable")
	}
	return nil
}

func serveA2AStatus(key, id string, out io.Writer) error {
	viewer := owner.LocalViewer()
	if err := checkA2AStatus(key, id, viewer); err != nil {
		return err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	return serveA2AListener(ln, key, id, viewer, out)
}

// serveA2AListener announces ln's URL on out and serves until ln closes.
func serveA2AListener(ln net.Listener, key, id string, viewer owner.Viewer, out io.Writer) error {
	defer ln.Close()
	addr := ln.Addr().String()
	server := http.Server{Handler: a2aStatusHandler(addr, key, viewer, id), ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8192}
	if _, err := fmt.Fprintln(out, "http://"+addr); err != nil {
		return err
	}
	return server.Serve(ln)
}

func a2aStatusHandler(addr, key string, viewer owner.Viewer, id string) http.Handler {
	base := "http://" + addr
	card := map[string]any{
		"name": "HRN", "description": "Authenticated status for one operator-selected local run.", "version": "0.2",
		"supportedInterfaces": []any{map[string]string{"url": base, "protocolBinding": "HTTP+JSON", "protocolVersion": "1.0"}},
		"defaultInputModes":   []string{"application/json"}, "defaultOutputModes": []string{"application/json"}, "capabilities": struct{}{},
		"skills":               []any{map[string]any{"id": "run-status", "name": "Run status", "description": "Read the state of one permitted run.", "tags": []string{"status"}}},
		"securitySchemes":      map[string]any{"local": map[string]any{"httpAuthSecurityScheme": map[string]string{"scheme": "Bearer"}}},
		"securityRequirements": []any{map[string]any{"schemes": map[string]any{"local": map[string]any{"list": []string{}}}}},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Host != addr {
			w.WriteHeader(403)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(405)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/.well-known/agent-card.json" {
			json.NewEncoder(w).Encode(card)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+key)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.WriteHeader(401)
			return
		}
		if r.URL.Path != "/tasks/"+id {
			w.WriteHeader(404)
			return
		}
		rec, err := runlog.LoadFor(viewer, id)
		if err != nil {
			w.WriteHeader(404)
			return
		}
		state := "TASK_STATE_WORKING"
		if rec.Done {
			switch rec.Result.Status {
			case kernel.StatusOK:
				state = "TASK_STATE_COMPLETED"
			case kernel.StatusCanceled:
				state = "TASK_STATE_CANCELED"
			case kernel.StatusRefused:
				state = "TASK_STATE_REJECTED"
			case kernel.StatusError, kernel.StatusBudget, kernel.StatusLimited, kernel.StatusMaxTurns, kernel.StatusTimeout, kernel.StatusInvalidOutput:
				state = "TASK_STATE_FAILED"
			default:
				w.WriteHeader(500)
				return
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"id": id, "contextId": id, "status": map[string]string{"state": state}})
	})
}
