package batch

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cristiangirlea/harness/internal/agent"
)

func TestOutputSchemaAppliesOnlyToTheWorker(t *testing.T) {
	dir := initRepo(t)
	var plans int
	agent.Register(stub{"answer-planner", func(_ context.Context, task agent.Task) agent.Result {
		plans++
		if task.OutputSchema != nil || strings.Contains(task.Prompt, "expectedField") {
			t.Error("planner received worker schema")
		}
		if err := os.WriteFile(filepath.Join(task.Dir, ".hrn", "plan.md"), []byte("check the code"), 0600); err != nil {
			t.Error(err)
		}
		return agent.Result{Status: agent.StatusOK, Final: "plan saved", Turns: 1}
	}})
	agent.Register(stub{"answer-worker", func(_ context.Context, task agent.Task) agent.Result {
		if !strings.Contains(task.Prompt, "expectedField") {
			t.Error("missing worker schema")
		}
		return agent.Result{Status: agent.StatusOK, Final: `{"expectedField":true}`, Turns: 1}
	}})
	res, _ := run(t, Spec{Dir: dir, Backend: "answer-worker", Plan: &PlanSpec{Backend: "answer-planner"}, Tasks: []Task{{Prompt: "check", OutputSchema: json.RawMessage(`{"required":["expectedField"]}`)}}})
	tr := res.Tasks[0]
	if plans != 1 || tr.Status != StatusPass || len(tr.Attempts) != 1 || string(tr.Attempts[0].Result.Answer) != `{"expectedField":true}` {
		t.Fatalf("%d plans: %+v", plans, tr)
	}
}

func TestOutputSchemaBlocksInvalidBatchAnswersBeforeGates(t *testing.T) {
	dir := initRepo(t)
	spec := Spec{Dir: dir, Backend: "wb-noop", Tasks: []Task{{Prompt: "check", OutputSchema: json.RawMessage(`{"items":{"unknown":true}}`)}}}
	if _, err := Run(t.Context(), spec, nil); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatal(err)
	}
	spec.Tasks[0].OutputSchema = json.RawMessage(`{"type":"object"}`)
	spec.Tasks[0].Gate = []string{"exit 0"}
	res, _ := run(t, spec)
	tr := res.Tasks[0]
	if tr.Status != StatusFail || len(tr.Attempts) != 1 {
		t.Fatal(tr)
	}
	a := tr.Attempts[0]
	if a.Result.Status != agent.StatusInvalidOutput || a.Result.Final != "nothing to do" || a.Result.Turns != 2 || len(a.Gates) != 0 {
		t.Fatal(a)
	}
}
