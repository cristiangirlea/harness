package agent

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

const verdictShape = `{"type":"object","required":["verdict"],"properties":{"verdict":{"enum":["yes","no"]},"lines":{"type":"array","items":{"type":"integer"}}}}`

type answerStub struct {
	tasks   []Task
	replies []string
	status  Status
	fork    bool
	cancel  context.CancelFunc
}

func (s *answerStub) Name() string            { return "answer-test" }
func (s *answerStub) Detect() (string, error) { return "stub", nil }
func (s *answerStub) ForksSessions() bool     { return s.fork }
func (s *answerStub) Run(_ context.Context, task Task, emit func(Event)) Result {
	s.tasks = append(s.tasks, task)
	emit(Event{Kind: EventToolCall, Tool: "read"})
	if s.cancel != nil {
		s.cancel()
	}
	return Result{Backend: s.Name(), Status: s.status, Final: s.replies[len(s.tasks)-1], Session: "session-1", Turns: 1, InputTokens: 3, OutputTokens: 2, CostUSD: 0.25, Duration: time.Second}
}

func TestOutputSchemaChecksAnAnswerAndRepairsItOnlyOnce(t *testing.T) {
	good := "{\"verdict\":\"yes\",\"lines\":[2.0,1e1]}"
	for _, tc := range []struct {
		name    string
		replies []string
		want    Status
		fork    bool
	}{
		{"first", []string{good}, StatusOK, false},
		{"session", []string{"{}", "note\n" + fenced(good) + "\nend"}, StatusOK, true},
		{"fresh", []string{"{}", good}, StatusOK, false},
		{"invalid", []string{"{}", "{\"verdict\":\"maybe\"}"}, StatusInvalidOutput, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &answerStub{replies: tc.replies, status: StatusOK, fork: tc.fork}
			task := Task{Prompt: "review", OutputSchema: json.RawMessage(verdictShape), Options: Options{Mode: ModeReadOnly, MaxTurns: 3}}
			r := Run(t.Context(), b, task, func(Event) {})
			n := len(tc.replies)
			if r.Status != tc.want || len(b.tasks) != n || r.Turns != n || r.ToolCalls != n || r.InputTokens != 3*int64(n) || r.OutputTokens != 2*int64(n) || r.CostUSD != 0.25*float64(n) || r.Duration != time.Duration(n)*time.Second || r.Final != tc.replies[n-1] || r.Validation == nil {
				t.Fatalf("%+v", r)
			}
			if !strings.Contains(b.tasks[0].Prompt, verdictShape) {
				t.Fatal(b.tasks[0].Prompt)
			}
			if n == 2 {
				next := b.tasks[1]
				if (next.ForkSession == "session-1") != tc.fork || !strings.Contains(next.Prompt, "verdict") || !strings.Contains(next.Prompt, "required") || next.Mode != ModeReadOnly || next.MaxTurns != 2 || (!tc.fork && !strings.Contains(next.Prompt, "{}")) {
					t.Fatalf("%+v", next)
				}
			}
			if tc.want == StatusOK {
				if !r.Validation.Valid || len(r.Validation.Errors) != n-1 || string(r.Answer) != good {
					t.Fatalf("%+v", r)
				}
			} else if r.Validation.Valid || len(r.Validation.Errors) != 2 || r.Answer != nil || !strings.Contains(r.Error, "enum") {
				t.Fatalf("%+v", r)
			}
		})
	}
}

func fenced(s string) string { return "```json\n" + s + "\n```" }

func TestOutputSchemaRefusesUnsupportedOrMalformedSchemasBeforeRunning(t *testing.T) {
	for _, bad := range []string{"", "null", "[]", "false", "{}{}", "{\"unknown\":true}", "{\"type\":\"bool\"}", "{\"type\":\"null\",\"type\":\"number\"}", "{\"items\":null}", "{\"properties\":{\"x\":{\"minimum\":1}}}", "{\"enum\":[]}", "{\"required\":[1]}", "{\"required\":[\"a\",\"a\"]}", strings.Repeat(" ", MaxOutputSchemaBytes) + "{}"} {
		b := new(answerStub)
		r := Run(t.Context(), b, Task{Prompt: "check", OutputSchema: json.RawMessage(bad)}, func(Event) {})
		if !r.StartRefusal || r.Status == StatusOK || len(b.tasks) != 0 {
			t.Errorf("%q: %+v", bad, r)
		}
	}
}

