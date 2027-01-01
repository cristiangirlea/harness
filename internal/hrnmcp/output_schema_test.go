package hrnmcp

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"unicode"

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/runlog"
)

func TestOutputSchemaKeepsFilteredKeyCollisionsBounded(t *testing.T) {
	orig, err := agent.Get("stub")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { agent.Register(orig) })
	// A natural display key and a numbered key must keep their own values.
	values := map[string]int{"���": -1, "����1": -2}
	for i := range 2048 {
		key := string([]rune{0x80 + rune(i/1024), 0x80 + rune(i/32%32), 0x80 + rune(i%32)})
		values[key] = i
	}
	raw, err := json.Marshal(values)
	if err != nil {
		t.Fatal(err)
	}
	agent.Register(scripted{"stub", func(agent.Task) agent.Result { return agent.Result{Status: agent.StatusOK, Final: string(raw)} }})
	s := connect(t, t.TempDir())
	got := s.call(t, "run", `{"prompt":"check","backend":"stub","output_schema":{}}`)
	if got.IsError {
		t.Fatal(got.Text())
	}
	run := got.StructuredContent.(map[string]any)
	id := run["run_id"].(string)
	shown := s.call(t, "show", `{"run_id":"`+id+`","events":false}`)
	if shown.IsError {
		t.Fatal(shown.Text())
	}
	record := shown.StructuredContent.(map[string]any)["record"].(map[string]any)
	for _, view := range []map[string]any{run, record} {
		answer := view["result"].(map[string]any)["answer"].(map[string]any)
		seen := map[any]bool{}
		for name, value := range answer {
			if len(name) > 20 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
				t.Fatal("unbounded or unsafe display key")
			}
			seen[value] = true
		}
		if len(answer) != len(values) || len(seen) != len(values) || answer["���"] != json.Number("-1") || answer["����1"] != json.Number("-2") {
			t.Fatal("lost or reassigned values")
		}
	}
	rec, err := runlog.Load(id)
	var saved map[string]int
	if err != nil || json.Unmarshal(rec.Result.Answer, &saved) != nil || !maps.Equal(saved, values) {
		t.Fatal("record changed")
	}
}

func TestOutputSchemaFiltersMCPControlsOnlyOnDisplay(t *testing.T) {
	orig, err := agent.Get("stub")
	if err != nil {
		t.Fatal(err)
	}
	const raw = `{"k\u001b":"v\u009b","k\u0007":{"nested":"v\u001b"}}`
	agent.Register(scripted{"stub", func(agent.Task) agent.Result { return agent.Result{Status: agent.StatusOK, Final: raw} }})
	t.Cleanup(func() { agent.Register(orig) })
	s := connect(t, t.TempDir())
	got := s.call(t, "run", `{"prompt":"check","backend":"stub","output_schema":{"required":["k\u001b"]}}`)
	if got.IsError {
		t.Fatal(got.Text())
	}
	run := got.StructuredContent.(map[string]any)
	id := run["run_id"].(string)
	shown := s.call(t, "show", `{"run_id":"`+id+`"}`)
	record := shown.StructuredContent.(map[string]any)["record"].(map[string]any)
	for _, view := range []map[string]any{run, record} {
		answer := view["result"].(map[string]any)["answer"].(map[string]any)
		if answer["k��1"] != "v�" || answer["k�"].(map[string]any)["nested"] != "v�" {
			t.Error("unfiltered answer")
		}
	}
	schema := record["task"].(map[string]any)["output_schema"].(map[string]any)
	if schema["required"].([]any)[0] != "k�" {
		t.Error("unfiltered schema")
	}
	rec, err := runlog.Load(id)
	var saved map[string]any
	if err != nil || json.Unmarshal(rec.Result.Answer, &saved) != nil || saved["k\x1b"] != "v\u009b" {
		t.Error("record changed")
	}
}

func TestOutputSchemaKeepsANullAnswer(t *testing.T) {
	orig, err := agent.Get("stub")
	if err != nil {
		t.Fatal(err)
	}
	agent.Register(scripted{"stub", func(agent.Task) agent.Result { return agent.Result{Status: agent.StatusOK, Final: "null"} }})
	t.Cleanup(func() { agent.Register(orig) })
	s := connect(t, t.TempDir())
	got := s.call(t, "run", `{"prompt":"check","backend":"stub","output_schema":{"type":"null"}}`)
	if got.IsError {
		t.Fatal(got.Text())
	}
	run := got.StructuredContent.(map[string]any)
	if value, ok := run["result"].(map[string]any)["answer"]; !ok || value != nil {
		t.Fatal(run)
	}
	rec, err := runlog.Load(run["run_id"].(string))
	if err != nil || string(rec.Result.Answer) != "null" {
		t.Fatalf("answer=%s err=%v", rec.Result.Answer, err)
	}
}

func TestOutputSchemaReturnsTheParsedValueWithTheFinalText(t *testing.T) {
	dir := t.TempDir()
	s := connect(t, dir)
	props := runTool(dir, false).InputSchema["properties"].(map[string]any)
	if prop, _ := props["output_schema"].(map[string]any); prop["type"] != "object" {
		t.Fatalf("schema: %v", prop)
	}
	got := s.call(t, "run", "{\"backend\":\"stub\",\"prompt\":\"result\\n```json\\n{\\\"ready\\\":true}\\n```\",\"output_schema\":{\"type\":\"object\",\"required\":[\"ready\"]}}")
	if got.IsError {
		t.Fatal(got.Text())
	}
	sc := got.StructuredContent.(map[string]any)
	r := sc["result"].(map[string]any)
	if !strings.Contains(r["final"].(string), "ready") || r["answer"].(map[string]any)["ready"] != true {
		t.Fatal(r)
	}
	rec, err := runlog.Load(sc["run_id"].(string))
	var answer map[string]bool
	if err != nil || rec.Result.Validation == nil || !rec.Result.Validation.Valid || json.Unmarshal(rec.Result.Answer, &answer) != nil || !answer["ready"] || len(rec.Task.OutputSchema) == 0 {
		t.Fatalf("%+v %v", rec.Result, err)
	}
	invalid := s.call(t, "run", `{"backend":"stub","prompt":"bad","output_schema":{"type":"boolean"}}`)
	if !invalid.IsError || !strings.Contains(invalid.Text(), "invalid_output") {
		t.Fatal(invalid)
	}
	rec, err = runlog.Load(invalid.StructuredContent.(map[string]any)["run_id"].(string))
	if err != nil || rec.Result.Answer != nil || rec.Result.Validation == nil || len(rec.Result.Validation.Errors) != 2 || !strings.Contains(rec.Result.Final, "failed validation") {
		t.Fatalf("invalid record: %+v %v", rec.Result, err)
	}
	bad := s.call(t, "run", `{"backend":"stub","prompt":"bad","output_schema":{"unknown":true}}`)
	if !bad.IsError || !strings.Contains(bad.Text(), "unknown") {
		t.Fatal(bad)
	}
}
