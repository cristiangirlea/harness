package execproto

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/route/table"
	"github.com/cristiangirlea/harness/internal/runlog"
	"github.com/cristiangirlea/harness/internal/tools"
)

func isFakeGate() bool {
	return strings.TrimSuffix(strings.ToLower(filepath.Base(os.Args[0])), ".exe") == tools.GateName
}

// fakeGate stands in for adanext-exec: it answers the handshake with the version in a "speaks" file
// beside it (a "next" file becomes that after one answer), and notes a command instead of running it.
func fakeGate(args []string) int {
	exe, err := os.Executable()
	if err != nil || len(args) == 0 {
		return 126
	}
	switch args[0] {
	case "check":
		version := tools.GateProtocol
		if data, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "speaks")); err == nil {
			version = string(data)
		}
		_ = os.Rename(filepath.Join(filepath.Dir(exe), "next"), filepath.Join(filepath.Dir(exe), "speaks"))
		fmt.Printf(`{"version":%q,"decision":"allow"}`+"\n", version)
		return 0
	case "run":
		_ = os.WriteFile(filepath.Join(filepath.Dir(exe), "ran"), []byte(args[len(args)-1]), 0o644)
		fmt.Println("answered by the gate")
		return 0
	}
	return 121
}

// installFakeGate makes the test binary, under the gate's name, the only program in PATH.
func installFakeGate(t *testing.T) string {
	t.Helper()
	dir, name := t.TempDir(), tools.GateName
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	data, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return dir
}

// registerGateable registers a backend that can gate yolo only and notes the tasks it was given.
func registerGateable(t *testing.T) *[]agent.Task {
	t.Helper()
	t.Setenv("HRN_HOME", t.TempDir())
	ran := &[]agent.Task{}
	agent.Register(fakeBackend{name: "fake-exec", caps: agent.Capabilities{
		Modes: []agent.Mode{agent.ModeAuto, agent.ModeYolo}, CommandGateModes: []agent.Mode{agent.ModeYolo}, Options: []string{"mode"},
	}, run: func(_ context.Context, task agent.Task, _ func(agent.Event)) agent.Result {
		*ran = append(*ran, task)
		return agent.Result{Backend: "fake-exec", Status: agent.StatusOK}
	}})
	return ran
}

func gatedStart(dir, backend, mode string, gate any) map[string]any {
	req := start(dir, backend)
	task := req["task"].(map[string]any)
	task["mode"], task["command_gate"] = mode, gate
	return req
}

func TestHelloNamesTheModesWhoseCommandsCanBeGated(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	want := map[string][]any{"api": {"readonly", "auto", "yolo"}, "claude": {"yolo"}, "codex": {"yolo"}, "gemini": nil, "opencode": nil, "agy": nil}
	for _, worker := range []bool{false, true} {
		data, err := json.Marshal(hello(worker))
		if err != nil {
			t.Fatal(err)
		}
		var msg struct{ Backends []map[string]any }
		if err := json.Unmarshal(data, &msg); err != nil {
			t.Fatal(err)
		}
		seen := 0
		for _, b := range msg.Backends {
			modes, known := want[b["name"].(string)]
			if !known {
				continue
			}
			seen++
			got, listed := b["command_gate_modes"]
			if worker || modes == nil {
				if listed {
					t.Errorf("worker=%t: %s lists gate modes %v, want none", worker, b["name"], got)
				}
			} else if !reflect.DeepEqual(got, modes) {
				t.Errorf("%s gate modes = %v, want %v", b["name"], got, modes)
			}
		}
		if seen != len(want) {
			t.Fatalf("hello named %d of the %d backends", seen, len(want))
		}
	}
}