func TestOutputSchemaAllowsOnlyOneCompleteAnswer(t *testing.T) {
	for _, tc := range []struct{ shape, valid, bad string }{
		{verdictShape, "{\"verdict\":\"no\"}", "{\"verdict\":\"no\",\"lines\":[1.01]}"},
		{"{\"type\":\"string\"}", "\"yes\"", "true"},
		{"{\"type\":\"boolean\"}", "false", "\"true\""},
		{"{\"type\":\"number\"}", "0.1", "null"},
		{"{\"type\":\"null\"}", "null", "{}"},
		{"{\"enum\":[9007199254740993]}", "9007199254740993.0", "9007199254740992"},
		{"{\"enum\":[{\"a\":[1]}]}", "{\"a\":[1e0]}", "{\"a\":[2]}"},
		{"{}", "[]", "{\"a\":1,\"a\":2}"},
		{"{}", "{}", fenced("1") + "\n" + fenced("2")},
		{"{}", "{}", fenced("false") + " \n" + fenced("true")},
		{"{}", "true", strings.Repeat(" ", maxAnswerBytes) + "true"},
		{"{}", "0", "1e2147483648"},
		{"{}", `"\ud83d\ude00"`, `"\ud83d"`},
		{"{}", "{}", "true false"},
		{"{}", "{}", "\"\\ud800\""},
		{"{}", "{}", "```json\n{}\n"},
		{"{}", "{}", strings.Repeat("[", 80) + strings.Repeat("]", 80)},
	} {
		for _, value := range []string{tc.valid, tc.bad} {
			b := &answerStub{status: StatusOK, replies: []string{value, value}}
			r := Run(t.Context(), b, Task{Prompt: "check", OutputSchema: json.RawMessage(tc.shape)}, func(Event) {})
			if value == tc.valid && (r.Status != StatusOK || string(r.Answer) != value) || value == tc.bad && r.Status != StatusInvalidOutput {
				t.Errorf("%s %q: %+v", tc.shape, value, r)
			}
		}
	}
}

func TestOutputRepairHonoursStopsAndLimits(t *testing.T) {
	for _, status := range []Status{StatusCanceled, StatusError, StatusMaxTurns, StatusBudget} {
		ctx, cancel := context.WithCancel(t.Context())
		b := &answerStub{replies: []string{"bad"}, status: StatusOK}
		task := Task{OutputSchema: json.RawMessage("{}")}
		switch status {
		case StatusCanceled:
			b.cancel = cancel
		case StatusError:
			b.status = status
		case StatusMaxTurns:
			task.MaxTurns = 1
		case StatusBudget:
			task.MaxCostUSD = .25
		}
		r := Run(ctx, b, task, func(Event) {})
		cancel()
		if r.Status != status || len(b.tasks) != 1 || r.Final != "bad" {
			t.Errorf("%s: %+v", status, r)
		}
	}
}

func TestOutputRepairCombinesReportedAndUnknownUsage(t *testing.T) {
	for _, backend := range []string{"claude", "codex"} {
		r := Result{Backend: backend, Status: StatusOK, InputTokens: 10, CacheRead: 4, OutputTokens: 3}
		if backend == "codex" {
			r.Usage = &UsageMetadata{InputSemantics: "inclusive_cache", Status: "reported", CostStatus: "missing"}
		}
		combineOutputUsage(&r, r)
		want := int64(34)
		if backend == "codex" {
			want = 26
		}
		if total, known, _ := r.ModelTokens(); !known || total != want {
			t.Errorf("%s: %d %v", backend, total, known)
		}
		combineOutputUsage(&r, Result{Backend: backend})
		if _, known, _ := r.ModelTokens(); known {
			t.Error("incomplete usage reported as known")
		}
	}
}

