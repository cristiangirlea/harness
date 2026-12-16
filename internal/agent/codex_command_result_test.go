package agent

import (
	"fmt"
	"testing"
)

func TestCodexShellResultRequiresCompletedZeroExit(t *testing.T) {
	for _, tc := range []struct {
		name, status, exit string
		wantError          bool
	}{
		{"declined", `"declined"`, "null", true},
		{"never started", `"failed"`, "null", true},
		{"missing exit code", `"completed"`, "null", true},
		{"nonzero exit code", `"completed"`, "1", true},
		{"failed nonzero exit code", `"failed"`, "1", true},
		{"non-string status", "2", "0", true},
		{"missing status", "", "0", true},
		{"failed with zero exit code", `"failed"`, "0", true},
		{"success", `"completed"`, "0", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			statusField := ""
			if tc.status != "" {
				statusField = `,"status":` + tc.status
			}
			line := fmt.Sprintf(`{"type":"item.completed","item":{"id":"item_1","type":"command_execution","command":"echo hi","aggregated_output":"output","exit_code":%s%s}}`, tc.exit, statusField)
			var events []Event
			if !parseCodexStream([]byte(line), func(e Event) { events = append(events, e) }, &Result{}) ||
				len(events) != 1 || events[0].Kind != EventToolResult || events[0].Tool != "shell" ||
				events[0].Text != "output" || events[0].IsError != tc.wantError {
				t.Fatalf("events = %+v, want shell result with is_error=%v", events, tc.wantError)
			}
		})
	}
}

func TestCodexMessageIgnoresUnrelatedOddStatus(t *testing.T) {
	const line = `{"type":"item.completed","item":{"type":"agent_message","text":"done","status":2}}`
	var result Result
	if !parseCodexStream([]byte(line), func(Event) {}, &result) || result.Final != "done" {
		t.Fatalf("final = %q, want done", result.Final)
	}
}
