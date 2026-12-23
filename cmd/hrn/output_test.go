package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/runlog"
)

type outputRecorder struct{ recorder }

func (r outputRecorder) Run(_ context.Context, _ agent.Task, _ func(agent.Event)) agent.Result {
	return agent.Result{Backend: r.name, Status: agent.StatusOK, Final: `{"valid":true}`, Turns: 1}
}
func TestOutputSchemaCLIEmitsParsedJSONAndStoresFailures(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	dir := t.TempDir()
	agent.Register(outputRecorder{recorder{name: "cmd-answer"}})
	path := filepath.Join(dir, "schema.json")
	for _, ok := range []bool{true, false} {
		schema := `{"type":"object"}`
		if !ok {
			schema = `{"type":"array"}`
		}
		if err := os.WriteFile(path, []byte(schema), 0600); err != nil {
			t.Fatal(err)
		}
		code, out, err := captureBatchCommand(t, cmdRun, "-b", "cmd-answer", "-C", dir, "--json", "--output-schema", path, "review")
		if err != nil || (code == 0) != ok {
			t.Fatalf("code=%d err=%v", code, err)
		}
		lines := strings.Split(strings.TrimSpace(out), "\n")
		var row struct {
			ID     string       `json:"run_id"`
			Result agent.Result `json:"result"`
		}
		if err := json.Unmarshal([]byte(lines[len(lines)-1]), &row); err != nil {
			t.Fatal(err)
		}
		rec, err := runlog.Load(row.ID)
		if err != nil || rec.Result.Final != `{"valid":true}` || row.Result.Status != rec.Result.Status {
			t.Fatalf("%+v %v", rec.Result, err)
		}
		if ok && string(row.Result.Answer) != rec.Result.Final || !ok && (rec.Result.Status != agent.StatusInvalidOutput || rec.Result.Answer != nil || rec.Result.Turns != 2) {
			t.Fatal(row.Result)
		}
	}
}

func TestOutputSchemaFileIsCheckedBeforeRun(t *testing.T) {
	drain(t)
	defer drain(t)
	t.Setenv("HRN_HOME", t.TempDir())
	dir := t.TempDir()
	path := filepath.Join(dir, "output schema.json")
	args := []string{"-b", "stub-cmd", "-C", dir, "--output-schema", path, "review"}
	for _, bad := range []string{"", "null", `{"pattern":"unsafe"}`, strings.Repeat(" ", 1<<17) + "{}"} {
		if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if code, err := cmdRun(args); code != 2 || err == nil || len(recorded) != 0 {
			t.Fatalf("code=%d err=%v", code, err)
		}
	}
	if err := os.WriteFile(path, []byte(`{"type":"object"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if code, err := cmdRun(args); code != 1 || err != nil || len(recorded) != 2 {
		t.Fatalf("code=%d err=%v calls=%d", code, err, len(recorded))
	}
	if first := <-recorded; !strings.Contains(first.Prompt, `{"type":"object"}`) {
		t.Fatal(first.Prompt)
	}
}
