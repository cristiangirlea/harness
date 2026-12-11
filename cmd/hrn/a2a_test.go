package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestA2ALocal(t *testing.T) {
	key := strings.Repeat("k", 32)
	for _, tc := range []struct {
		token, op, id string
		ok            bool
	}{
		{key, "GetTask", "demo", true}, {key, "Card", "", true}, {"", "GetTask", "demo", false}, {"wrong", "Card", "", false}, {key, "Run", "demo", false}, {key, "GetTask", "other", false},
	} {
		data, _ := json.Marshal(map[string]string{"token": tc.token, "operation": tc.op, "id": tc.id})
		var out bytes.Buffer
		err := a2aLocal(key, bytes.NewReader(data), &out)
		if (err == nil) != tc.ok || strings.Contains(out.String(), key) || (!tc.ok && out.Len() != 0) {
			t.Fatalf("%s success=%v output=%s", tc.op, err == nil, out.String())
		}
		if tc.ok {
			var result map[string]any
			if err := json.Unmarshal(out.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if tc.op == "Card" && result["name"] != "HRN" {
				t.Fatal(result)
			}
			if tc.op == "GetTask" {
				status := result["status"].(map[string]any)
				if result["id"] != "demo" || status["state"] != "TASK_STATE_COMPLETED" || status["message"].(map[string]any)["role"] != "ROLE_AGENT" {
					t.Fatal(result)
				}
			}
		}
	}
}

func TestA2ALocalBounds(t *testing.T) {
	key := strings.Repeat("k", 32)
	card := `{"token":"` + key + `","operation":"Card"}`
	for name, c := range map[string]struct{ key, input string }{
		"short key": {"short", `{"token":"short","operation":"Card"}`},
		"oversized": {key, `{"token":"` + key + `","operation":"Card","id":"` + strings.Repeat("i", 4096) + `"}`},
		"unknown":   {key, `{"token":"` + key + `","operation":"Card","extra":1}`},
		"trailing":  {key, card + `{}`},
		"not json":  {key, `token`},
	} {
		var out bytes.Buffer
		if err := a2aLocal(c.key, strings.NewReader(c.input), &out); err == nil || out.Len() != 0 {
			t.Errorf("%s: error %v, output %q", name, err, out.String())
		}
	}
	var out bytes.Buffer
	if err := a2aLocal(key, strings.NewReader(card+"\n"), &out); err != nil {
		t.Fatalf("trailing whitespace refused: %v", err)
	}
}
