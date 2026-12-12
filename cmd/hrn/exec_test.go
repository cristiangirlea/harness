package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/prefs"
)

func TestExecRequiresTheExplicitV1Protocol(t *testing.T) {
	for _, args := range [][]string{nil, {"--protocol", "v2"}, {"--protocol", ""}, {"--protocol", "v1", "extra"}} {
		code, err := cmdExec(args)
		if code != 2 || err == nil {
			t.Errorf("args %v: code %d err %v, want usage error and 2", args, code, err)
		}
	}
}

func TestHelperExecProtocol(t *testing.T) {
	if os.Getenv("HRN_EXEC_HELPER") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg == "--" {
			os.Args = append([]string{"hrn", "exec"}, os.Args[i+1:]...)
			main()
			return
		}
	}
	os.Exit(99)
}

func TestExecUsageErrorsExitTwoOnStderrWithoutHello(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	t.Setenv("HRN_EXEC_HELPER", "1")
	for _, args := range [][]string{nil, {"--protocol", "v2"}, {"--protocol", "v1", "extra"}} {
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestHelperExecProtocol$", "--"}, args...)...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 2 {
			t.Fatalf("args %v: exit %v, want 2", args, err)
		}
		if stdout.Len() != 0 || !strings.Contains(stderr.String(), "usage: hrn exec --protocol v1") {
			t.Errorf("args %v: stdout %q stderr %q", args, stdout.String(), stderr.String())
		}
	}
}

func TestExecWorkerFlagRejectsNonAPI(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	t.Setenv("HRN_EXEC_HELPER", "1")
	t.Setenv("ANTHROPIC_BASE_URL", "http://localhost")
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperExecProtocol$", "--", "--protocol", "v1", "--worker")
	cmd.Stdin = strings.NewReader(`{"type":"start","attempt_id":"a","task":{"prompt":"work","dir":".","backend":"codex","mode":"auto"}}` + "\n")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	err := cmd.Run()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 2 || !strings.Contains(stdout.String(), `"type":"rejected"`) {
		t.Fatalf("exit %v output %s", err, stdout.String())
	}
}

// execEnv drops ANTHROPIC_* names so the child sees only what a test sets, never a real key.
func execEnv(t *testing.T, home string, extra ...string) []string {
	t.Helper()
	env := []string{"HRN_HOME=" + home, "HRN_EXEC_HELPER=1"}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(kv), "ANTHROPIC_") && !strings.HasPrefix(kv, "HRN_HOME=") {
			env = append(env, kv)
		}
	}
	return append(env, extra...)
}

// localAPIHome also sets a metered ceiling, which the opt-in must win over as it does for hrn run.
func localAPIHome(t *testing.T, url string) string {
	t.Helper()
	home := t.TempDir()
	if err := prefs.Save(home, prefs.Prefs{EnabledNames: []string{"api"}, LocalAPI: url, Billing: "metered", BillingMaxCostUSD: 0.000001}); err != nil {
		t.Fatal(err)
	}
	return home
}

// runExec sends start, if any, and keeps stdin open until the run ends, since EOF cancels it.
func runExec(t *testing.T, env []string, start string, args ...string) (hello, end map[string]any, frames []string, code int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestHelperExecProtocol$", "--", "--protocol", "v1"}, args...)...)
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if start != "" {
		if _, err := io.WriteString(stdin, start+"\n"); err != nil {
			t.Fatal(err)
		}
	} else {
		stdin.Close()
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(nil, 1<<20)
	for end == nil && scanner.Scan() {
		frames = append(frames, scanner.Text())
		var frame map[string]any
		if json.Unmarshal(scanner.Bytes(), &frame) != nil {
			continue
		}
		switch frame["type"] {
		case "hello":
			hello = frame
			if start == "" {
				end = frame
			}
		case "result", "rejected":
			end = frame
		}
	}
	stdin.Close()
	if err := cmd.Wait(); err != nil {
		exit, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatal(err)
		}
		code = exit.ExitCode()
	}
	if hello == nil || end == nil {
		t.Fatalf("no hello or end frame:\n%s", strings.Join(frames, "\n"))
	}
	return hello, end, frames, code
}