func TestAGatedStartIsEchoedRecordedAndGivenToTheBackend(t *testing.T) {
	ran := registerGateable(t)
	installFakeGate(t)
	for _, gate := range []bool{true, false} {
		h := openHarness(t, nil)
		h.next(t, "hello")
		h.send(t, gatedStart(t.TempDir(), "fake-exec", "yolo", gate))
		accepted := h.next(t, "accepted")
		if got := accepted["requested"].(map[string]any)["command_gate"]; got != gate {
			t.Errorf("requested.command_gate = %v, want %t", got, gate)
		}
		h.next(t, "result")
		h.exit(t, 0)
		if last := (*ran)[len(*ran)-1]; last.Gate != gate {
			t.Errorf("the backend's task has the gate %t, want %t", last.Gate, gate)
		}
		rec, err := runlog.Load(accepted["run_id"].(string))
		if err != nil || rec.Task.Gate != gate {
			t.Errorf("recorded gate = %t, want %t (%v)", rec.Task.Gate, gate, err)
		}
	}
}

func TestAcceptedLeavesOutAGateNobodyAskedAbout(t *testing.T) {
	registerGateable(t)
	h := openHarness(t, nil)
	h.next(t, "hello")
	h.send(t, start(t.TempDir(), "fake-exec"))
	if got, set := h.next(t, "accepted")["requested"].(map[string]any)["command_gate"]; set {
		t.Errorf("requested.command_gate = %v, want it left out", got)
	}
	h.next(t, "result")
	h.exit(t, 0)
}

func TestACommandGateTheBackendAndModeCannotHonourIsUnsupported(t *testing.T) {
	for _, tc := range []struct {
		name, backend, mode string
		gate                any
		worker              bool
	}{
		{name: "another mode", backend: "fake-exec", mode: "auto", gate: true},
		{name: "another mode, off", backend: "fake-exec", mode: "auto", gate: false},
		{name: "claude auto", backend: "claude", mode: "auto", gate: true},
		{name: "codex readonly", backend: "codex", mode: "readonly", gate: true},
		{name: "gemini yolo", backend: "gemini", mode: "yolo", gate: true},
		{name: "opencode yolo", backend: "opencode", mode: "yolo", gate: true},
		{name: "agy yolo", backend: "agy", mode: "yolo", gate: true},
		{name: "null in another mode", backend: "fake-exec", mode: "auto", gate: nil},
		{name: "worker", backend: "api", mode: "yolo", gate: true, worker: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ran := registerGateable(t)
			installFakeGate(t)
			t.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:1")
			line, _ := json.Marshal(gatedStart(t.TempDir(), tc.backend, tc.mode, tc.gate))
			var out strings.Builder
			code := runMode(context.Background(), strings.NewReader(string(line)+"\n"), &out, nil, tc.worker, createRecord, 0)
			lines := strings.Split(strings.TrimSpace(out.String()), "\n")
			var msg struct {
				Type  string
				Error protocolError
			}
			if err := json.Unmarshal([]byte(lines[len(lines)-1]), &msg); err != nil {
				t.Fatal(err)
			}
			if code != 2 || msg.Type != "rejected" || msg.Error.Code != "unsupported" || !strings.Contains(msg.Error.Message, "command_gate") {
				t.Fatalf("exit %d, last line %+v", code, msg)
			}
			if recs, err := runlog.List(0); err != nil || len(recs) != 0 || len(*ran) != 0 {
				t.Fatalf("a refused start ran or was recorded: %v %v %v", *ran, recs, err)
			}
		})
	}
}

func TestANullCommandGateIsRefusedRatherThanRunUngated(t *testing.T) {
	ran := registerGateable(t)
	h := openHarness(t, nil)
	h.next(t, "hello")
	h.send(t, gatedStart(t.TempDir(), "fake-exec", "yolo", nil))
	if msg := h.next(t, "rejected")["error"].(map[string]any); msg["code"] != "bad_request" || !strings.Contains(msg["message"].(string), "command_gate") {
		t.Fatalf("rejection = %+v", msg)
	}
	h.exit(t, 2)
	if len(*ran) != 0 {
		t.Fatalf("the backend ran %+v", *ran)
	}
}

