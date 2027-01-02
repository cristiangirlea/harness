package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cristiangirlea/harness/internal/kernel"
	"github.com/cristiangirlea/harness/internal/mcp"
	"github.com/cristiangirlea/harness/internal/tools"
)

type shapeMCPOutput string

func TestParseCheckDescriptionsChangeOnlyWhenEnabled(t *testing.T) {
	b := NewAPIBackend()
	before, plain := b.offeredTools(Task{}, nil)
	checked, definitions := b.offeredTools(Task{Options: Options{ParseCheck: true}}, nil)
	after, again := b.offeredTools(Task{}, nil)
	for i, tool := range definitions {
		want := plain[i].Description
		if tool.Name == "edit_file" || tool.Name == "write_file" {
			want += " With parse_check on, a change that leaves a .go or .json file unparseable is refused; make each edit whole."
		}
		if tool.Description != want || checked[tool.Name].Description != want || after[tool.Name].Description != before[tool.Name].Description || again[i].Description != plain[i].Description {
			t.Errorf("description changed incorrectly for %s", tool.Name)
		}
	}
}

func TestAPIParseCheckReturnsAnErrorAndPreservesTheFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	const original = "package a\nvar x = 1\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	res, _, fake := runFake(t, [][]string{
		toolTurn("edit", "edit_file", `{"path":"a.go","old_string":"1","new_string":"("}`), textTurn("done"),
	}, Task{Prompt: "edit", Dir: dir, Options: Options{ParseCheck: true, Mode: ModeYolo}})
	if res.Status != StatusOK || len(fake.requests) != 2 {
		t.Fatalf("result: %+v", res)
	}
	result := lastToolResult(t, fake.requests[1])
	if result["is_error"] != true || !strings.Contains(fmt.Sprint(result["content"]), "a.go would not parse") {
		t.Fatalf("tool result: %v", result)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != original {
		t.Fatalf("file changed: %q, %v", data, err)
	}
}

func (s shapeMCPOutput) Tools() []mcp.ToolInfo {
	return []mcp.ToolInfo{{Name: "output"}}
}

func (s shapeMCPOutput) CallTool(context.Context, string, json.RawMessage) (mcp.CallResult, error) {
	return mcp.CallResult{Content: []mcp.Content{mcp.TextContent(string(s))}}, nil
}

func TestAPIShapingStoresAndReadsOriginal(t *testing.T) {
	text := "count 10000\n" + strings.Repeat("working\n", 10000) + "done\n"
	hash := sha256.Sum256([]byte(text))
	handle := fmt.Sprintf("%x", hash)[:16]
	fake := &fakeAPI{turns: [][]string{
		toolTurn("output", "mcp__test__output", `{}`),
		toolTurn("original", "read_original", fmt.Sprintf(`{"handle":%q}`, handle)),
		textTurn("done"),
	}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	b := NewAPIBackend()
	b.BaseURL, b.APIKey = srv.URL, "test"
	b.Tools = append(b.Tools, tools.FromMCP("test", shapeMCPOutput(text))...)
	runDir := t.TempDir()
	var results []Event
	res := b.Run(t.Context(), Task{Prompt: "inspect output", Dir: t.TempDir(), RunDir: runDir,
		Options: Options{ShapeTools: true, Mode: ModeYolo}}, func(e Event) {
		if e.Kind == EventToolResult {
			results = append(results, e)
		}
	})
	if res.Status != StatusOK || len(results) != 2 || len(fake.requests) != 3 {
		t.Fatalf("status=%s error=%s results=%d requests=%d", res.Status, res.Error, len(results), len(fake.requests))
	}
	summary := fmt.Sprintf("count 10000\nworking\n[repeated 10000 times]\ndone\n\noriginal: %s (%d bytes); read_original reads it", handle, len(text))
	if results[0].IsError || results[0].Text != summary {
		t.Fatalf("shaped event: bytes=%d error=%v", len(results[0].Text), results[0].IsError)
	}
	if got := lastToolResult(t, fake.requests[1]); got["content"] != summary || got["is_error"] == true {
		t.Fatal("next request did not carry the summary")
	}
	if results[1].IsError || results[1].Text != text || lastToolResult(t, fake.requests[2])["content"] != text {
		t.Fatal("read_original did not return the whole original")
	}
	data, err := os.ReadFile(filepath.Join(runDir, "originals", handle+".txt"))
	if err != nil || string(data) != text {
		t.Fatalf("saved original changed: %v", err)
	}
}

func TestAPIReportsOriginalRefusal(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	t.Setenv("HRN_ORIGINALS_RUN_MAX", "0")
	fake := &fakeAPI{turns: [][]string{toolTurn("output", "mcp__test__output", `{}`), textTurn("done")}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	b := NewAPIBackend()
	b.BaseURL, b.APIKey = srv.URL, "test"
	b.Tools = append(b.Tools, tools.FromMCP("test", shapeMCPOutput(strings.Repeat("x", 40000)))...)
	var infos []string
	res := b.Run(t.Context(), Task{Prompt: "inspect", Dir: t.TempDir(), RunDir: t.TempDir(), Options: Options{ShapeTools: true, Mode: ModeYolo}}, func(e Event) {
		if e.Kind == EventInfo && strings.Contains(e.Text, "original not saved") {
			infos = append(infos, e.Text)
		}
	})
	if res.Status != StatusOK || len(infos) != 1 || !strings.Contains(infos[0], "run cap") {
		t.Fatalf("result=%v infos=%v", res.Status, infos)
	}
}

func TestAPINoToolsOmitsToolSchema(t *testing.T) {
	res, _, fake := runFake(t, [][]string{textTurn("ok")}, Task{Prompt: "answer", NoTools: true, Dir: t.TempDir(),
		Options: Options{NoInstructions: true, ShapeTools: true}})
	if res.Status != StatusOK || len(fake.requests) != 1 {
		t.Fatalf("result=%+v requests=%d", res, len(fake.requests))
	}
	if got, present := fake.requests[0]["tools"]; present {
		t.Fatalf("no_tools request carries tools: %v", got)
	}
}

func TestAPIThinkingSettingsStayWithinTheEndpointContract(t *testing.T) {
	for _, base := range []string{"http://127.0.0.1", "http://localhost", "http://[::1]", "https://api.anthropic.com", "http://example.com", "https://localhost", "http://127.0.0.1.evil", "http://user@localhost", "http://localhost?x=y", "http://localhost#fragment"} {
		for _, off := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/off=%v", base, off), func(t *testing.T) {
				fake := &fakeAPI{turns: [][]string{textTurn("ok")}}
				srv := httptest.NewServer(fake)
				defer srv.Close()
				target, err := url.Parse(srv.URL)
				if err != nil {
					t.Fatal(err)
				}
				b := NewAPIBackend()
				b.BaseURL, b.APIKey = base, "test"
				b.HTTPClient = &http.Client{Transport: thinkingTransport(func(r *http.Request) (*http.Response, error) {
					r.URL.Scheme, r.URL.Host, r.URL.User = target.Scheme, target.Host, nil
					return srv.Client().Transport.RoundTrip(r)
				})}
				task := Task{Prompt: "answer", Dir: t.TempDir(), Options: Options{NoInstructions: true}}
				if err := json.Unmarshal(fmt.Appendf(nil, `{"no_thinking":%v}`, off), &task); err != nil {
					t.Fatal(err)
				}
				res := b.Run(t.Context(), task, func(Event) {})
				if res.Status != StatusOK || len(fake.requests) != 1 {
					t.Fatalf("result=%+v requests=%d", res, len(fake.requests))
				}
				req := fake.requests[0]
				thinking, present := req["thinking"]
				if off && present {
					t.Errorf("thinking present: %v", thinking)
				} else if !off {
					data, _ := json.Marshal(thinking)
					if string(data) != `{"display":"summarized","type":"adaptive"}` {
						t.Errorf("default thinking changed: %s", data)
					}
				}
				kwargs, present := req["chat_template_kwargs"]
				local := base == "http://127.0.0.1" || base == "http://localhost" || base == "http://[::1]"
				if off && local {
					data, _ := json.Marshal(kwargs)
					if string(data) != `{"enable_thinking":false}` {
						t.Errorf("local thinking override: %s", data)
					}
				} else if present {
					t.Errorf("unexpected template kwargs: %v", kwargs)
				}
			})
		}
	}
}

