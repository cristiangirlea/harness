package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestHelperAgy(t *testing.T) {
	if os.Getenv("HRN_AGY_HELPER") == "" {
		return
	}
	if os.Getenv("HRN_AGY_CHECK_ENV") != "" {
		for _, name := range AgyMeteredEnv() {
			if _, ok := os.LookupEnv(name); ok {
				fmt.Fprintln(os.Stderr, "unexpected environment variable: "+name)
				os.Exit(2)
			}
		}
	}
	input, err := io.ReadAll(os.Stdin)
	var message struct {
		Event   string `json:"event"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err != nil || json.Unmarshal(input, &message) != nil || message.Event != "user" || message.Message.Content != os.Getenv("HRN_AGY_PROMPT") {
		fmt.Fprintln(os.Stderr, "invalid stdin prompt")
		os.Exit(2)
	}
	want := []string{"--input-format", "stream-json", "--output-format", "stream-json", "--mode", "plan", "--model", "requested-model", "--effort", "high", "--conversation", "previous-session"}
	separator := slices.Index(os.Args, "--")
	if separator < 0 || !reflect.DeepEqual(os.Args[separator+1:], want) {
		fmt.Fprintln(os.Stderr, "unexpected agy arguments")
		os.Exit(2)
	}
	data, err := os.ReadFile(os.Getenv("HRN_AGY_FIXTURE"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	fmt.Print(string(data))
	if os.Getenv("HRN_AGY_HANG") != "" {
		time.Sleep(time.Minute)
	}
	if msg := os.Getenv("HRN_AGY_STDERR"); msg != "" {
		fmt.Fprintln(os.Stderr, msg)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestAgyRunsWithAStreamedPromptAndRecordsItsResult(t *testing.T) {
	fixture, err := filepath.Abs("testdata/agy.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	prompt := strings.Repeat("a long prompt\n\"quoted\" \\ unicode: 世界\n", 2000)
	t.Setenv("HRN_AGY_HELPER", "1")
	t.Setenv("HRN_AGY_PROMPT", prompt)
	t.Setenv("HRN_AGY_FIXTURE", fixture)
	b := NewAgyBackend()
	args := b.args
	b.name, b.candidates = os.Args[0], nil
	b.args = func(task Task, file string) []string {
		return append([]string{"-test.run=^TestHelperAgy$", "--"}, args(task, file)...)
	}
	for range 2 {
		var streamed strings.Builder
		var sessions []string
		res := b.Run(context.Background(), Task{Prompt: prompt, Dir: t.TempDir(), ForkSession: "previous-session", Options: Options{Mode: ModeReadOnly, Model: "requested-model", Effort: "high"}}, func(e Event) {
			if e.Kind == EventText && e.Partial {
				streamed.WriteString(e.Text)
			}
			if e.Kind == EventSession {
				sessions = append(sessions, e.Text)
			}
		})
		if res.Status != StatusOK || res.Final != "ok\n" || res.Turns != 1 || res.Session != "example-conversation" {
			t.Fatalf("result: %+v", res)
		}
		if res.InputTokens != 13789 || res.OutputTokens != 1052 || res.CacheRead != 0 || res.Model != "requested-model" || res.ModelReported {
			t.Fatalf("usage/model: %+v", res)
		}
		if streamed.String() != "ok\n" || !reflect.DeepEqual(sessions, []string{"example-conversation"}) {
			t.Fatalf("stream %q, sessions %v", streamed.String(), sessions)
		}
		if total, known, estimated := res.ModelTokens(); total != 14841 || !known || estimated {
			t.Fatalf("tokens = %d, known %v, estimated %v", total, known, estimated)
		}
	}
}

func TestAgyKeepsFailureStatusAndMessageThroughTheRunner(t *testing.T) {
	t.Setenv("HRN_AGY_HELPER", "1")
	t.Setenv("HRN_AGY_PROMPT", "work")
	fixture := filepath.Join(t.TempDir(), "failure.jsonl")
	if err := os.WriteFile(fixture, []byte(`{"event":"result","result":{"status":"FAILED","message":"permission denied","response":"partial"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HRN_AGY_FIXTURE", fixture)
	b := NewAgyBackend()
	args := b.args
	b.name, b.candidates = os.Args[0], nil
	b.args = func(task Task, file string) []string {
		return append([]string{"-test.run=^TestHelperAgy$", "--"}, args(task, file)...)
	}
	res := b.Run(context.Background(), Task{Prompt: "work", Dir: t.TempDir(), ForkSession: "previous-session", Options: Options{Mode: ModeReadOnly, Model: "requested-model", Effort: "high"}}, func(Event) {})
	if res.Status != StatusError || !strings.Contains(res.Error, "FAILED") || !strings.Contains(res.Error, "permission denied") || res.Final != "partial" {
		t.Fatalf("result: %+v", res)
	}
}

func TestAgyStreamThatEndsAfterTheDeltasKeepsItsAnswerButNotItsUsage(t *testing.T) {
	data, err := os.ReadFile("testdata/agy.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	for _, c := range []struct {
		name          string
		stream        string
		input, output int64
	}{
		// The fixture without its result line: the DONE step reported the turn's usage.
		{"after the DONE step", strings.Join(lines[:4], ""), 13789, 1052},
		{"before any usage", strings.Join(lines[:3], ""), 0, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HRN_AGY_HELPER", "1")
			t.Setenv("HRN_AGY_PROMPT", "work")
			fixture := filepath.Join(t.TempDir(), "truncated.jsonl")
			if err := os.WriteFile(fixture, []byte(c.stream), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("HRN_AGY_FIXTURE", fixture)
			b := NewAgyBackend()
			args := b.args
			b.name, b.candidates = os.Args[0], nil
			b.args = func(task Task, file string) []string {
				return append([]string{"-test.run=^TestHelperAgy$", "--"}, args(task, file)...)
			}
			var infos []string
			res := b.Run(context.Background(), Task{Prompt: "work", Dir: t.TempDir(), ForkSession: "previous-session", Options: Options{Mode: ModeReadOnly, Model: "requested-model", Effort: "high"}}, func(e Event) {
				if e.Kind == EventInfo {
					infos = append(infos, e.Text)
				}
			})
			if res.Status != StatusOK || strings.TrimSpace(res.Final) != "ok" {
				t.Fatalf("the streamed answer is the run's: %+v", res)
			}
			if res.Usage == nil || res.Usage.Status != "missing" || res.Usage.CostStatus != "missing" || res.Usage.InputSemantics != "exclusive_cache" || !res.UsageMissing() {
				t.Fatalf("usage %+v: no result event reported the run's totals", res.Usage)
			}
			if res.InputTokens != c.input || res.OutputTokens != c.output || res.CacheRead != 0 || res.CostUSD != 0 {
				t.Fatalf("tokens %d/%d/%d, cost %v: want what the DONE step reported", res.InputTokens, res.OutputTokens, res.CacheRead, res.CostUSD)
			}
			if !strings.Contains(strings.Join(infos, "\n"), "without a result event") {
				t.Fatalf("no note that the result is missing: %q", infos)
			}
		})
	}
}

// pastDeadline ends like a context whose deadline passed, at the moment the test picks.
type pastDeadline struct{ context.Context }

func (pastDeadline) Value(any) any { return nil } // else a child context takes the inner error
func (c pastDeadline) Err() error {
	if c.Context.Err() != nil {
		return context.DeadlineExceeded
	}
	return nil
}

func TestAgyRunCutOffAfterAStepHasNoKnownUsage(t *testing.T) {
	const step = `{"event":"step_update","step_update":{"step_type":"agent_response","state":"DONE","text_delta":"part","usage":{"input_tokens":100,"output_tokens":10}}}` + "\n"
	const result = `{"event":"result","result":{"status":"SUCCESS","response":"whole","usage":{"input_tokens":100,"output_tokens":10}}}` + "\n"
	for _, c := range []struct {
		name, stream string
		hang         bool
		status       Status
		usage        string
	}{
		{"timeout", step, true, StatusTimeout, "missing"},
		{"exit 1", step, false, StatusError, "missing"},
		{"timeout after the result", step + result, true, StatusTimeout, "reported"},
		{"exit 1 after the result", step + result, false, StatusError, "reported"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HRN_AGY_HELPER", "1")
			t.Setenv("HRN_AGY_PROMPT", "work")
			t.Setenv("HRN_AGY_STDERR", "connection lost")
			if c.hang {
				t.Setenv("HRN_AGY_HANG", "1")
			}
			fixture := filepath.Join(t.TempDir(), "cut.jsonl")
			if err := os.WriteFile(fixture, []byte(c.stream), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("HRN_AGY_FIXTURE", fixture)
			b := NewAgyBackend()
			args := b.args
			b.name, b.candidates = os.Args[0], nil
			b.args = func(task Task, file string) []string {
				return append([]string{"-test.run=^TestHelperAgy$", "--"}, args(task, file)...)
			}
			inner, stop := context.WithCancel(t.Context())
			defer stop()
			last := "part"
			if strings.Contains(c.stream, result) {
				last = "whole"
			}
			res := b.Run(pastDeadline{inner}, Task{Prompt: "work", Dir: t.TempDir(), ForkSession: "previous-session", Options: Options{Mode: ModeReadOnly, Model: "requested-model", Effort: "high"}}, func(e Event) {
				if c.hang && e.Kind == EventText && e.Text == last {
					stop()
				}
			})
			if res.Status != c.status || res.InputTokens != 100 || res.OutputTokens != 10 || res.Usage == nil || res.Usage.Status != c.usage {
				t.Fatalf("result: %+v, usage %+v", res, res.Usage)
			}
			if _, known, _ := res.ModelTokens(); known != (c.usage == "reported") {
				t.Fatalf("known = %v", known)
			}
		})
	}
}

func TestAgyResultTotalsReplaceTheDoneStepUsage(t *testing.T) {
	for _, c := range []struct {
		result        string
		input, output int64
	}{
		{`{"event":"result","result":{"status":"SUCCESS","usage":{"input_tokens":30,"output_tokens":10}}}`, 30, 10},
		{`{"event":"result","result":{"status":"SUCCESS"}}`, 0, 0},
	} {
		parse := NewAgyBackend().newParse()
		res := Result{Backend: "agy"}
		for _, line := range []string{
			`{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"agent_response","text_delta":"a","usage":{"input_tokens":20,"output_tokens":5}}}`,
			c.result,
		} {
			parse([]byte(line), func(Event) {}, &res)
		}
		if res.InputTokens != c.input || res.OutputTokens != c.output {
			t.Errorf("%s: tokens %d/%d, want %d/%d", c.result, res.InputTokens, res.OutputTokens, c.input, c.output)
		}
	}
}

func TestAgyEndsLimitedAtItsPlanQuotaWithTheResetTime(t *testing.T) {
	t.Setenv("HRN_AGY_HELPER", "1")
	t.Setenv("HRN_AGY_PROMPT", "work")
	fixture := filepath.Join(t.TempDir(), "empty.jsonl")
	if err := os.WriteFile(fixture, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HRN_AGY_FIXTURE", fixture)
	t.Setenv("HRN_AGY_STDERR", agyQuotaMessage)
	b := NewAgyBackend()
	args := b.args
	b.name, b.candidates = os.Args[0], nil
	b.args = func(task Task, file string) []string {
		return append([]string{"-test.run=^TestHelperAgy$", "--"}, args(task, file)...)
	}
	before := time.Now()
	res := b.Run(context.Background(), Task{Prompt: "work", Dir: t.TempDir(), ForkSession: "previous-session", Options: Options{Mode: ModeReadOnly, Model: "requested-model", Effort: "high"}}, func(Event) {})
	window := 167*time.Hour + 4*time.Minute + 51*time.Second
	if res.Status != StatusLimited || !strings.Contains(res.Error, "RESOURCE_EXHAUSTED") {
		t.Fatalf("result: %+v", res)
	}
	if res.LimitResets.Before(before.Add(window)) || res.LimitResets.After(time.Now().Add(window)) {
		t.Fatalf("resets %v, want about %v from now", res.LimitResets, window)
	}
}

func TestAgyBuildsArgumentsForModesModelsAndEveryEffort(t *testing.T) {
	b := NewAgyBackend()
	for _, c := range []struct {
		mode  Mode
		flags []string
	}{
		{ModeReadOnly, []string{"--mode", "plan"}},
		{ModeAsk, []string{"--mode", "plan"}},
		{ModeAuto, []string{"--mode", "accept-edits"}},
		{ModeYolo, []string{"--dangerously-skip-permissions"}},
	} {
		for _, effort := range append([]string{""}, EffortLevels...) {
			task := Task{Prompt: "not an argument", Options: Options{Mode: c.mode, Effort: effort}}
			want := append([]string{"--input-format", "stream-json", "--output-format", "stream-json"}, c.flags...)
			if effort != "" {
				want = append(want, "--effort", effort)
			}
			if got := b.args(task, ""); !reflect.DeepEqual(got, want) {
				t.Errorf("%s/%s: %v, want %v", c.mode, effort, got, want)
			}
		}
	}
	registered, err := Get("agy")
	if err != nil || registered.Name() != "agy" {
		t.Fatalf("registry: %v, %v", registered, err)
	}
	caps := b.Capabilities()
	if !reflect.DeepEqual(caps.Modes, []Mode{ModeReadOnly, ModeAuto, ModeYolo}) || !reflect.DeepEqual(caps.Efforts, EffortLevels) || !slices.Contains(caps.Options, "model") || !ForksSessions(b) || caps.Sessions != "resume" {
		t.Fatalf("capabilities: %+v", caps)
	}
}

func TestAgyParsesUnknownStepsWithoutAddingThemToTheAnswer(t *testing.T) {
	parse := NewAgyBackend().newParse()
	var res Result
	var text strings.Builder
	emit := func(e Event) {
		if e.Kind == EventText {
			text.WriteString(e.Text)
		}
	}
	for _, line := range []string{
		`{"event":"step_update","step_update":{"step_type":"user_input","text_delta":"the prompt echoed"}}`,
		`{"event":"step_update","step_update":{"conversation_id":"step-session","step_type":"new_tool_type","text_delta":"tool detail"}}`,
		`{"event":"step_update","step_update":{"step_type":"new_empty_type"}}`,
		`{"event":"step_update","step_update":{"step_type":"agent_response","text_delta":"answer"}}`,
		`{"event":"step_update","step_update":{"step_type":"agent_response","text_delta":"\n"}}`,
	} {
		if !parse([]byte(line), emit, &res) {
			t.Fatalf("unparsed: %s", line)
		}
	}
	if text.String() != "tool detailanswer\n" || res.Final != "answer\n" || res.Session != "step-session" || res.Status == StatusError {
		t.Fatalf("text %q, result %+v", text.String(), res)
	}
	// A result without a response keeps the streamed answer.
	if !parse([]byte(`{"event":"result","result":{"status":"SUCCESS","num_turns":1}}`), emit, &res) {
		t.Fatal("unparsed result")
	}
	if res.Final != "answer\n" || res.Status != StatusOK || res.Turns != 1 {
		t.Fatalf("a result without a response lost the answer: %+v", res)
	}
	if parse([]byte("not JSON"), emit, &res) {
		t.Fatal("accepted non-JSON")
	}
	other := NewAgyBackend().newParse()
	var fresh Result
	other([]byte(`{"event":"step_update","step_update":{"step_type":"agent_response","text_delta":"fresh"}}`), func(Event) {}, &fresh)
	if fresh.Final != "fresh" {
		t.Fatalf("shared parser state: %+v", fresh)
	}
}

func TestAgyUsesResultTotalsAndReportsModelsOnlyWhenNamed(t *testing.T) {
	for _, location := range []string{"top", "init", "step_update", "result"} {
		parse := NewAgyBackend().newParse()
		res := Result{Backend: "agy"}
		line := `{"event":"init","model":"served-model"}`
		if location != "top" {
			line = fmt.Sprintf(`{"event":%q,%q:{"model":"served-model"}}`, location, location)
		}
		parse([]byte(line), func(Event) {}, &res)
		if res.Model != "served-model" || !res.ModelReported {
			t.Fatalf("%s: %+v", location, res)
		}
	}
	parse := NewAgyBackend().newParse()
	var res = Result{Backend: "agy"}
	for _, line := range []string{
		`{"event":"step_update","step_update":{"step_type":"agent_response","text_delta":"draft","usage":{"input_tokens":20,"output_tokens":5}}}`,
		`{"event":"result","result":{"conversation_id":"result-session","status":"SUCCESS","response":"final","num_turns":2,"usage":{"input_tokens":30,"output_tokens":10,"thinking_tokens":8,"cache_read_tokens":7}}}`,
	} {
		parse([]byte(line), func(Event) {}, &res)
	}
	if res.Final != "final" || res.Turns != 2 || res.Session != "result-session" || res.InputTokens != 30 || res.OutputTokens != 10 || res.CacheRead != 7 {
		t.Fatalf("result: %+v", res)
	}
	if total, known, estimated := res.ModelTokens(); total != 47 || !known || estimated {
		t.Fatalf("total %d, known %v, estimated %v", total, known, estimated)
	}
	if total, known, _ := (Result{Backend: "agy", InputTokens: 30, OutputTokens: 10, CacheRead: 7}).ModelTokens(); total != 47 || !known {
		t.Fatalf("inferred usage: %d, %v", total, known)
	}
}

func TestAgyFindsTheCLIOnPathBeforeItsInstallDirectory(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", root)
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	t.Setenv("LOCALAPPDATA", root)
	name, fallback := "agy", filepath.Join(root, ".local", "bin", "agy")
	if runtime.GOOS == "windows" {
		name, fallback = "agy.exe", filepath.Join(root, "agy", "bin", "agy.exe")
	}
	if err := os.MkdirAll(filepath.Dir(fallback), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fallback, nil, 0700); err != nil {
		t.Fatal(err)
	}
	b := NewAgyBackend()
	check := func(want string) {
		t.Helper()
		got, err := b.Detect()
		got, resolveErr := filepath.EvalSymlinks(got)
		want, _ = filepath.EvalSymlinks(want)
		if err != nil || resolveErr != nil || got != want {
			t.Fatalf("Detect = %q, %v, %v; want %q", got, err, resolveErr, want)
		}
	}
	check(fallback)
	onPath := filepath.Join(root, name)
	if err := os.WriteFile(onPath, nil, 0700); err != nil {
		t.Fatal(err)
	}
	check(onPath)
	if err := os.Remove(onPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(fallback); err != nil {
		t.Fatal(err)
	}
	ide := filepath.Join(root, "Programs", "Antigravity", "bin", "antigravity.exe")
	if err := os.MkdirAll(filepath.Dir(ide), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ide, nil, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Detect(); err == nil {
		t.Fatal("found the IDE as the CLI")
	}
}

func TestAgyFixtureContainsOnlyTheAnonymisedConversation(t *testing.T) {
	f, err := os.Open("testdata/agy.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	parse := NewAgyBackend().newParse()
	var res Result
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if !parse(sc.Bytes(), func(Event) {}, &res) {
			t.Fatalf("unparsed fixture: %s", sc.Text())
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if res.Session != "example-conversation" {
		t.Fatalf("session %q", res.Session)
	}
}

func TestAgyWithholdsMeteredEnvironment(t *testing.T) {
	for _, name := range AgyMeteredEnv() {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "fake-value")
			t.Setenv("HRN_AGY_HELPER", "1")
			t.Setenv("HRN_AGY_CHECK_ENV", "1")
			t.Setenv("HRN_AGY_PROMPT", "work")
			fixture, err := filepath.Abs("testdata/agy.jsonl")
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("HRN_AGY_FIXTURE", fixture)
			for _, inherit := range []bool{false, true} {
				b := NewAgyBackend()
				args := b.args
				b.name, b.candidates = os.Args[0], nil
				b.args = func(task Task, file string) []string {
					return append([]string{"-test.run=^TestHelperAgy$", "--"}, args(task, file)...)
				}
				var said strings.Builder
				res := b.Run(context.Background(), Task{Prompt: "work", Dir: t.TempDir(), ForkSession: "previous-session", Options: Options{Mode: ModeReadOnly, Model: "requested-model", Effort: "high", AllowDangerous: true, InheritEnv: inherit}}, func(e Event) {
					said.WriteString(e.Text + "\n")
				})
				if res.Status != StatusOK {
					t.Errorf("inherit=%v: status=%s error=%s", inherit, res.Status, res.Error)
				}
				if !strings.Contains(said.String(), name+" withheld") || strings.Contains(said.String(), "fake-value") {
					t.Errorf("inherit=%v: events do not name the withheld variable by name alone:\n%s", inherit, said.String())
				}
			}
		})
	}
}

// A real agy result with cache hits: total_tokens is input plus output, so input excludes cache reads.
func TestAgyInputExcludesCacheReadsSoModelTokensCountsThemOnce(t *testing.T) {
	parse := NewAgyBackend().newParse()
	res := Result{Backend: "agy"}
	line := `{"event":"result","result":{"status":"SUCCESS","usage":{"input_tokens":14228,"output_tokens":624,"thinking_tokens":540,"cache_read_tokens":10723,"total_tokens":14852}}}`
	parse([]byte(line), func(Event) {}, &res)
	if res.InputTokens != 14228 || res.OutputTokens != 624 || res.CacheRead != 10723 {
		t.Fatalf("tokens %d/%d cache %d", res.InputTokens, res.OutputTokens, res.CacheRead)
	}
	if res.InputTokens+res.OutputTokens != 14852 {
		t.Fatal("the sample's total_tokens should equal input plus output")
	}
	total, known, _ := res.ModelTokens()
	if !known || total != 14228+624+10723 {
		t.Fatalf("model tokens %d (known %v), want each token once: %d", total, known, 14228+624+10723)
	}
}
