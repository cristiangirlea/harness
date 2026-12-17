package agent

import (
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