func TestOutputRepairThatWasCutOffLeavesTheTotalUnknown(t *testing.T) {
	for _, c := range []struct {
		backend string
		status  Status
		usage   *UsageMetadata
		want    string
	}{
		{"opencode", StatusTimeout, nil, "missing"}, {"opencode", StatusError, nil, "missing"},
		{"opencode", StatusCanceled, nil, "missing"}, {"opencode", StatusLimited, nil, "missing"},
		{"opencode", StatusOK, nil, "reported"}, {"opencode", StatusMaxTurns, nil, "reported"},
		{"claude", StatusError, nil, "reported"}, {"claude", StatusLimited, nil, "reported"}, {"gemini", StatusError, nil, "reported"},
		{"opencode", StatusError, &UsageMetadata{InputSemantics: "exclusive_cache", Status: "reported", CostStatus: "reported"}, "reported"},
	} {
		first := Result{Backend: c.backend, Status: StatusOK, InputTokens: 900, OutputTokens: 100, CostUSD: 1}
		next := Result{Backend: c.backend, Status: c.status, Usage: c.usage, InputTokens: 9, OutputTokens: 1, CostUSD: .5}
		combineOutputUsage(&next, first)
		if next.Usage.Status != c.want || next.Usage.CostStatus != c.want || next.InputTokens+next.OutputTokens != 1010 || next.CostUSD != 1.5 {
			t.Errorf("%s %s: %+v, usage %+v", c.backend, c.status, next, next.Usage)
		}
	}
	next := Result{Backend: "claude", Status: StatusTimeout}
	combineOutputUsage(&next, Result{Backend: "claude", Status: StatusOK, InputTokens: 900, OutputTokens: 100, CostUSD: 1})
	if next.Usage.Status != "missing" || next.Usage.CostStatus != "missing" {
		t.Errorf("claude without a final report: usage %+v", next.Usage)
	}
}

