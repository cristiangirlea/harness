package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/runlog"
)

// Record text is whatever an agent read, so it reaches the terminal without
// the control characters that would let it set the window title, write the
// clipboard (OSC 52), clear the screen, move the cursor, or forge a ✓ line
// over a ✗ one. Newlines and tabs stay; Windows line endings read as lines.
func TestRecordTextCannotDriveTheTerminal(t *testing.T) {
	hostile := "ok\x1b]0;pwned\x07\x1b]52;c;cm0gLXJmIH4=\x07\x1b[2J\x1b[1A\x1b[2K\x9b31mred\rfake ✓\x00\x7f"
	var b strings.Builder
	r := &renderer{out: &b, thinking: true}
	for _, e := range []agent.Event{
		{Kind: agent.EventText, Text: hostile + "\r\nsecond line\tafter a tab"},
		{Kind: agent.EventThinking, Text: hostile},
		{Kind: agent.EventToolCall, Tool: "Bash\x1b[2J", Text: hostile},
		{Kind: agent.EventToolResult, Text: hostile},
		{Kind: agent.EventInfo, Text: hostile},
		{Kind: agent.EventError, Text: hostile},
	} {
		r.Event(e)
	}
	out := b.String()
	for _, bad := range []string{"\x1b", "\x07", "\x9b", "\x00", "\x7f", "\r"} {
		if strings.Contains(out, bad) {
			t.Errorf("the terminal got %q from record text:\n%q", bad, out)
		}
	}
	if !strings.Contains(out, "\nsecond line\tafter a tab") {
		t.Errorf("a CRLF line ending and a tab should survive as a line and a tab:\n%q", out)
	}
}

// The rest of what the terminal shows of a run, from the backend or the model
// rather than from files: the header, the summary line, and a tool call shown
// by its JSON input.
func TestRunFieldsCannotDriveTheTerminalEither(t *testing.T) {
	var b strings.Builder
	r := &renderer{out: &b}
	rec := runlog.Record{ID: "r1", Backend: "claude\x1b[2J", Continues: "x\x1b]0;t\x07",
		Task:   agent.Task{Prompt: "p", Dir: "/repo\x1b[1A"},
		Result: agent.Result{Session: "s\x9b31m", Model: "m\x1b]52;c;eA==\x07", Backend: "b\x07", Status: agent.StatusOK}}
	showHeader(r, rec)
	r.Event(agent.Event{Kind: agent.EventToolCall, Tool: "mcp", Input: []byte("{\"q\":\"\u009b31m\u007f\"}")})
	r.Summary(rec.ID, rec.Result)
	for _, bad := range []string{"\x1b", "\x07", "\u009b", "\x7f"} {
		if strings.Contains(b.String(), bad) {
			t.Errorf("the terminal got %q:\n%q", bad, b.String())
		}
	}
}

func TestRendererMasksBeforeShortening(t *testing.T) {
	secret := "Authorization: Bearer " + strings.Repeat("z", 300)
	for _, kind := range []agent.EventKind{agent.EventText, agent.EventThinking, agent.EventToolCall, agent.EventToolResult, agent.EventInfo, agent.EventSession, agent.EventError} {
		var b strings.Builder
		r := &renderer{out: &b, thinking: true}
		r.Event(agent.Event{Kind: kind, Text: secret})
		if strings.Contains(b.String(), "zz") || !strings.Contains(b.String(), "••••") {
			t.Errorf("%s leaks: %q", kind, b.String())
		}
	}
	for _, input := range []string{`{"command":"` + secret + `"}`, `{"password":"` + strings.Repeat("z", 300) + `"}`} {
		var b strings.Builder
		r := &renderer{out: &b}
		r.Event(agent.Event{Kind: agent.EventToolCall, Input: []byte(input)})
		if strings.Contains(b.String(), "zz") || !strings.Contains(b.String(), "••••") {
			t.Errorf("input leaks: %q", b.String())
		}
	}
	var b strings.Builder
	r := &renderer{out: &b}
	r.Line(secret)
	showHeader(r, runlog.Record{Task: agent.Task{Prompt: secret}})
	if strings.Contains(b.String(), "zz") || strings.Count(b.String(), "••••") != 2 {
		t.Errorf("lines leak: %q", b.String())
	}
}

func TestRendererLongToolInputMasksAfterCompacting(t *testing.T) {
	// Compacting sorts the command before the large content field.
	input := json.RawMessage(`{"content":"` + strings.Repeat("x", 2048) + `","command":"echo sk-test-long-input"}`)
	var b strings.Builder
	r := &renderer{out: &b}
	r.Event(agent.Event{Kind: agent.EventToolCall, Tool: "Bash", Input: input})
	if !strings.Contains(b.String(), `"command":"echo ••••"`) || strings.Contains(b.String(), "sk-test-long-input") {
		t.Error("tool line must show the command with its token masked")
	}
}

