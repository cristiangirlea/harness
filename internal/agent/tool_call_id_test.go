package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// checkToolCallIDs wants the tool events as "call ID" and "result ID", and no ID on any other event.
func checkToolCallIDs(t *testing.T, events []Event, want ...string) {
	t.Helper()
	var got []string
	for _, e := range events {
		switch {
		case e.Kind == EventToolCall:
			got = append(got, "call "+e.CallID)
		case e.Kind == EventToolResult:
			got = append(got, "result "+e.CallID)
		case e.CallID != "":
			got = append(got, string(e.Kind)+" "+e.CallID)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("tool events = %q, want %q", got, want)
	}
}

func TestClaudeToolEventsCarryTheToolUseID(t *testing.T) {
	parse := newClaudeParse()
	var res Result
	var events []Event
	for _, line := range claudeToolStatsLines {
		if !parse([]byte(line), func(e Event) { events = append(events, e) }, &res) {
			t.Fatalf("unparsed line: %s", line)
		}
	}
	checkToolCallIDs(t, events, "call edit-1", "call read-1", "result edit-1", "result read-1")
}

func TestCodexToolEventsCarryTheItemID(t *testing.T) {
	var res Result
	var events []Event
	for _, line := range []string{
		`{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":"slow"}}`,
		`{"type":"item.started","item":{"id":"item_2","type":"command_execution","command":"fast"}}`,
		`{"type":"item.completed","item":{"id":"item_2","type":"command_execution","exit_code":0,"status":"completed"}}`,
		`{"type":"item.started","item":{"id":"item_3","type":"file_change","changes":[],"status":"in_progress"}}`,
		`{"type":"item.completed","item":{"id":"item_3","type":"file_change","changes":[],"status":"completed"}}`,
		`{"type":"item.started","item":{"id":"item_4","type":"mcp_tool_call","server":"docs","tool":"search","status":"in_progress"}}`,
		`{"type":"item.completed","item":{"id":"item_4","type":"mcp_tool_call","server":"docs","tool":"search","status":"completed"}}`,
		`{"type":"item.completed","item":{"id":"item_1","type":"command_execution","exit_code":1,"status":"failed"}}`,
		`{"type":"item.completed","item":{"id":"item_5","type":"agent_message","text":"done"}}`,
		// An ID of an unexpected shape loses only the ID.
		`{"type":"item.started","item":{"id":6,"type":"command_execution","command":"odd"}}`,
	} {
		if !parseCodexStream([]byte(line), func(e Event) { events = append(events, e) }, &res) {
			t.Fatalf("unparsed line: %s", line)
		}
	}
	checkToolCallIDs(t, events, "call item_1", "call item_2", "result item_2", "call item_3", "result item_3",
		"call item_4", "result item_4", "result item_1", "call ")
}

func TestCodexRolloutCallsCarryTheCallID(t *testing.T) {
	r := readRolloutLines(t, []string{
		rolloutLine(1, "response_item", `{"type":"custom_tool_call","call_id":"call_1","name":"exec","input":"a"}`),
		rolloutLine(2, "response_item", `{"type":"function_call","call_id":"call_2","name":"wait","arguments":"{}"}`),
		rolloutLine(3, "response_item", `{"type":"function_call_output","call_id":"call_2","output":"b"}`),
		rolloutLine(4, "response_item", `{"type":"custom_tool_call_output","call_id":"call_1","output":"a"}`),
	})
	checkToolCallIDs(t, r.calls, "call call_1", "result call_1", "call call_2", "result call_2")
}

func TestAPIToolEventsCarryTheToolUseID(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	two := []string{messageStart("msg_1")}
	for i, name := range []string{"read_file", "no_such_tool"} {
		two = append(two,
			fmt.Sprintf(`{"type":"content_block_start","index":%d,"content_block":{"type":"tool_use","id":"toolu_%d","name":"%s","input":{}}}`, i, i, name),
			fmt.Sprintf(`{"type":"content_block_delta","index":%d,"delta":{"type":"input_json_delta","partial_json":"{\"path\":\"a.txt\"}"}}`, i),
			fmt.Sprintf(`{"type":"content_block_stop","index":%d}`, i))
	}
	two = append(two, messageEnd("tool_use")...)
	res, events, _ := runFake(t, [][]string{two, textTurn("done")}, Task{Prompt: "go", Dir: dir})
	if res.Status != StatusOK {
		t.Fatalf("result = %+v", res)
	}
	// The unknown tool is refused before the read runs, so the results come back in the other order.
	checkToolCallIDs(t, events, "call toolu_0", "call toolu_1", "result toolu_1", "result toolu_0")
}

func TestDurableToolEventsCarryTheToolUseID(t *testing.T) {
	backend, task, _, _ := durableFixture(t, &checkpointStore{})
	var events []Event
	if res := backend.Run(context.Background(), task, func(e Event) { events = append(events, e) }); res.Status != StatusOK {
		t.Fatalf("result = %+v", res)
	}
	checkToolCallIDs(t, events, "call effect-1", "result effect-1")
}