func TestAGatedStartIsUnavailableWithoutAGateThatSpeaksTheProtocol(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		setup      func(t *testing.T)
	}{
		{"missing", "not in PATH", func(t *testing.T) { t.Setenv("PATH", t.TempDir()) }},
		{"another protocol", "adanext-exec/9", func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(installFakeGate(t), "speaks"), []byte("adanext-exec/9"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ran := registerGateable(t)
			tc.setup(t)
			h := openHarness(t, nil)
			h.next(t, "hello")
			h.send(t, gatedStart(t.TempDir(), "fake-exec", "yolo", true))
			msg := h.next(t, "rejected")["error"].(map[string]any)
			if msg["code"] != "unavailable" || !strings.Contains(msg["message"].(string), tc.want) {
				t.Fatalf("rejection = %+v, want unavailable naming %q", msg, tc.want)
			}
			if strings.Contains(msg["message"].(string), "--gate") {
				t.Errorf("the rejection suggests running without the gate: %s", msg["message"])
			}
			h.exit(t, 2)
			if recs, err := runlog.List(0); err != nil || len(recs) != 0 || len(*ran) != 0 {
				t.Fatalf("a start without its gate ran or was recorded: %v %v %v", *ran, recs, err)
			}
		})
	}
}

func TestAGatedStartIsUnsupportedWithSkillsOn(t *testing.T) {
	for _, skills := range []bool{true, false} {
		t.Setenv("HRN_HOME", t.TempDir())
		installFakeGate(t)
		original, _ := agent.Get("claude")
		agent.Register(fakeBackend{name: "claude", caps: agent.BackendCapabilities(original), run: func(context.Context, agent.Task, func(agent.Event)) agent.Result {
			return agent.Result{Backend: "claude", Status: agent.StatusOK}
		}})
		t.Cleanup(func() { agent.Register(original) })
		h := openHarness(t, nil)
		h.next(t, "hello")
		req := gatedStart(t.TempDir(), "claude", "yolo", true)
		req["task"].(map[string]any)["skills"] = skills
		h.send(t, req)
		if !skills {
			h.next(t, "accepted")
			h.next(t, "result")
			h.exit(t, 0)
			continue
		}
		if msg := h.next(t, "rejected")["error"].(map[string]any); msg["code"] != "unsupported" || !strings.Contains(msg["message"].(string), "skills") {
			t.Fatalf("rejection = %+v", msg)
		}
		h.exit(t, 2)
	}
}

func TestACommandGateIsCheckedAgainstTheBackendHrnPicks(t *testing.T) {
	previous := func(t *testing.T) string {
		rec, err := runlog.Create("gemini", agent.Task{Prompt: "first", Dir: t.TempDir()}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := rec.Close(agent.Result{Backend: "gemini", Status: agent.StatusOK}); err != nil {
			t.Fatal(err)
		}
		return rec.ID()
	}
	for name, edit := range map[string]func(t *testing.T, task map[string]any){
		"routed": func(t *testing.T, task map[string]any) {
			if err := table.Save(runlog.Home(), table.Table{"review": {Backend: "gemini", Set: "manual"}}); err != nil {
				t.Fatal(err)
			}
			task["purpose"] = "review"
		},
		"continued": func(t *testing.T, task map[string]any) { task["continue_run_id"] = previous(t) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HRN_HOME", t.TempDir())
			installFakeGate(t)
			req := gatedStart(t.TempDir(), "", "yolo", true)
			edit(t, req["task"].(map[string]any))
			h := openHarness(t, nil)
			h.next(t, "hello")
			h.send(t, req)
			if msg := h.next(t, "rejected")["error"].(map[string]any); msg["code"] != "unsupported" || !strings.Contains(msg["message"].(string), "gemini backend cannot honour option command_gate") {
				t.Fatalf("rejection = %+v", msg)
			}
			h.exit(t, 2)
		})
	}
}