type thinkingTransport func(*http.Request) (*http.Response, error)

func (f thinkingTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAPIShapingToolSchemaIsOptIn(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		for _, mode := range []Mode{ModeYolo, ModeReadOnly} {
			_, _, fake := runFake(t, [][]string{textTurn("ok")}, Task{Prompt: "look", Dir: t.TempDir(),
				Options: Options{Mode: mode, ShapeTools: enabled}})
			var names []string
			for _, tool := range fake.requests[0]["tools"].([]any) {
				names = append(names, tool.(map[string]any)["name"].(string))
			}
			want := []string{"read_file", "list_files", "grep"}
			if mode != ModeReadOnly {
				want = append(want, "write_file", "edit_file", "run_command")
			}
			if enabled {
				want = append(want, "read_original")
			}
			if !slices.Equal(names, want) {
				t.Errorf("shape=%v mode=%s tools=%v want=%v", enabled, mode, names, want)
			}
		}
	}
}

// fakeAPI replays scripted SSE turns and records each request body and headers.
// A turn of nil answers 529 overloaded without consuming a scripted turn.
type fakeAPI struct {
	mu       sync.Mutex
	turns    [][]string
	requests []map[string]any
	bodies   [][]byte
	headers  []http.Header
	served   int
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var req map[string]any
	_ = json.Unmarshal(body, &req)
	f.mu.Lock()
	i := f.served
	f.served++
	f.requests = append(f.requests, req)
	f.bodies = append(f.bodies, body)
	f.headers = append(f.headers, r.Header.Clone())
	f.mu.Unlock()
	if i < len(f.turns) && f.turns[i] == nil {
		w.Header().Set("retry-after", "0.01")
		http.Error(w, `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`, 529)
		return
	}
	if i >= len(f.turns) {
		http.Error(w, `{"type":"error","error":{"type":"invalid_request_error","message":"no more turns"}}`, 400)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, ev := range f.turns[i] {
		var typ struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(ev), &typ)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", typ.Type, ev)
	}
}

func messageStart(id string) string {
	return `{"type":"message_start","message":{"id":"` + id + `","type":"message","role":"assistant","model":"claude-opus-5","content":[],"stop_reason":null,"usage":{"input_tokens":100,"output_tokens":1}}}`
}

func messageEnd(stop string) []string {
	return []string{
		`{"type":"message_delta","delta":{"stop_reason":"` + stop + `","stop_sequence":null,"stop_details":null},"usage":{"output_tokens":20}}`,
		`{"type":"message_stop"}`,
	}
}

func toolTurn(id, name, input string) []string {
	enc, _ := json.Marshal(input)
	return append([]string{
		messageStart("msg_" + id),
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"` + id + `","name":"` + name + `","input":{}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":` + string(enc) + `}}`,
		`{"type":"content_block_stop","index":0}`,
	}, messageEnd("tool_use")...)
}

func textTurn(text string) []string {
	enc, _ := json.Marshal(text)
	return append([]string{
		messageStart("msg_final"),
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":` + string(enc) + `}}`,
		`{"type":"content_block_stop","index":0}`,
	}, messageEnd("end_turn")...)
}

func runFake(t *testing.T, turns [][]string, task Task) (Result, []Event, *fakeAPI) {
	t.Helper()
	fake := &fakeAPI{turns: turns}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)

	b := NewAPIBackend()
	b.BaseURL, b.APIKey = srv.URL, "test"
	var events []Event
	var mu sync.Mutex
	res := b.Run(context.Background(), task, func(e Event) {
		mu.Lock()
		defer mu.Unlock()
		if !e.Partial {
			events = append(events, e)
		}
	})
	return res, events, fake
}

