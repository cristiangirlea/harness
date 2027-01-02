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
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if e.Encode(v) != nil {
		return string(raw)
	}
	return strings.TrimSuffix(b.String(), "\n")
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

// Visible replaces every character that could hide, rewrite or reorder text with a mark; newlines and tabs stay.
func Visible(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case !unicode.IsPrint(r), r == '\u2800', unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector):
			return '\uFFFD'
		}
		return r
	}, strings.ReplaceAll(s, "\r\n", "\n"))
}

// approvalColumns is 8 less than a terminal of 80 columns, for the mark.
const approvalColumns = 72

// ApprovalText is the whole of s and its number of rows. Unless it fits on the line where taken columns hold
// other words, every row starts on its own line with a mark, so none can pass for hrn's own words.
func ApprovalText(s string, taken int) (text string, rows int) {
	var b strings.Builder
	used := 0
	for line := range strings.SplitSeq(Visible(s), "\n") {
		b.WriteString("\n  | ")
		rows++
		used = 0
		for _, r := range line {
			width := 1
			if r == '\t' {
				width = 8
			} else if r >= 0x1100 {
				width = 2
			}
			if used += width; used > approvalColumns {
				b.WriteString("\n  | ")
				rows++
				used = width
			}
			b.WriteRune(r)
		}
	}
	if text = b.String(); rows == 1 && used+taken <= approvalColumns+8 {
		text = strings.TrimPrefix(text, "\n  | ")
	}
	return text, rows
}

// OneLine folds whitespace, limiting to n runes.
func OneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		s = string(r[:n]) + "…"
	}
	return s
}
