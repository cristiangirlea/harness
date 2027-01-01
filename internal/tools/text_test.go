package tools

import (
	"encoding/json"
	"testing"
)

func TestOneLine(t *testing.T) {
	if got := OneLine("  a\n  b\t c  ", 100); got != "a b c" {
		t.Errorf("OneLine = %q", got)
	}
	if got := OneLine("abcdef", 3); got != "abc…" {
		t.Errorf("OneLine truncation = %q", got)
	}
}

func TestCompactJSON(t *testing.T) {
	for raw, want := range map[string]string{
		`{"b": [9007199254740993, 0.10], "a": -0}`: `{"a":-0,"b":[9007199254740993,0.10]}`,
		`{"a":1} {"b":2}`:                          `{"a":1} {"b":2}`,
		`{"a":`:                                    `{"a":`,
		"":                                         "",
		"{\"a\":\"x\xffy\\u001b\"}":                "{\"a\":\"x\ufffdy\\u001b\"}",
	} {
		if got := CompactJSON(json.RawMessage(raw)); got != want {
			t.Errorf("CompactJSON(%q) = %q; want %q", raw, got, want)
		}
	}
}