func TestAContinuedRunSendsSavedNumbersBackAsTheyWereReceived(t *testing.T) {
	const input = `{"id":9007199254740993,"size":1e400}`
	var saved Conversation
	if err := kernel.UnmarshalExact([]byte(`{"model":"claude-opus-5","messages":[`+
		`{"role":"user","content":[{"type":"text","text":"go"}]},`+
		`{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"effect","input":`+input+`}]},`+
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]},`+
		`{"role":"assistant","content":[{"type":"text","text":"done"}]}]}`), &saved); err != nil {
		t.Fatal(err)
	}
	res, _, fake := runFake(t, [][]string{textTurn("again")}, Task{Prompt: "more", Dir: t.TempDir(), Resume: &saved})
	if res.Status != StatusOK || len(fake.bodies) != 1 {
		t.Fatalf("continued run = %+v after %d requests", res, len(fake.bodies))
	}
	if body := string(fake.bodies[0]); !strings.Contains(body, `"input":`+input) {
		t.Errorf("the saved input changed on the way back: %s", body)
	}
}

// lastToolResult pulls the tool_result block out of the final request.
func lastToolResult(t *testing.T, req map[string]any) map[string]any {
	t.Helper()
	msgs := req["messages"].([]any)
	last := msgs[len(msgs)-1].(map[string]any)
	block := last["content"].([]any)[0].(map[string]any)
	if block["type"] != "tool_result" {
		t.Fatalf("expected tool_result, got %v", block)
	}
	return block
}

func TestAPILoopRunsToolsAndFinishes(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("secret-value\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, events, fake := runFake(t, [][]string{
		toolTurn("toolu_1", "read_file", `{"path":"hello.txt"}`),
		textTurn("The file says secret-value."),
	}, Task{Prompt: "what is in hello.txt?", Dir: dir, Options: Options{Mode: ModeAsk}})

	if res.Status != StatusOK || res.Final != "The file says secret-value." || res.Turns != 2 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.InputTokens != 200 || res.OutputTokens != 40 {
		t.Errorf("usage not accumulated: in=%d out=%d", res.InputTokens, res.OutputTokens)
	}

	block := lastToolResult(t, fake.requests[1])
	if block["tool_use_id"] != "toolu_1" || !strings.Contains(fmt.Sprint(block["content"]), "secret-value") {
		t.Errorf("tool_result not sent back correctly: %v", block)
	}

	// First request must carry the harness defaults.
	first := fake.requests[0]
	if first["model"] != "claude-opus-5" || first["fallbacks"] != "default" {
		t.Errorf("model/fallbacks not set: model=%v fallbacks=%v", first["model"], first["fallbacks"])
	}
	if th, _ := first["thinking"].(map[string]any); th["type"] != "adaptive" {
		t.Errorf("thinking not adaptive: %v", first["thinking"])
	}

	var kinds []EventKind
	for _, e := range events {
		kinds = append(kinds, e.Kind)
	}
	// Each request's usage follows its response; the text streams first.
	want := []EventKind{EventUsage, EventToolCall, EventToolResult, EventText, EventUsage}
	if fmt.Sprint(kinds) != fmt.Sprint(want) {
		t.Errorf("events = %v, want %v", kinds, want)
	}
}

func TestAPILoopDeniesWritesWithoutApproval(t *testing.T) {
	dir := t.TempDir()
	res, _, fake := runFake(t, [][]string{
		toolTurn("toolu_w", "write_file", `{"path":"x.txt","content":"hi"}`),
		textTurn("I was not allowed to write."),
	}, Task{Prompt: "write x.txt", Dir: dir, Options: Options{Mode: ModeAsk}})

	if res.Status != StatusOK {
		t.Fatalf("unexpected result: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(dir, "x.txt")); err == nil {
		t.Fatal("file was written despite no approval")
	}
	if block := lastToolResult(t, fake.requests[1]); block["is_error"] != true {
		t.Errorf("denied call should be an error result: %v", block)
	}
}

func TestAPILoopGuardsCommands(t *testing.T) {
	dir := t.TempDir()
	_, _, fake := runFake(t, [][]string{
		toolTurn("toolu_g", "run_command", `{"command":"sudo rm -rf /"}`),
		textTurn("I was blocked."),
	}, Task{Prompt: "clean up", Dir: dir, Options: Options{Mode: ModeYolo}})
	block := lastToolResult(t, fake.requests[1])
	if block["is_error"] != true || !strings.Contains(fmt.Sprint(block["content"]), "hrn guard (sudo)") {
		t.Errorf("a guarded command should come back as an error result: %v", block)
	}

	// With the operator's consent the same line reaches the shell.
	_, _, fake = runFake(t, [][]string{
		toolTurn("toolu_a", "run_command", `{"command":"echo \"git push\""}`),
		textTurn("done"),
	}, Task{Prompt: "echo it", Dir: dir, Options: Options{Mode: ModeYolo, AllowDangerous: true}})
	block = lastToolResult(t, fake.requests[1])
	if block["is_error"] == true || !strings.Contains(fmt.Sprint(block["content"]), "git push") {
		t.Errorf("allow_dangerous should let the command run: %v", block)
	}
}

func TestAPILoopSaysWhetherTheGuardIsOn(t *testing.T) {
	for _, tc := range []struct {
		allow bool
		want  string
	}{
		{false, "Command guard: on"},
		{true, "Command guard: off"},
	} {
		_, _, fake := runFake(t, [][]string{textTurn("ok")},
			Task{Prompt: "go", Dir: t.TempDir(), Options: Options{Mode: ModeYolo, AllowDangerous: tc.allow}})
		sys := systemText(t, fake.requests[0])
		if env := sys[len(sys)-1]; !strings.Contains(env, tc.want) {
			t.Errorf("allow_dangerous=%v: environment block is missing %q:\n%s", tc.allow, tc.want, env)
		}
	}
}

func TestAPILoopReadOnlyHidesWriteTools(t *testing.T) {
	_, _, fake := runFake(t, [][]string{textTurn("ok")}, Task{Prompt: "look", Dir: t.TempDir(), Options: Options{Mode: ModeReadOnly}})
	for _, tl := range fake.requests[0]["tools"].([]any) {
		name := tl.(map[string]any)["name"]
		if name == "write_file" || name == "edit_file" || name == "run_command" {
			t.Errorf("readonly run offered %v", name)
		}
	}
}

func TestAPILoopMaxTurns(t *testing.T) {
	dir := t.TempDir()
	loop := toolTurn("toolu_l", "list_files", `{}`)
	res, _, _ := runFake(t, [][]string{loop, loop, loop}, Task{Prompt: "loop", Dir: dir, Options: Options{Mode: ModeAsk, MaxTurns: 2}})
	if res.Status != StatusMaxTurns {
		t.Fatalf("status = %s, want max_turns", res.Status)
	}
}

func TestAPIRetriesOverloadedThenSucceeds(t *testing.T) {
	res, _, fake := runFake(t, [][]string{nil, textTurn("done")}, Task{Prompt: "hi", Dir: t.TempDir(), Options: Options{Mode: ModeAsk}})
	if res.Status != StatusOK || res.Final != "done" || len(fake.requests) != 2 {
		t.Fatalf("status=%s final=%q requests=%d err=%s", res.Status, res.Final, len(fake.requests), res.Error)
	}
	h := fake.headers[0]
	if h.Get("x-api-key") != "test" || h.Get("anthropic-version") != apiVersion || !strings.Contains(h.Get("anthropic-beta"), betaFallback) {
		t.Errorf("headers wrong: %v", h)
	}
}

func TestAPIEchoesThinkingSignature(t *testing.T) {
	dir := t.TempDir()
	turn := append([]string{
		messageStart("msg_th"),
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"plan"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig123"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_t","name":"list_files","input":{}}}`,
		`{"type":"content_block_stop","index":1}`,
	}, messageEnd("tool_use")...)
	_, _, fake := runFake(t, [][]string{turn, textTurn("ok")}, Task{Prompt: "go", Dir: dir, Options: Options{Mode: ModeAsk}})

	msgs := fake.requests[1]["messages"].([]any)
	assistant := msgs[1].(map[string]any)["content"].([]any)
	th := assistant[0].(map[string]any)
	tu := assistant[1].(map[string]any)
	if th["thinking"] != "plan" || th["signature"] != "sig123" {
		t.Errorf("thinking block not echoed intact: %v", th)
	}
	if in, ok := tu["input"].(map[string]any); !ok || len(in) != 0 {
		t.Errorf("empty tool input should echo as {}: %v", tu["input"])
	}
}

