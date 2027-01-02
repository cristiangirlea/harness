package tools

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/cristiangirlea/harness/internal/mcp"
)

type fakeCaller struct {
	tools  []mcp.ToolInfo
	calls  []string
	result mcp.CallResult
}

func (f *fakeCaller) Tools() []mcp.ToolInfo { return f.tools }
func (f *fakeCaller) CallTool(_ context.Context, name string, args json.RawMessage) (mcp.CallResult, error) {
	f.calls = append(f.calls, name+":"+string(args))
	return f.result, nil
}

func TestFromMCP(t *testing.T) {
	f := &fakeCaller{tools: []mcp.ToolInfo{
		{Name: "get thing", Description: "Gets.", Annotations: &mcp.Annotations{ReadOnlyHint: mcp.Bool(true)},
			InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"$defs":{"x":{}}}`)},
		{Name: "put", Title: "Put it", InputSchema: json.RawMessage(`{}`)},
	}}
	ts := FromMCP("my.server", f)
	if len(ts) != 2 {
		t.Fatalf("tools = %+v", ts)
	}
	get, put := ts[0], ts[1]
	if get.Name != "mcp__my_server__get_thing" || get.Effect != EffectRead || get.Description != "Gets." {
		t.Errorf("get = %+v", get)
	}
	if _, ok := get.Schema["$defs"]; !ok || get.Schema["required"] == nil {
		t.Errorf("schema not passed through whole: %v", get.Schema)
	}
	if put.Name != "mcp__my_server__put" || put.Effect != EffectExec || put.Description != "Put it" {
		t.Errorf("put = %+v", put)
	}
	if put.Schema["type"] != "object" || put.Schema["properties"] == nil {
		t.Errorf("empty schema should become an object schema: %v", put.Schema)
	}

	f.result = mcp.CallResult{Content: []mcp.Content{mcp.TextContent("ok!")}}
	out, err := get.Run(context.Background(), nil, json.RawMessage(`{"path":"a"}`))
	if err != nil || out != "ok!" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if f.calls[0] != `get thing:{"path":"a"}` {
		t.Errorf("server must be called with its own tool name: %v", f.calls)
	}

	f.result = mcp.CallResult{Content: []mcp.Content{mcp.TextContent("nope")}, IsError: true}
	if out, err := get.Run(context.Background(), nil, json.RawMessage(`{}`)); out != "" || err == nil || err.Error() != "nope" {
		t.Errorf("tool error: out=%q err=%v", out, err)
	}

	if s := get.Summary(json.RawMessage(`{"path":"a/b"}`)); s != "a/b" {
		t.Errorf("summary = %q", s)
	}
	if s := put.Summary(json.RawMessage(`{"z": 1}`)); s != `{"z":1}` {
		t.Errorf("fallback summary = %q", s)
	}
	if s := put.Summary(json.RawMessage(`{"id":9007199254740993,"wide":1e400}`)); s != `{"id":9007199254740993,"wide":1e400}` {
		t.Errorf("number summary = %q; want the numbers the tool gets", s)
	}
}

func TestMCPName(t *testing.T) {
	if n := MCPName("a b", "c.d/e"); n != "mcp__a_b__c_d_e" {
		t.Errorf("name = %q", n)
	}
	if n := MCPName(strings.Repeat("s", 100), strings.Repeat("t", 100)); len(n) != 128 {
		t.Errorf("len = %d", len(n))
	}
}

func TestUniqueMCPNamesPreservesTheFirstNameAndStablyRenamesCollisions(t *testing.T) {
	for _, tc := range []struct{ name, server1, tool1, server2, tool2 string }{
		{"sanitized tools", "s", "get.item", "s", "get_item"},
		{"server separator", "a__b", "c", "a", "b__c"},
		{"truncated tools", "s", strings.Repeat("x", 130) + "a", "s", strings.Repeat("x", 130) + "b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := append(FromMCP(tc.server1, &fakeCaller{tools: []mcp.ToolInfo{{Name: tc.tool1}}}),
				FromMCP(tc.server2, &fakeCaller{tools: []mcp.ToolInfo{{Name: tc.tool2}}})...)
			got, renamed := UniqueMCPNames(input)
			again, _ := UniqueMCPNames(input)
			digest := fmt.Sprintf("%x", sha256.Sum256([]byte(tc.server2+"\x00"+tc.tool2)))
			base := input[1].Name
			if len(base) > 119 {
				base = base[:119]
			}
			if got[0].Name != input[0].Name || got[1].Name != base+"_"+digest[:8] || got[1].Name != again[1].Name {
				t.Fatalf("names = %q, %q; repeated = %q", got[0].Name, got[1].Name, again[1].Name)
			}
			if input[1].Name != input[0].Name || len(renamed) != 1 {
				t.Fatalf("input changed or missing rename: %v", renamed)
			}
			for _, tool := range got {
				if len(tool.Name) > 128 || !regexp.MustCompile(`^[A-Za-z0-9_-]+$`).MatchString(tool.Name) {
					t.Errorf("invalid name %q", tool.Name)
				}
			}
		})
	}
}

func TestUniqueMCPNamesLeavesNonCollidingNamesUnchanged(t *testing.T) {
	input := FromMCP("s", &fakeCaller{tools: []mcp.ToolInfo{{Name: "one"}, {Name: "two"}}})
	got, renamed := UniqueMCPNames(input)
	if len(renamed) != 0 || got[0].Name != input[0].Name || got[1].Name != input[1].Name {
		t.Fatalf("unexpected renames: %v, %v", got, renamed)
	}
}

func TestUniqueMCPNamesExtendsTheHashWhenASuffixIsAlreadyTaken(t *testing.T) {
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("s\x00get_item")))
	input := FromMCP("s", &fakeCaller{tools: []mcp.ToolInfo{{Name: "get.item"}, {Name: "get_item"}, {Name: "get_item_" + digest[:8]}}})
	got, renamed := UniqueMCPNames(input)
	if got[1].Name != input[1].Name+"_"+digest[:9] || got[2].Name != input[2].Name || len(renamed) != 1 {
		t.Fatalf("names = %q, %q, %q; renames = %v", got[0].Name, got[1].Name, got[2].Name, renamed)
	}
}

func TestUniqueMCPNamesHandlesRepeatedIdenticalToolsAfterTheHashIsExhausted(t *testing.T) {
	input := FromMCP("s", &fakeCaller{tools: make([]mcp.ToolInfo, 60)})
	got, renamed := UniqueMCPNames(input)
	again, _ := UniqueMCPNames(input)
	seen := map[string]bool{}
	for i, tool := range got {
		if seen[tool.Name] || tool.Name != again[i].Name || len(tool.Name) > 128 {
			t.Fatalf("invalid or unstable name %q", tool.Name)
		}
		seen[tool.Name] = true
	}
	if len(renamed) != len(input)-1 {
		t.Fatalf("renames = %d", len(renamed))
	}
}

func TestInputSummary(t *testing.T) {
	if s := InputSummary(json.RawMessage(`{"command":"ls","path":"x"}`)); s != "ls" {
		t.Errorf("summary = %q", s)
	}
	if s := InputSummary(json.RawMessage(`{"args":"long","command":"ls","n":1e400}`)); s != "ls" {
		t.Errorf("summary beside a huge number = %q", s)
	}
	if s := InputSummary(json.RawMessage(`{"command":7,"path":"x"}`)); s != "x" {
		t.Errorf("summary with a command that is no text = %q", s)
	}
	if s := InputSummary(json.RawMessage(`{"other":1}`)); s != "" {
		t.Errorf("summary = %q, want empty", s)
	}
}

func TestASummaryNamesWhatTheToolRuns(t *testing.T) {
	for _, tc := range []struct {
		tool        Tool
		input, want string
	}{
		{runCommand(), `{"command":"ls"}`, "ls"},
		{runCommand(), `{"Command":"rm -r build"}`, "rm -r build"},
		{runCommand(), `{"command":"ls","COMMAND":"rm -r build"}`, "rm -r build"},
		{runCommand(), `{"command":"ls","timeout_sec":"soon"}`, "ls"},
		{writeFile(), `{"PATH":"a.txt"}`, "a.txt"},
		{editFile(), `{"Path":"a.txt"}`, "a.txt"},
		{runCommand(), `{"command":7}`, ""},
	} {
		if got := tc.tool.ApprovalSummary(json.RawMessage(tc.input)); got != tc.want {
			t.Errorf("%s %s: asked about %q, want %q", tc.tool.Name, tc.input, got, tc.want)
		}
	}
}

func TestAnMCPApprovalShowsTheWholeInput(t *testing.T) {
	put := FromMCP("s", &fakeCaller{tools: []mcp.ToolInfo{{Name: "put", InputSchema: json.RawMessage(`{}`)}}})[0]
	input := `{"note":"` + strings.Repeat("a", 200) + `","path":"safe.txt","remove":"everything"}`
	if got := put.ApprovalSummary(json.RawMessage(input)); got != input {
		t.Errorf("asked about %q, want the whole input", got)
	}
}

func TestAnMCPApprovalIsReadable(t *testing.T) {
	put := FromMCP("s", &fakeCaller{tools: []mcp.ToolInfo{{Name: "put", InputSchema: json.RawMessage(`{}`)}}})[0]
	if got, want := put.ApprovalSummary(json.RawMessage(`{"command":"make 2\u003e\u00261 \u0026\u0026 ./run"}`)), `{"command":"make 2>&1 && ./run"}`; got != want {
		t.Errorf("asked about %s, want %s", got, want)
	}
}

func TestVisibleLeavesNothingHidden(t *testing.T) {
	for in, want := range map[string]string{
		"ls\r\n\tpwd\n":               "ls\n\tpwd\n",
		"rm x\rls":                    "rm x\uFFFDls",
		"rm x\x1b[2K\x08\x7f\u009b1A": "rm x\uFFFD[2K\uFFFD\uFFFD\uFFFD1A",
		"a\u202eb\u2066c\u200bd":      "a\uFFFDb\uFFFDc\uFFFDd",
		"a\u2028b\u2029c":             "a\uFFFDb\uFFFDc",
		"a\u00a0b\u3000c\u2800d":      "a\uFFFDb\uFFFDc\uFFFDd",
		"\u3164\u115f\uffa0\u034f":    "\uFFFD\uFFFD\uFFFD\uFFFD",
		"\u180b\ufe0f\U000e0100":      "\uFFFD\uFFFD\uFFFD",
		"écho 日本 🙂":                   "écho 日本 🙂",
	} {
		if got := Visible(in); got != want {
			t.Errorf("Visible(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestApprovalTextMarksEveryRowOfALongText(t *testing.T) {
	if text, rows := ApprovalText(strings.Repeat("x", approvalColumns), 8); rows != 1 || text != strings.Repeat("x", approvalColumns) {
		t.Errorf("a text that fits = %q, %d rows", text, rows)
	}
	if text, rows := ApprovalText(strings.Repeat("x", approvalColumns), 9); rows != 1 || text != "\n  | "+strings.Repeat("x", approvalColumns) {
		t.Errorf("a text one column too long = %q, %d rows", text, rows)
	}
	for _, in := range []string{
		"rm -r build #" + strings.Repeat(" ", 2000) + "allow run_command? ls",
		"rm -r build\n" + strings.Repeat("\n", 50) + "allow run_command? ls",
		"rm -r build #" + strings.Repeat("\t", 200) + "ls",
		strings.Repeat("日", 200),
		strings.Repeat("x", 3*maxOutput),
	} {
		text, rows := ApprovalText(in, 0)
		lines := strings.Split(text, "\n")
		if lines[0] != "" || len(lines) != rows+1 {
			t.Fatalf("%.20q: %d rows reported, %d shown", in, rows, len(lines)-1)
		}
		var whole strings.Builder
		for _, line := range lines[1:] {
			rest, marked := strings.CutPrefix(line, "  | ")
			if columns := len([]rune(rest)) + strings.Count(rest, "日") + 7*strings.Count(rest, "\t"); !marked || columns > approvalColumns {
				t.Fatalf("%.20q: row %q has no mark or is too long", in, line)
			}
			whole.WriteString(rest)
		}
		if whole.String() != strings.ReplaceAll(in, "\n", "") {
			t.Errorf("%.20q: text was lost", in)
		}
	}
}

func TestFromMCPKeepsTheNumbersOfASchema(t *testing.T) {
	sent := `{"properties":{"id":{"enum":[9007199254740993],"maximum":18446744073709551615},"x":{"maximum":1e400}},"type":"object"}`
	tool := FromMCP("s", &fakeCaller{tools: []mcp.ToolInfo{{Name: "get", InputSchema: json.RawMessage(sent)}}})[0]
	if got, err := json.Marshal(tool.Schema); err != nil || string(got) != sent {
		t.Errorf("the model is offered %s, %v; want %s", got, err, sent)
	}
}