func helloBackend(t *testing.T, hello map[string]any, name string) map[string]any {
	t.Helper()
	for _, raw := range hello["backends"].([]any) {
		if b := raw.(map[string]any); b["name"] == name {
			return b
		}
	}
	t.Fatalf("hello has no %s backend: %+v", name, hello)
	return nil
}

const apiStart = `{"type":"start","attempt_id":"a","task":{"prompt":"work","dir":%q,"backend":"api","mode":"readonly"}}`

func TestExecRunsAPIOnTheOptedInLocalEndpointWithoutAKey(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// A priced first turn that pauses: a ceiling would end the run there, as budget.
		stop := "end_turn"
		if calls.Add(1) == 1 {
			stop = "pause_turn"
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m\",\"model\":\"claude-opus-4-6\",\"usage\":{\"input_tokens\":1000,\"output_tokens\":0}}}\n\n"+
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"done\"}}\n\n"+
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\""+stop+"\"},\"usage\":{\"output_tokens\":1}}\n\n"+
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	t.Cleanup(server.Close)
	// A paid endpoint in the environment must not be used once local_api is opted in.
	paid := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("the run reached ANTHROPIC_BASE_URL")
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(paid.Close)
	env := execEnv(t, localAPIHome(t, server.URL), "ANTHROPIC_BASE_URL="+paid.URL)
	start := strings.Replace(fmt.Sprintf(apiStart, t.TempDir()), `"mode":"readonly"`, `"mode":"readonly","model":"claude-opus-4-6","max_turns":3`, 1)
	hello, end, frames, _ := runExec(t, env, start)
	if api := helloBackend(t, hello, "api"); api["available"] != true || !strings.Contains(fmt.Sprint(api["detail"]), "local endpoint "+server.URL) {
		t.Errorf("hello reports api as %+v, want the local endpoint", api)
	}
	if end["type"] != "result" || end["result"].(map[string]any)["status"] != string(agent.StatusOK) {
		t.Fatalf("want a successful result, got frames:\n%s", strings.Join(frames, "\n"))
	}
	if calls.Load() != 2 {
		t.Fatalf("the local endpoint was called %d times, want 2", calls.Load())
	}
}

func TestExecRefusesTheLocalAPIWhileATokenVariableIsSet(t *testing.T) {
	for _, name := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			t.Errorf("%s: a refused run reached the endpoint", name)
		}))
		env := execEnv(t, localAPIHome(t, server.URL), name+"=fixture", "ANTHROPIC_BASE_URL="+server.URL)
		hello, end, frames, code := runExec(t, env, fmt.Sprintf(apiStart, t.TempDir()))
		server.Close()
		refusal := "local api: not used while " + name + " is set"
		if api := helloBackend(t, hello, "api"); api["available"] != false || !strings.Contains(fmt.Sprint(api["detail"]), refusal) {
			t.Errorf("%s: hello reports api as %+v, want the refusal", name, api)
		}
		e, _ := end["error"].(map[string]any)
		if code != 2 || end["type"] != "rejected" || e["code"] != "unavailable" || !strings.Contains(fmt.Sprint(e["message"]), refusal) {
			t.Errorf("%s: want an unavailable rejection, got frames:\n%s", name, strings.Join(frames, "\n"))
		}
	}
}

func TestExecWorkerHelloIgnoresTheLocalAPIOptIn(t *testing.T) {
	env := execEnv(t, localAPIHome(t, "http://127.0.0.1:1"), "ANTHROPIC_AUTH_TOKEN=fixture", "ANTHROPIC_BASE_URL=http://127.0.0.1:2")
	hello, _, _, _ := runExec(t, env, "", "--worker")
	if api := helloBackend(t, hello, "api"); api["available"] != true || api["detail"] != "ANTHROPIC_AUTH_TOKEN" {
		t.Errorf("worker hello reports api as %+v, want the environment's credential", api)
	}
}