func TestAPIRejectsInvalidToolJSON(t *testing.T) {
	_, _, fake := runFake(t, [][]string{
		append([]string{
			messageStart("msg_bad"),
			`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_bad","name":"read_file","input":{}}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"path\": \"a"}}`,
			`{"type":"content_block_stop","index":0}`,
		}, messageEnd("tool_use")...),
		textTurn("ok"),
	}, Task{Prompt: "go", Dir: t.TempDir(), Options: Options{Mode: ModeAsk}})
	block := lastToolResult(t, fake.requests[1])
	if block["is_error"] != true || !strings.Contains(fmt.Sprint(block["content"]), "not valid JSON") {
		t.Errorf("invalid input should be reported: %v", block)
	}
}

// systemText returns the text of each system block of a request.
func systemText(t *testing.T, req map[string]any) []string {
	t.Helper()
	var out []string
	for _, b := range req["system"].([]any) {
		out = append(out, b.(map[string]any)["text"].(string))
	}
	return out
}

func TestAPILoopSendsProjectInstructions(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "CLAUDE.md", "Always run gofmt before finishing.")
	writeFile(t, dir, "AGENTS.md", "Prefer table-driven tests.")

	_, events, fake := runFake(t, [][]string{textTurn("ok")}, Task{Prompt: "go", Dir: dir, Options: Options{Mode: ModeAsk}})
	sys := systemText(t, fake.requests[0])
	if len(sys) != 3 {
		t.Fatalf("want system = [prompt, instructions, env], got %d blocks", len(sys))
	}
	if !strings.Contains(sys[1], "## AGENTS.md") || !strings.Contains(sys[1], "Prefer table-driven tests.") ||
		!strings.Contains(sys[1], "## CLAUDE.md") || !strings.Contains(sys[1], "Always run gofmt before finishing.") {
		t.Errorf("instructions block = %q", sys[1])
	}
	if strings.Index(sys[1], "AGENTS.md") > strings.Index(sys[1], "CLAUDE.md") {
		t.Error("files must appear in a fixed order")
	}
	// The cache breakpoint stays on the last block, so tools, prompt and
	// instructions are one cached prefix.
	blocks := fake.requests[0]["system"].([]any)
	if _, cached := blocks[1].(map[string]any)["cache_control"]; cached {
		t.Error("the instructions block must not carry the breakpoint")
	}
	if _, cached := blocks[2].(map[string]any)["cache_control"]; !cached {
		t.Error("the env block keeps the breakpoint")
	}

	var infos []string
	for _, e := range events {
		if e.Kind == EventInfo {
			infos = append(infos, e.Text)
		}
	}
	if len(infos) != 1 || !strings.HasPrefix(infos[0], "instructions: AGENTS.md, CLAUDE.md (") {
		t.Errorf("info events = %v", infos)
	}
}

func TestAPIReportsCompactWindowAsNotEnforced(t *testing.T) {
	_, events, _ := runFake(t, [][]string{textTurn("ok")}, Task{Prompt: "go", Dir: t.TempDir(),
		Options: Options{Mode: ModeAsk, NoInstructions: true, CompactWindow: "auto"}})
	var infos []string
	for _, e := range events {
		if e.Kind == EventInfo {
			infos = append(infos, e.Text)
		}
	}
	if !slices.Contains(infos, "compact_window: not enforced by the api backend") {
		t.Errorf("info events = %v", infos)
	}
}

func TestAPIReportsNoSkillsAsNotEnforced(t *testing.T) {
	_, events, _ := runFake(t, [][]string{textTurn("ok")}, Task{Prompt: "go", Dir: t.TempDir(),
		Options: Options{Mode: ModeAsk, NoInstructions: true, NoSkills: true}})
	var infos []string
	for _, e := range events {
		if e.Kind == EventInfo {
			infos = append(infos, e.Text)
		}
	}
	if !slices.Contains(infos, "no_skills: not enforced by the api backend") {
		t.Errorf("info events = %v", infos)
	}
}

func TestAPISaysItDoesNotApplyEgress(t *testing.T) {
	_, events, _ := runFake(t, [][]string{textTurn("ok")}, Task{Prompt: "go", Dir: t.TempDir(),
		Options: Options{Mode: ModeAsk, NoInstructions: true, Egress: []string{"example.com"}}})
	var infos []string
	for _, e := range events {
		if e.Kind == EventInfo {
			infos = append(infos, e.Text)
		}
	}
	if !slices.Contains(infos, "egress: not applied by the api backend; run_command children are not proxied") {
		t.Errorf("info events = %v", infos)
	}
}

func TestAPILoopWithoutProjectInstructions(t *testing.T) {
	dir := t.TempDir()
	_, _, fake := runFake(t, [][]string{textTurn("ok")}, Task{Prompt: "go", Dir: dir, Options: Options{Mode: ModeAsk}})
	if sys := systemText(t, fake.requests[0]); len(sys) != 2 {
		t.Errorf("no instruction file: want 2 system blocks, got %d", len(sys))
	}

	writeFile(t, dir, "CLAUDE.md", "Always run gofmt.")
	_, events, fake := runFake(t, [][]string{textTurn("ok")}, Task{Prompt: "go", Dir: dir, Options: Options{Mode: ModeAsk, NoInstructions: true}})
	if sys := systemText(t, fake.requests[0]); len(sys) != 2 {
		t.Errorf("NoInstructions: want 2 system blocks, got %d", len(sys))
	}
	for _, e := range events {
		if e.Kind == EventInfo && strings.HasPrefix(e.Text, "instructions:") {
			t.Error("NoInstructions must not announce instructions")
		}
	}
}

func TestAPILoopAppendsTheSystemPromptBeforeTheCachedEnvBlock(t *testing.T) {
	_, _, fake := runFake(t, [][]string{textTurn("ok")}, Task{Prompt: "go", Dir: t.TempDir(),
		Options: Options{Mode: ModeAsk, NoInstructions: true, AppendSystemPrompt: "Run the tests before you answer."}})
	sys := systemText(t, fake.requests[0])
	if len(sys) != 3 || sys[1] != "Run the tests before you answer." {
		t.Fatalf("system = %q, want the text as its own block after the harness prompt", sys)
	}
	blocks := fake.requests[0]["system"].([]any)
	if _, cached := blocks[2].(map[string]any)["cache_control"]; !cached {
		t.Error("the env block after it keeps the breakpoint, so the added text is cached too")
	}
}

