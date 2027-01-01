package tools

import (
	"bytes"
	"encoding/json"
	"strings"
)

// ShortSHA abbreviates commits.
func ShortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// CompactJSON renders tool arguments for people with every number as sent; anything that is not JSON stays as it is.
func CompactJSON(raw json.RawMessage) string {
	if !json.Valid(raw) {
		return string(raw)
	}
	var v any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber() // float64 would show a different large integer than the tool gets
	if d.Decode(&v) != nil {
		return string(raw)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return string(raw)
	}
	return string(b)
}

// OneLine folds whitespace, limiting to n runes.
func OneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		s = string(r[:n]) + "…"
	}
	return s
}