func TestAContinuationDoesNotInheritTheCommandGate(t *testing.T) {
	ran := registerGateable(t)
	installFakeGate(t)
	previous := ""
	for _, gated := range []bool{true, false} {
		req := gatedStart(t.TempDir(), "fake-exec", "yolo", true)
		if !gated {
			task := req["task"].(map[string]any)
			delete(task, "command_gate")
			task["continue_run_id"], task["fresh"] = previous, true
		}
		h := openHarness(t, nil)
		h.next(t, "hello")
		h.send(t, req)
		accepted := h.next(t, "accepted")
		previous = accepted["run_id"].(string)
		if _, set := accepted["requested"].(map[string]any)["command_gate"]; set != gated {
			t.Errorf("requested = %+v, want command_gate only on the gated run", accepted["requested"])
		}
		for msg := h.nextAny(t); msg["type"] != "result"; msg = h.nextAny(t) {
		}
		h.exit(t, 0)
		if last := (*ran)[len(*ran)-1]; last.Gate != gated {
			t.Errorf("the backend's task has the gate %t, want %t", last.Gate, gated)
		}
	}
}

func TestAGateThatFailsAfterAcceptanceEndsTheRunBeforeTheModelIsAsked(t *testing.T) {
	asked := false
	model := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked = true }))
	t.Cleanup(model.Close)
	registerAPI(t, model.URL)
	if err := os.WriteFile(filepath.Join(installFakeGate(t), "next"), []byte("adanext-exec/9"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := openHarness(t, nil)
	h.next(t, "hello")
	h.send(t, gatedStart(t.TempDir(), "api", "yolo", true))
	h.next(t, "accepted")
	msg := h.nextAny(t)
	for ; msg["type"] == "event"; msg = h.nextAny(t) {
	}
	h.exit(t, 0)
	res, _ := msg["result"].(map[string]any)
	if res["status"] != string(agent.StatusError) || !strings.Contains(fmt.Sprint(res["error"]), "adanext-exec/9") || asked {
		t.Fatalf("result = %+v, model asked: %t", msg, asked)
	}
}

// registerAPI points the api backend at a fake model server for one test.
func registerAPI(t *testing.T, url string) {
	t.Helper()
	t.Setenv("HRN_HOME", t.TempDir())
	original, err := agent.Get("api")
	if err != nil {
		t.Fatal(err)
	}
	api := agent.NewAPIBackend()
	api.BaseURL, api.APIKey = url, "fixture"
	agent.Register(api)
	t.Cleanup(func() { agent.Register(original) })
}

func TestAGatedApiTaskRunsItsCommandThroughTheGate(t *testing.T) {
	turns := 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		turns++
		block, delta, stop := `{"type":"text","text":""}`, `{"type":"text_delta","text":"done"}`, "end_turn"
		if turns == 1 {
			block, stop = `{"type":"tool_use","id":"toolu_1","name":"run_command","input":{}}`, "tool_use"
			delta = `{"type":"input_json_delta","partial_json":"{\"command\":\"echo ungated\"}"}`
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []string{
			`{"type":"message_start","message":{"id":"m","model":"test","usage":{"input_tokens":1,"output_tokens":0}}}`,
			`{"type":"content_block_start","index":0,"content_block":` + block + `}`,
			`{"type":"content_block_delta","index":0,"delta":` + delta + `}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"` + stop + `"},"usage":{"output_tokens":1}}`,
			`{"type":"message_stop"}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", event)
		}
	}))
	t.Cleanup(model.Close)
	registerAPI(t, model.URL)
	gate := installFakeGate(t)

	h := openHarness(t, nil)
	h.next(t, "hello")
	h.send(t, gatedStart(t.TempDir(), "api", "yolo", true))
	h.next(t, "accepted")
	var results []string
	msg := h.nextAny(t)
	for ; msg["type"] == "event"; msg = h.nextAny(t) {
		if e := msg["event"].(map[string]any); e["kind"] == string(agent.EventToolResult) {
			results = append(results, e["text"].(string))
		}
	}
	h.exit(t, 0)
	if res, _ := msg["result"].(map[string]any); res["status"] != string(agent.StatusOK) {
		t.Fatalf("last line = %+v", msg)
	}
	if ran, err := os.ReadFile(filepath.Join(gate, "ran")); err != nil || string(ran) != "echo ungated" {
		t.Errorf("the gate was given %q (%v), want the command", ran, err)
	}
	if len(results) != 1 || !strings.Contains(results[0], "answered by the gate") {
		t.Errorf("tool results = %q, want the gate's output", results)
	}
}