func TestAPILoopReportsUnreadableInstructions(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "CLAUDE.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	res, events, fake := runFake(t, [][]string{textTurn("ok")}, Task{Prompt: "go", Dir: dir, Options: Options{Mode: ModeAsk}})
	if res.Status != StatusOK {
		t.Fatalf("an unreadable instruction file must not fail the run: %+v", res)
	}
	if sys := systemText(t, fake.requests[0]); len(sys) != 2 {
		t.Errorf("want 2 system blocks, got %d", len(sys))
	}
	var errs int
	for _, e := range events {
		if e.Kind == EventError && strings.Contains(e.Text, "project instructions") {
			errs++
		}
	}
	if errs != 1 {
		t.Errorf("the failure should be reported once, got %d error events", errs)
	}
}

func TestAPIStopsOnTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
	}))
	t.Cleanup(srv.Close)
	b := NewAPIBackend()
	b.BaseURL, b.APIKey, b.MaxRetries = srv.URL, "test", 0

	started := time.Now()
	res := b.Run(context.Background(), Task{Prompt: "go", Dir: t.TempDir(), Options: Options{Mode: ModeAsk, Timeout: Duration(200 * time.Millisecond)}}, func(Event) {})
	if res.Status != StatusTimeout {
		t.Fatalf("status = %s, want timeout (error %q)", res.Status, res.Error)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Errorf("took %s; the deadline should have cut it short", elapsed)
	}
}

func TestAPIStopsOnCostBudget(t *testing.T) {
	// One turn costs more than the limit, so the second turn never starts.
	res, _, fake := runFake(t, [][]string{
		toolTurn("toolu_1", "list_files", `{}`),
		textTurn("never reached"),
	}, Task{Prompt: "go", Dir: t.TempDir(), Options: Options{Mode: ModeAsk, MaxCostUSD: 0.0001}})
	if res.Status != StatusBudget {
		t.Fatalf("status = %s, want budget (error %q)", res.Status, res.Error)
	}
	if !strings.Contains(res.Error, "$0.0001") || !strings.Contains(res.Error, "turn 1") {
		t.Errorf("error should name the limit and the turn: %q", res.Error)
	}
	if len(fake.requests) != 1 {
		t.Errorf("requests = %d, want 1: the run stops before spending more", len(fake.requests))
	}
	if res.CostUSD == 0 {
		t.Error("the cost so far should still be reported")
	}
}

func TestAPIAppliesBackendCostCeiling(t *testing.T) {
	for _, tc := range []struct {
		name               string
		ceiling, taskLimit float64
		want               string
	}{
		{"task above ceiling", 0.0002, 1, "$0.0002"},
		{"task below ceiling", 1, 0.0001, "$0.0001"},
		{"task unset", 0.0002, 0, "$0.0002"},
		{"ceiling unset", 0, 0.0001, "$0.0001"},
		{"both unset", 0, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeAPI{turns: [][]string{toolTurn("toolu_1", "list_files", `{}`), textTurn("finished")}}
			srv := httptest.NewServer(fake)
			t.Cleanup(srv.Close)
			b := NewAPIBackend()
			b.BaseURL, b.APIKey, b.CostCeilingUSD = srv.URL, "test", tc.ceiling
			res := b.Run(t.Context(), Task{Prompt: "go", Dir: t.TempDir(), Options: Options{Mode: ModeAsk, MaxCostUSD: tc.taskLimit}}, func(Event) {})
			if tc.want == "" {
				if res.Status != StatusOK || len(fake.requests) != 2 {
					t.Fatalf("result: %+v, requests: %d", res, len(fake.requests))
				}
				return
			}
			if res.Status != StatusBudget || len(fake.requests) != 1 || !strings.Contains(res.Error, "reached the "+tc.want+" limit after turn 1") {
				t.Errorf("result: %+v, requests: %d; want budget at %s after one turn", res, len(fake.requests), tc.want)
			}
		})
	}
}

func TestAPISendsTaskBudgetWithEffort(t *testing.T) {
	_, _, fake := runFake(t, [][]string{textTurn("ok")},
		Task{Prompt: "go", Dir: t.TempDir(), Options: Options{Mode: ModeAsk, Effort: "high", TaskBudget: 64000}})
	out, ok := fake.requests[0]["output_config"].(map[string]any)
	if !ok {
		t.Fatalf("no output_config: %v", fake.requests[0])
	}
	if out["effort"] != "high" {
		t.Errorf("task_budget must not overwrite effort: %v", out)
	}
	tb, ok := out["task_budget"].(map[string]any)
	if !ok || tb["type"] != "tokens" || tb["total"] != float64(64000) {
		t.Fatalf("task_budget = %v", out["task_budget"])
	}
	if _, present := tb["remaining"]; present {
		t.Error("remaining must stay unset: hrn resends the whole history, so the server tracks the countdown")
	}
	if h := fake.headers[0].Get("anthropic-beta"); !strings.Contains(h, betaTaskBudget) {
		t.Errorf("anthropic-beta = %q, want it to carry %s", h, betaTaskBudget)
	}

	_, _, fake = runFake(t, [][]string{textTurn("ok")}, Task{Prompt: "go", Dir: t.TempDir(), Options: Options{Mode: ModeAsk}})
	if _, present := fake.requests[0]["output_config"]; present {
		t.Errorf("no budget and no effort should mean no output_config: %v", fake.requests[0]["output_config"])
	}
	if h := fake.headers[0].Get("anthropic-beta"); strings.Contains(h, betaTaskBudget) {
		t.Errorf("anthropic-beta = %q, want no task budget beta", h)
	}
}

func TestValidateLimits(t *testing.T) {
	if err := ValidateLimits(0, 0, 0); err != nil {
		t.Errorf("unset is fine: %v", err)
	}
	if err := ValidateLimits(time.Minute, 2.5, 20000); err != nil {
		t.Errorf("the minimum budget and positive limits are allowed: %v", err)
	}
	for _, tc := range []struct {
		name       string
		timeout    time.Duration
		maxCost    float64
		taskBudget int
		want       string
	}{
		{"small budget", 0, 0, 100, "20000"},
		{"negative timeout", -time.Minute, 0, 0, "negative"},
		{"negative cost", 0, -1, 0, "negative"},
	} {
		err := ValidateLimits(tc.timeout, tc.maxCost, tc.taskBudget)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to mention %q", tc.name, err, tc.want)
		}
	}
}