func TestOutputRepairCannotRunAPITools(t *testing.T) {
	fake := &fakeAPI{turns: [][]string{textTurn("bad"), toolTurn("call", "read_file", `{"path":"absent"}`)}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	b := NewAPIBackend()
	b.BaseURL, b.APIKey = srv.URL, "test"
	task := Task{Dir: t.TempDir(), Prompt: "check", OutputSchema: json.RawMessage("{}"), Options: Options{Mode: ModeReadOnly}}
	r := Run(t.Context(), b, task, func(Event) {})
	if r.Status != StatusError || r.ToolCalls != 0 || r.Final != "bad" || len(fake.requests) != 2 || fake.requests[1]["tools"] != nil {
		t.Fatalf("%+v", r)
	}
}

func TestOutputSchemaChecksExactDepthAndEncoding(t *testing.T) {
	for _, n := range []int{32, 33} {
		for _, leaf := range []string{"", "0"} {
			raw := strings.Repeat("[", n) + leaf + strings.Repeat("]", n)
			if _, err := outputJSON([]byte(raw)); (err == nil) != (n == 32) {
				t.Errorf("depth %d, leaf %q: %v", n, leaf, err)
			}
		}
		schema := strings.Repeat(`{"items":`, n-1) + "{}" + strings.Repeat("}", n-1)
		if err := ValidateOutputSchema(json.RawMessage(schema)); (err == nil) != (n == 32) {
			t.Errorf("schema depth %d: %v", n, err)
		}
	}
	if err := ValidateOutputSchema(json.RawMessage("{\"enum\":[\"\xff\"]}")); err == nil {
		t.Error("accepted invalid schema encoding")
	}
	bad := "\"\xff\""
	b := &answerStub{status: StatusOK, replies: []string{bad, bad}}
	if r := Run(t.Context(), b, Task{OutputSchema: json.RawMessage("{}")}, func(Event) {}); r.Status != StatusInvalidOutput {
		t.Fatal(r.Status)
	}
}

func TestOutputSchemaCountsAPIWhitespaceAndPreservesHistory(t *testing.T) {
	turn := append([]string{
		messageStart("msg_th"),
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"plan"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig123"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_t","name":"list_files","input":{}}}`,
		`{"type":"content_block_stop","index":1}`,
	}, messageEnd("tool_use")...)
	oversized := strings.Repeat(" ", maxAnswerBytes) + "true"
	fake := &fakeAPI{turns: [][]string{turn, textTurn(oversized), textTurn("false")}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	b := NewAPIBackend()
	b.BaseURL, b.APIKey = srv.URL, "test"
	task := Task{Dir: t.TempDir(), Prompt: "check", OutputSchema: json.RawMessage("{}"), Options: Options{Mode: ModeReadOnly}}
	r := Run(t.Context(), b, task, func(Event) {})
	if r.Status != StatusOK || string(r.Answer) != "false" || len(fake.requests) != 3 {
		t.Fatalf("status %s, error %s, requests %d", r.Status, r.Error, len(fake.requests))
	}
	msgs := fake.requests[2]["messages"].([]any)
	if len(msgs) != 5 || !reflect.DeepEqual(msgs[:3], fake.requests[1]["messages"]) {
		t.Fatal("repair changed the earlier messages")
	}
	if msgs[1].(map[string]any)["content"].([]any)[0].(map[string]any)["signature"] != "sig123" || msgs[2].(map[string]any)["content"].([]any)[0].(map[string]any)["tool_use_id"] != "toolu_t" {
		t.Fatal("missing thinking signature or tool response")
	}
}

type repairStub struct {
	answerStub
	second Status
}

func (s *repairStub) Run(ctx context.Context, task Task, emit func(Event)) Result {
	if len(s.tasks) == 0 {
		r := s.answerStub.Run(ctx, task, emit)
		r.CostEstimate = true
		return r
	}
	if s.second == StatusTimeout {
		if _, ok := ctx.Deadline(); !ok {
			return Result{Status: StatusError}
		}
		<-ctx.Done()
	}
	s.status = s.second
	r := s.answerStub.Run(ctx, task, emit)
	r.Usage = &UsageMetadata{InputSemantics: "exclusive_cache", Status: "missing", CostStatus: "missing"}
	return r
}

func TestOutputRepairPreservesFailureAndMissingUsage(t *testing.T) {
	for _, status := range []Status{StatusLimited, StatusRefused, StatusTimeout, StatusError, StatusOK} {
		b := &repairStub{answerStub: answerStub{status: StatusOK, replies: []string{"bad", "true"}}, second: status}
		task := Task{OutputSchema: json.RawMessage("{}"), Options: Options{Timeout: Duration(200 * time.Millisecond)}}
		r := Run(t.Context(), b, task, func(Event) {})
		if r.Status != status || len(b.tasks) != 2 || !r.UsageMissing() || !r.CostEstimate || r.CostUSD != .5 || r.Validation == nil || r.Validation.Valid != (status == StatusOK) {
			t.Fatalf("%s: %+v", status, r)
		}
		if _, known, _ := r.KnownCost(); known {
			t.Fatal("missing cost treated as known")
		}
	}
}

func TestOutputRepairKeepsAPIHistoryAndTurnLimit(t *testing.T) {
	for _, limit := range []int{1, 2} {
		fake := &fakeAPI{turns: [][]string{textTurn("bad"), textTurn("true")}}
		srv := httptest.NewServer(fake)
		t.Cleanup(srv.Close)
		b := NewAPIBackend()
		b.BaseURL, b.APIKey = srv.URL, "test"
		task := Task{Dir: t.TempDir(), Prompt: "check", OutputSchema: json.RawMessage("{\"type\":\"boolean\"}"), Options: Options{MaxTurns: limit, Mode: ModeReadOnly}}
		r := Run(t.Context(), b, task, func(Event) {})
		if r.Turns != limit || len(fake.requests) != limit {
			t.Fatalf("%+v", r)
		}
		if limit == 1 {
			if r.Status != StatusMaxTurns {
				t.Fatal(r)
			}
			continue
		}
		if r.Status != StatusOK || string(r.Answer) != "true" || len(r.Validation.Errors) != 1 {
			t.Fatalf("%+v", r)
		}
		msgs := fake.requests[1]["messages"].([]any)
		if len(msgs) != 3 || msgs[1].(map[string]any)["role"] != "assistant" || msgs[2].(map[string]any)["role"] != "user" {
			t.Fatal(msgs)
		}
	}
}
