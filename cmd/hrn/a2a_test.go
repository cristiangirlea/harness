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