func TestAPISaysWhenCostCannotBeEnforced(t *testing.T) {
	const unknown = "claude-not-in-the-price-table"
	for _, tc := range []struct {
		name, model string
		ceiling     float64
		status      Status
		requests    int
		wantError   string
		wantInfo    string
	}{
		{"task limit", unknown, 0, StatusOK, 1, "", "max_cost cannot be enforced: no price known for " + unknown},
		{"backend ceiling", unknown, 1, StatusError, 0, "cost ceiling cannot be enforced: no price known for " + unknown, ""},
		{"priced model", "claude-opus-5", 0, StatusOK, 1, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeAPI{turns: [][]string{textTurn("finished")}}
			srv := httptest.NewServer(fake)
			t.Cleanup(srv.Close)
			b := NewAPIBackend()
			b.BaseURL, b.APIKey, b.CostCeilingUSD = srv.URL, "test", tc.ceiling
			var infos []string
			res := b.Run(t.Context(), Task{Prompt: "go", Dir: t.TempDir(), Options: Options{Mode: ModeAsk, Model: tc.model, MaxCostUSD: 1}}, func(e Event) {
				if e.Kind == EventInfo && strings.Contains(e.Text, "cannot be enforced") {
					infos = append(infos, e.Text)
				}
			})
			if res.Status != tc.status || res.Error != tc.wantError || len(fake.requests) != tc.requests || res.StartRefusal != (tc.wantError != "") {
				t.Errorf("result: %+v, requests: %d", res, len(fake.requests))
			}
			if strings.Join(infos, "\n") != tc.wantInfo {
				t.Errorf("info events = %v, want %q", infos, tc.wantInfo)
			}
		})
	}
}

func TestAPIMasksOnlyOutgoingResultsAndResumesTheSameRequestPrefix(t *testing.T) {
	for _, keep := range []int{0, 2} {
		t.Run(fmt.Sprintf("keep=%d", keep), func(t *testing.T) {
			var turns [][]string
			for i := range 6 {
				name := "inspect"
				if i%2 != 0 {
					name = "plain"
				}
				turns = append(turns, toolTurn(fmt.Sprintf("call-%d", i), name, fmt.Sprintf(`{"index":%d}`, i)))
			}
			fake := &fakeAPI{turns: append(turns, textTurn("done"))}
			srv := httptest.NewServer(fake)
			defer srv.Close()
			b := NewAPIBackend()
			b.BaseURL, b.APIKey = srv.URL, "test"
			body := strings.Repeat("full result\n", 50)
			run := func(context.Context, *tools.Workspace, json.RawMessage) (string, error) { return body, nil }
			b.Tools = []tools.Tool{
				{Name: "inspect", Effect: tools.EffectRead, Run: run, Summary: func(input json.RawMessage) string { return "inspect " + string(input) }},
				{Name: "plain", Effect: tools.EffectRead, Run: run},
			}
			task := Task{Prompt: "inspect", Dir: t.TempDir(), RunDir: t.TempDir(), Options: Options{Mode: ModeAsk, MaskToolResults: keep}}
			var events []Event
			res := b.Run(t.Context(), task, func(e Event) { events = append(events, e) })
			if res.Status != StatusOK || len(fake.requests) != 7 {
				t.Fatalf("result=%+v requests=%d", res, len(fake.requests))
			}
			for i, req := range fake.requests {
				_, clearing := req["context_management"]
				beta := strings.Contains(fake.headers[i].Get("anthropic-beta"), betaContextEdits)
				if clearing != (keep == 0) || beta != clearing {
					t.Fatalf("request %d clearing=%v beta=%v", i, clearing, beta)
				}
				msgs := capturedMessages(t, req)
				wantMasked := 0
				if keep > 0 {
					wantMasked = []int{0, 0, 0, 0, 2, 2, 4}[i]
				}
				uses, results, masked := map[string]bool{}, map[string]bool{}, 0
				for _, msg := range msgs {
					for _, bl := range msg.Content {
						switch bl["type"] {
						case "tool_use":
							uses[str(bl["id"])] = true
						case "tool_result":
							id := str(bl["tool_use_id"])
							results[id] = true
							if strings.HasPrefix(str(bl["content"]), "[masked by hrn:") {
								masked++
								var index int
								if _, err := fmt.Sscanf(id, "call-%d", &index); err != nil {
									t.Fatal(err)
								}
								summary := "plain"
								if index%2 == 0 {
									summary = fmt.Sprintf(`inspect {"index":%d}`, index)
								}
								want := fmt.Sprintf("[masked by hrn: %s, %d bytes; run the tool again to see it]", summary, len(body))
								if bl["content"] != want {
									t.Fatalf("note=%q want=%q", bl["content"], want)
								}
							} else if bl["content"] != body {
								t.Fatal("whole result changed")
							}
						}
					}
				}
				if masked != wantMasked || len(results) != i || !reflect.DeepEqual(uses, results) {
					t.Fatalf("request=%d masked=%d want=%d uses=%v results=%v", i, masked, wantMasked, uses, results)
				}
			}
			infoCount, resultCount := 0, 0
			for _, e := range events {
				if e.Kind == EventInfo && strings.HasPrefix(e.Text, "mask_tool_results:") {
					infoCount++
					if e.Text != "mask_tool_results: the newest 2 tool results stay whole; older ones are masked in the request" {
						t.Fatalf("info = %q", e.Text)
					}
				}
				if e.Kind == EventToolResult {
					resultCount++
					if e.Text != body {
						t.Fatal("event result changed")
					}
				}
			}
			if (keep > 0 && infoCount != 1) || (keep == 0 && infoCount != 0) || resultCount != 6 {
				t.Fatalf("info=%d results=%d", infoCount, resultCount)
			}
			data, err := os.ReadFile(filepath.Join(task.RunDir, "messages.json"))
			if err != nil {
				t.Fatal(err)
			}
			var conv Conversation
			if err := json.Unmarshal(data, &conv); err != nil {
				t.Fatal(err)
			}
			stored := 0
			for _, msg := range conv.Messages {
				for _, bl := range msg.Content {
					if bl["type"] == "tool_result" {
						stored++
						if bl["content"] != body {
							t.Fatal("stored result changed")
						}
					}
				}
			}
			if stored != 6 {
				t.Fatalf("stored %d results", stored)
			}
			task.Resume, task.Prompt = &conv, "continue"
			fake.turns = append(fake.turns, textTurn("resumed"))
			res = b.Run(t.Context(), task, func(Event) {})
			if res.Status != StatusOK {
				t.Fatalf("resume: %+v", res)
			}
			before := capturedMessages(t, fake.requests[6])
			after := capturedMessages(t, fake.requests[7])
			if len(after) < len(before) || !reflect.DeepEqual(before, after[:len(before)]) {
				t.Fatal("resumed request prefix changed")
			}
		})
	}
}

