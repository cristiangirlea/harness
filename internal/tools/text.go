package tools

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode"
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

// ApprovalSummary is the command, path or whole MCP input a person is asked about.
func (t Tool) ApprovalSummary(input json.RawMessage) string {
	switch {
	case t.mcpServer != "":
		return CompactJSON(input)
	case t.Summary != nil:
		return t.Summary(input)
	}
	return t.Name
}

// ApprovalText keeps every line of s and replaces characters that could hide, rewrite or reorder what is approved.
func ApprovalText(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case unicode.IsControl(r), unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp):
			return '\uFFFD'
		}
		return r
	}, strings.ReplaceAll(Truncate(s), "\r\n", "\n"))
}

// OneLine folds whitespace, limiting to n runes.
func OneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		s = string(r[:n]) + "…"
	}
	return s
}
