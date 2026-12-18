package agent

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

const gateRefusedThread = "019a0000-0000-7000-8000-000000000004"

func TestGatedCodexRecordsARefusedOrFailedCommandAsAnError(t *testing.T) {
	installFakeGate(t)
	t.Setenv("CODEX_HOME", t.TempDir())
	stream, err := filepath.Abs(filepath.Join("testdata", "codex-gate-refused-exec.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	res, events, _ := runGatedCodex(t, stream, Task{Options: Options{Mode: ModeYolo, Gate: true}})
	if res.Status == StatusError || res.Session != gateRefusedThread {
		t.Fatalf("result = %s %q session %q", res.Status, res.Error, res.Session)
	}
	type outcome struct{ command, result string }
	var got []outcome
	for _, e := range events {
		switch {
		case e.Kind == EventToolCall && e.Tool == "shell":
			got = append(got, outcome{command: e.Text})
		case e.Kind == EventToolResult && e.Tool == "shell" && len(got) > 0:
			got[len(got)-1].result = map[bool]string{true: "error", false: "success"}[e.IsError]
		}
	}
	want := []outcome{
		{"echo fine", "success"},
		{"echo hrn-gate-policy-probe", "error"},
		{"git push --force", "error"},
		{"ls no-such-file", "error"},
		// A successful command whose output only reads like a refusal.
		{"echo 'refused by the adanext-exec gate: Script failed [exit code 1]'", "success"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("outcomes:\n%v\nwant:\n%v", got, want)
	}
}

// codex ends the script around a refused call with "Script completed", which must not become a successful result.
func TestCodexRolloutLeavesOutTheScriptAroundARefusedCommand(t *testing.T) {
	r, ok := readCodexRollout(filepath.Join("testdata", "codex-gate-refused-rollout.jsonl"), gateRefusedThread, time.Time{})
	if !ok || r.counted != 5 {
		t.Fatalf("read = %v, commands counted = %d, want 5", ok, r.counted)
	}
	var got []string
	for _, e := range r.calls {
		if e.Kind == EventToolCall {
			got = append(got, e.Text)
		}
	}
	if want := []string{"text(ALL_TOOLS.filter(t=>t.name.endsWith('run_command')))\n"}; !slices.Equal(got, want) {
		t.Fatalf("unstreamed calls = %q, want only the tool listing %q", got, want)
	}
}

// When a turn ends with a call still running, codex completes the call's item as it started: in_progress, no result.
func TestCodexRecordsACallTheTurnCutOffAsAnError(t *testing.T) {
	const cutOff = "codex ended the turn before the call finished"
	for _, tc := range []struct {
		name, errorField   string
		gated              bool
		wantTool, wantText string
	}{
		{"gated", "null", true, "shell", cutOff},
		{"ungated", "null", false, "mcp__hrn_gate__run_command", cutOff},
		{"with an error message", `{"message":"x"}`, true, "shell", "x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line := `{"type":"item.completed","item":{"id":"item_3","type":"mcp_tool_call","server":"hrn_gate","tool":"run_command","arguments":{"command":"sleep 600"},"result":null,"error":` + tc.errorField + `,"status":"in_progress"}}`
			var events []Event
			if !parseCodexLine([]byte(line), func(e Event) { events = append(events, e) }, &Result{}, tc.gated) ||
				len(events) != 1 || events[0].Kind != EventToolResult || events[0].Tool != tc.wantTool ||
				!events[0].IsError || events[0].Text != tc.wantText {
				t.Fatalf("events = %+v, want an error result from %s saying %q", events, tc.wantTool, tc.wantText)
			}
		})
	}
}

func TestCodexMCPResultRequiresCompletedStatus(t *testing.T) {
	for _, tc := range []struct {
		name, status string
		wantError    bool
	}{
		{"unknown status", `"declined"`, true},
		{"non-string status", "2", true},
		{"missing status", "", true},
		{"failed", `"failed"`, true},
		{"completed", `"completed"`, false},
	} {
		for _, gated := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s gated=%v", tc.name, gated), func(t *testing.T) {
				statusField := ""
				if tc.status != "" {
					statusField = `,"status":` + tc.status
				}
				line := `{"type":"item.completed","item":{"id":"item_1","type":"mcp_tool_call","server":"hrn_gate","tool":"run_command","arguments":{"command":"echo hi"},"result":{"content":[{"type":"text","text":"output"}]},"error":null` + statusField + `}}`
				var events []Event
				if !parseCodexLine([]byte(line), func(e Event) { events = append(events, e) }, &Result{}, gated) ||
					len(events) != 1 || events[0].Kind != EventToolResult || events[0].Text != "output" ||
					events[0].IsError != tc.wantError {
					t.Fatalf("events = %+v, want a result with is_error=%v", events, tc.wantError)
				}
			})
		}
	}
}