func TestAPIMaskingWithContextEditsDisabledStillEmitsOneInfoEvent(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "result.txt"), []byte(strings.Repeat("x", 300)), 0o600); err != nil {
		t.Fatal(err)
	}
	var turns [][]string
	for i := range 4 {
		turns = append(turns, toolTurn(fmt.Sprintf("call-%d", i), "read_file", `{"path":"result.txt"}`))
	}
	res, events, fake := runFake(t, append(turns, textTurn("done")), Task{Prompt: "inspect", Dir: dir,
		Options: Options{MaskToolResults: 2, NoContextEdits: true}})
	if res.Status != StatusOK || len(fake.requests) != 5 {
		t.Fatalf("result=%+v requests=%d", res, len(fake.requests))
	}
	for i, req := range fake.requests {
		if _, present := req["context_management"]; present || strings.Contains(fake.headers[i].Get("anthropic-beta"), betaContextEdits) {
			t.Fatalf("request %d carries server clearing", i)
		}
	}
	if got := capturedMessages(t, fake.requests[4])[2].Content[0]["content"].(string); !strings.HasPrefix(got, "[masked by hrn:") {
		t.Fatalf("old result was not masked: %q", got)
	}
	infos := 0
	for _, e := range events {
		if e.Kind == EventInfo && e.Text == "mask_tool_results: the newest 2 tool results stay whole; older ones are masked in the request" {
			infos++
		}
	}
	if infos != 1 {
		t.Fatalf("masking info events=%d, want 1", infos)
	}
}

func TestAPIDurableRecoverySendsTheSameMaskedMessagesAsAnUninterruptedRun(t *testing.T) {
	store := &checkpointStore{}
	b, task, fake, _ := durableFixture(t, store)
	b.Tools[0].Run = func(context.Context, *tools.Workspace, json.RawMessage) (string, error) {
		return strings.Repeat("x", 300), nil
	}
	fake.turns = nil
	for i := range 6 {
		fake.turns = append(fake.turns, toolTurn(fmt.Sprintf("call-%d", i), "effect", `{}`))
	}
	fake.turns = append(fake.turns, textTurn("done"))
	task.MaskToolResults, task.MaxTurns = 2, 7
	if res := b.Run(t.Context(), task, func(Event) {}); res.Status != StatusOK {
		t.Fatalf("uninterrupted run: %+v", res)
	}
	for _, nextTurn := range []int{5, 7} {
		t.Run(fmt.Sprintf("next-turn-%d", nextTurn), func(t *testing.T) {
			checkpointIndex := -1
			for i, cp := range store.records {
				if cp.Boundary == "turn_complete" && cp.NextTurn == nextTurn {
					checkpointIndex = i
					break
				}
			}
			if checkpointIndex < 0 {
				t.Fatal("mid-run checkpoint was not saved")
			}
			cp := store.records[checkpointIndex]
			recovered := &checkpointStore{records: append([]APICheckpoint(nil), store.records[:checkpointIndex+1]...)}
			task.Durable = &DurableExecution{Resume: &cp, Save: recovered.save}
			requestIndex := len(fake.requests)
			fake.turns = append(fake.turns, textTurn("resumed"))
			if res := b.Run(t.Context(), task, func(Event) {}); res.Status != StatusOK {
				t.Fatalf("recovered run: %+v", res)
			}
			if len(fake.requests) != requestIndex+1 {
				t.Fatalf("recovery sent %d requests, want 1", len(fake.requests)-requestIndex)
			}
			want := capturedMessages(t, fake.requests[nextTurn-1])
			got := capturedMessages(t, fake.requests[requestIndex])
			if !reflect.DeepEqual(got, want) {
				t.Fatal("checkpoint recovery changed the next request's messages")
			}
			masked := 0
			for _, msg := range got {
				for _, bl := range msg.Content {
					if bl["type"] == "tool_result" && strings.HasPrefix(str(bl["content"]), "[masked by hrn:") {
						masked++
					}
				}
			}
			if masked != nextTurn-3 {
				t.Fatalf("masked results=%d, want %d", masked, nextTurn-3)
			}
		})
	}
}

func TestAPIMaskingKeepsDurableCheckpointResultsWhole(t *testing.T) {
	store := &checkpointStore{}
	b, task, fake, _ := durableFixture(t, store)
	body := strings.Repeat("x", 300)
	b.Tools[0].Run = func(context.Context, *tools.Workspace, json.RawMessage) (string, error) { return body, nil }
	fake.turns = nil
	for i := range 4 {
		fake.turns = append(fake.turns, toolTurn(fmt.Sprintf("call-%d", i), "effect", `{}`))
	}
	fake.turns = append(fake.turns, textTurn("done"))
	task.MaskToolResults, task.MaxTurns = 2, 5
	res := b.Run(t.Context(), task, func(Event) {})
	if res.Status != StatusOK || len(store.records) == 0 {
		t.Fatalf("result=%+v checkpoints=%d", res, len(store.records))
	}
	if !strings.HasPrefix(capturedMessages(t, fake.requests[4])[2].Content[0]["content"].(string), "[masked by hrn:") {
		t.Fatal("request was not masked")
	}
	stored := 0
	for _, cp := range store.records {
		var req apiRequest
		if err := json.Unmarshal(cp.Request, &req); err != nil {
			t.Fatal(err)
		}
		for _, msg := range req.Messages {
			for _, bl := range msg.Content {
				if bl["type"] == "tool_result" {
					stored++
					if bl["content"] != body {
						t.Fatalf("checkpoint %s changed history", cp.Boundary)
					}
				}
			}
		}
		for _, bl := range cp.ToolResults {
			if bl["content"] != body {
				t.Fatal("checkpoint tool result changed")
			}
		}
	}
	if stored == 0 {
		t.Fatal("checkpoints held no tool results")
	}
}

func capturedMessages(t *testing.T, req map[string]any) []apiMessage {
	t.Helper()
	data, err := json.Marshal(req["messages"])
	if err != nil {
		t.Fatal(err)
	}
	var msgs []apiMessage
	if err := json.Unmarshal(data, &msgs); err != nil {
		t.Fatal(err)
	}
	return msgs
}

func TestAPISendsContextManagementByDefault(t *testing.T) {
	_, _, fake := runFake(t, [][]string{textTurn("ok")}, Task{Prompt: "go", Dir: t.TempDir(), Options: Options{Mode: ModeAsk}})
	cm, ok := fake.requests[0]["context_management"].(map[string]any)
	if !ok {
		t.Fatalf("no context_management: %v", fake.requests[0])
	}
	edits, ok := cm["edits"].([]any)
	if !ok || len(edits) != 1 {
		t.Fatalf("edits = %v", cm["edits"])
	}
	if edits[0].(map[string]any)["type"] != "clear_tool_uses_20250919" {
		t.Errorf("edit = %v", edits[0])
	}
	// The header is a comma-joined list: the fallback beta must survive.
	h := fake.headers[0].Get("anthropic-beta")
	if !strings.Contains(h, betaContextEdits) || !strings.Contains(h, betaFallback) {
		t.Errorf("anthropic-beta = %q, want both betas", h)
	}

	_, _, fake = runFake(t, [][]string{textTurn("ok")}, Task{Prompt: "go", Dir: t.TempDir(), Options: Options{Mode: ModeAsk, NoContextEdits: true}})
	if _, present := fake.requests[0]["context_management"]; present {
		t.Error("NoContextEdits must drop the field")
	}
	if h := fake.headers[0].Get("anthropic-beta"); strings.Contains(h, betaContextEdits) {
		t.Errorf("anthropic-beta = %q, want no context beta", h)
	}
}