func TestRendererShowsToolNumbersAsSent(t *testing.T) {
	var b strings.Builder
	r := &renderer{out: &b}
	r.Event(agent.Event{Kind: agent.EventToolCall, Tool: "mcp", Input: json.RawMessage(`{"id": 9007199254740993, "wide": 1e400}`)})
	if !strings.Contains(b.String(), `{"id":9007199254740993,"wide":1e400}`) {
		t.Errorf("tool line = %q; want the numbers as sent", b.String())
	}
}

func TestRendererLongResultKeepsLineCount(t *testing.T) {
	text := strings.Repeat(strings.Repeat("x", 99)+"\n", 512)
	var b strings.Builder
	r := &renderer{out: &b}
	r.Event(agent.Event{Kind: agent.EventToolResult, Text: text})
	if !strings.Contains(b.String(), " (+511 lines)") {
		t.Errorf("result line count = %q", b.String())
	}
}

func TestSummaryLineSaysWhenUsageIsMissing(t *testing.T) {
	for _, tc := range []struct {
		usage *agent.UsageMetadata
		want  bool
	}{{nil, false}, {&agent.UsageMetadata{Status: "missing"}, true}} {
		var b strings.Builder
		r := &renderer{out: &b}
		r.Summary("r1", agent.Result{Status: agent.StatusOK, Backend: "codex", InputTokens: 5, Usage: tc.usage})
		if got := strings.Contains(b.String(), "usage missing"); got != tc.want {
			t.Errorf("usage %+v: summary = %q", tc.usage, b.String())
		}
	}
}

func TestShowHeaderDisplaysContinuationRoute(t *testing.T) {
	var b strings.Builder
	showHeader(&renderer{out: &b}, runlog.Record{ContinueRoute: "transcript_transfer"})
	if !strings.Contains(b.String(), "transcript_transfer") {
		t.Fatalf("missing route: %s", b.String())
	}
}

func TestShowHeaderDisplaysRouteNote(t *testing.T) {
	var b strings.Builder
	showHeader(&renderer{out: &b}, runlog.Record{ContinueRoute: "fresh_handover", RouteNote: "retrieval carried: pin v1"})
	if !strings.Contains(b.String(), "fresh_handover\nretrieval carried: pin v1") {
		t.Fatalf("missing note beneath route: %q", b.String())
	}
}

func TestTheApprovalPromptShowsTheWholeCommand(t *testing.T) {
	ask := func(s string) string {
		return approvalPrompt(agent.ApprovalRequest{Tool: "run_command", Summary: s})
	}
	if got, want := ask("ls"), "\n\x1b[33mallow run_command?\x1b[0m ls [y/N] "; got != want {
		t.Errorf("prompt = %q, want %q", got, want)
	}
	got := ask("rm -r build #" + strings.Repeat(" ", 2000) + "\x1b[33mallow run_command?\x1b[0m ls")
	lines := strings.Split(strings.TrimPrefix(got, "\n"), "\n")
	if last := lines[len(lines)-1]; last != "\x1b[33mallow all 29 lines above?\x1b[0m [y/N] " {
		t.Errorf("the question ends %q", last)
	}
	if lines[1] != "  | rm -r build #"+strings.Repeat(" ", 59) {
		t.Errorf("the command starts %q", lines[1])
	}
	for _, line := range lines[1 : len(lines)-1] {
		if !strings.HasPrefix(line, "  | ") || strings.Contains(line, "\x1b") {
			t.Errorf("%q could pass for hrn's own words", line)
		}
	}
}

func TestAnUnmarkedPromptFitsOnOneLine(t *testing.T) {
	for _, req := range []agent.ApprovalRequest{
		{Tool: "run_command", Summary: "rm -r b #" + strings.Repeat(" ", 52) + "allow ls? x"},
		{Tool: "mcp__" + strings.Repeat("s", 60), Summary: `{"a":1}`},
		{Tool: "run_command", Summary: strings.Repeat("x", 54)},
		{Tool: "run_command", Summary: strings.Repeat("x", 55)},
	} {
		got := strings.NewReplacer("\x1b[33m", "", "\x1b[0m", "").Replace(approvalPrompt(req))
		for _, line := range strings.Split(got, "\n") {
			if strings.Contains(line, req.Summary) && !strings.HasPrefix(line, "  | ") && len(line) > 80 {
				t.Errorf("%d columns without a mark: %q", len(line), line)
			}
		}
		if marked := strings.Contains(got, "  | "); marked != (req.Summary != strings.Repeat("x", 54)) {
			t.Errorf("marked = %v: %q", marked, got)
		}
	}
}