func TestAPIRetriesWithoutContextManagementWhenRefused(t *testing.T) {
	var reqs []map[string]any
	var betas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(body, &req)
		reqs = append(reqs, req)
		betas = append(betas, r.Header.Get("anthropic-beta"))
		if _, sent := req["context_management"]; sent {
			http.Error(w, `{"type":"error","error":{"type":"invalid_request_error","message":"context_management is not supported with this beta"}}`, 400)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, ev := range textTurn("recovered") {
			var typ struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal([]byte(ev), &typ)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", typ.Type, ev)
		}
	}))
	t.Cleanup(srv.Close)

	b := NewAPIBackend()
	b.BaseURL, b.APIKey, b.MaxRetries = srv.URL, "test", 0
	var infos []string
	res := b.Run(context.Background(), Task{Prompt: "go", Dir: t.TempDir(), Options: Options{Mode: ModeAsk}}, func(e Event) {
		if e.Kind == EventInfo {
			infos = append(infos, e.Text)
		}
	})
	if res.Status != StatusOK || res.Final != "recovered" {
		t.Fatalf("the run should survive a refused beta: %+v", res)
	}
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want the refused one and one retry", len(reqs))
	}
	if _, sent := reqs[1]["context_management"]; sent {
		t.Error("the retry must not send the field again")
	}
	if strings.Contains(betas[1], betaContextEdits) {
		t.Errorf("the retry must drop the beta too: %q", betas[1])
	}
	var said bool
	for _, text := range infos {
		if strings.Contains(text, "context management refused") {
			said = true
		}
	}
	if !said {
		t.Errorf("the run should say why: %v", infos)
	}
}

func TestAPISavesAndResumesTheConversation(t *testing.T) {
	dir := t.TempDir()
	runDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("first\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, _, fake := runFake(t, [][]string{
		toolTurn("toolu_1", "read_file", `{"path":"hello.txt"}`),
		textTurn("It says first."),
	}, Task{Prompt: "what is in hello.txt?", Dir: dir, RunDir: runDir, Options: Options{Mode: ModeAsk}})
	if res.Status != StatusOK {
		t.Fatalf("res = %+v", res)
	}

	data, err := os.ReadFile(filepath.Join(runDir, "messages.json"))
	if err != nil {
		t.Fatalf("no saved conversation: %v", err)
	}
	var saved Conversation
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Model != res.Model {
		t.Errorf("model = %q, want %q", saved.Model, res.Model)
	}
	if len(saved.Messages) != 4 {
		t.Fatalf("messages = %d, want user, assistant, user(tool_result), assistant", len(saved.Messages))
	}
	for i, want := range []string{"user", "assistant", "user", "assistant"} {
		if saved.Messages[i].Role != want {
			t.Errorf("message %d role = %q, want %q", i, saved.Messages[i].Role, want)
		}
	}

	// Resuming sends the saved exchange plus the follow-up, in order.
	_, _, fake2 := runFake(t, [][]string{textTurn("Still first.")},
		Task{Prompt: "and now?", Dir: dir, Resume: &saved, Options: Options{Mode: ModeAsk}})
	msgs := fake2.requests[0]["messages"].([]any)
	if len(msgs) != 5 {
		t.Fatalf("resumed request has %d messages, want 5", len(msgs))
	}
	last := msgs[4].(map[string]any)
	if last["role"] != "user" {
		t.Errorf("the follow-up must come last: %v", last)
	}
	if text := fmt.Sprint(last["content"]); !strings.Contains(text, "and now?") {
		t.Errorf("follow-up content = %v", last["content"])
	}
	// The assistant turn goes back exactly as the first run received it.
	before := fake.requests[1]["messages"].([]any)[1]
	if fmt.Sprint(msgs[1]) != fmt.Sprint(before) {
		t.Errorf("assistant turn changed on resume:\n got %v\nwant %v", msgs[1], before)
	}
}

func TestAPIDoesNotSaveADanglingToolCall(t *testing.T) {
	runDir := t.TempDir()
	// The turn asks for a tool and then hits max_tokens, so its calls are
	// never answered; resuming from that would be rejected by the API.
	turn := append([]string{
		messageStart("msg_trunc"),
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_x","name":"list_files","input":{}}}`,
		`{"type":"content_block_stop","index":0}`,
	}, messageEnd("max_tokens")...)
	res, _, _ := runFake(t, [][]string{turn}, Task{Prompt: "go", Dir: t.TempDir(), RunDir: runDir, Options: Options{Mode: ModeAsk}})
	if res.Status != StatusError {
		t.Fatalf("res = %+v", res)
	}
	data, err := os.ReadFile(filepath.Join(runDir, "messages.json"))
	if err != nil {
		t.Fatalf("a failed run should still save what can be resumed: %v", err)
	}
	var saved Conversation
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Messages) != 1 || saved.Messages[0].Role != "user" {
		t.Fatalf("the unanswered assistant turn must be dropped: %+v", saved.Messages)
	}
}

func TestAPISavesNothingWhenTheRunNeverStarted(t *testing.T) {
	runDir := t.TempDir()
	b := NewAPIBackend()
	b.APIKey, b.MaxRetries = "test", 0
	// The workspace is a file, so the run fails before it builds a request.
	notADir := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(notADir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := b.Run(context.Background(), Task{Prompt: "go", Dir: notADir, RunDir: runDir, Options: Options{Mode: ModeAsk}}, func(Event) {})
	if res.Status != StatusError {
		t.Fatalf("res = %+v", res)
	}
	if _, err := os.Stat(filepath.Join(runDir, "messages.json")); err == nil {
		t.Fatal("a run with no conversation must not leave one behind: continuing it would start from nothing")
	}
}

func TestAPICopiesChildEnvironmentToWorkspace(t *testing.T) {
	fake := &fakeAPI{turns: [][]string{toolTurn("env", "test_env", `{}`), textTurn("done")}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	b := NewAPIBackend()
	b.BaseURL, b.APIKey = srv.URL, "test"
	var seen []string
	b.Tools = append(b.Tools, tools.Tool{Name: "test_env", Effect: tools.EffectRead, Run: func(_ context.Context, ws *tools.Workspace, _ json.RawMessage) (string, error) {
		seen = ws.ChildEnv
		return "ok", nil
	}})
	res := b.Run(t.Context(), Task{Prompt: "inspect", Dir: t.TempDir(), ChildEnv: []string{"TMP=child-temp"}, Options: Options{Mode: ModeYolo}}, func(Event) {})
	if res.Status != StatusOK || !slices.Equal(seen, []string{"TMP=child-temp"}) {
		t.Fatalf("status=%s env=%v error=%s", res.Status, seen, res.Error)
	}
}
