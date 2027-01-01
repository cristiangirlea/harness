package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/cristiangirlea/harness/internal/hrnmcp"
	"github.com/cristiangirlea/harness/internal/mcp"
	"github.com/cristiangirlea/harness/internal/update"
)

func writeTokenFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMCPHTTPRefusesAnOpenAddressOrAWeakToken(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	dir := t.TempDir()
	good := writeTokenFile(t, strings.Repeat("a", 32)+"\n")
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"http without a token":   {[]string{"--http", "127.0.0.1:0"}, "--http needs --token-file"},
		"token without http":     {[]string{"--token-file", good}, "--token-file needs --http"},
		"every interface":        {[]string{"--http", ":0", "--token-file", good}, "loopback"},
		"unspecified address":    {[]string{"--http", "0.0.0.0:0", "--token-file", good}, "loopback"},
		"a name":                 {[]string{"--http", "example.invalid:0", "--token-file", good}, "loopback"},
		"no port":                {[]string{"--http", "127.0.0.1", "--token-file", good}, "--http"},
		"missing token file":     {[]string{"--http", "127.0.0.1:0", "--token-file", filepath.Join(dir, "none")}, "--token-file"},
		"empty token file":       {[]string{"--http", "127.0.0.1:0", "--token-file", writeTokenFile(t, "")}, "at least 32"},
		"short token":            {[]string{"--http", "127.0.0.1:0", "--token-file", writeTokenFile(t, "short")}, "at least 32"},
		"token with a space":     {[]string{"--http", "127.0.0.1:0", "--token-file", writeTokenFile(t, strings.Repeat("a", 20)+" "+strings.Repeat("b", 20))}, "at least 32"},
		"two lines":              {[]string{"--http", "127.0.0.1:0", "--token-file", writeTokenFile(t, strings.Repeat("a", 32)+"\n"+strings.Repeat("b", 32))}, "at least 32"},
		"with dangerous runs on": {[]string{"--http", "127.0.0.1:0", "--token-file", good, "--allow-dangerous-runs"}, "--allow-dangerous-runs"},
	} {
		t.Run(name, func(t *testing.T) {
			err := cmdMCP(append([]string{"--dir", dir}, tc.args...))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tc.want)
			}
			if strings.Contains(err.Error(), strings.Repeat("a", 32)) {
				t.Fatal("the error printed the token")
			}
		})
	}
}

func TestMCPHTTPServesHrnsToolsToAClientWithTheToken(t *testing.T) {
	t.Setenv("HRN_HOME", t.TempDir())
	token := strings.Repeat("c", 40)
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperMCPFlags$", "--", "--dir", t.TempDir(), "--http", "127.0.0.1:0", "--token-file", writeTokenFile(t, token+"\r\n"))
	cmd.Env = append(os.Environ(), "HRN_TEST_MCP_FLAGS=1", "HRN_GUARDED=")
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	found := make(chan string, 1)
	go func() {
		addr := regexp.MustCompile(`serving on (http://127\.0\.0\.1:\d+/mcp)`)
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			if m := addr.FindStringSubmatch(sc.Text()); m != nil {
				found <- m[1]
				break
			}
		}
		_, _ = io.Copy(io.Discard, stderr)
	}()
	var url string
	select {
	case url = <-found:
	case <-time.After(30 * time.Second):
		t.Fatal("hrn mcp --http did not say where it serves")
	}

	post := func(auth, session, body string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
		req.Header.Set("Accept", "application/json")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		if session != "" {
			req.Header.Set("Mcp-Session-Id", session)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	initialize := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
	if resp := post("", "", initialize); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token: status %d, want 401", resp.StatusCode)
	}
	resp := post("Bearer "+token, "", initialize)
	resp.Body.Close()
	session := resp.Header.Get("Mcp-Session-Id")
	if resp.StatusCode != http.StatusOK || session == "" {
		t.Fatalf("initialize: status %d, session %q", resp.StatusCode, session)
	}
	resp = post("Bearer "+token, session, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	defer resp.Body.Close()
	var list struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Result.Tools {
		if tool.Name == "run" {
			return
		}
	}
	t.Fatalf("hrn's run tool is not offered over HTTP: %+v", list.Result.Tools)
}

func TestMCPHTTPBindsLocalhostAsTheLoopbackAddress(t *testing.T) {
	ln, err := listenLoopback("LocalHost:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if got := ln.Addr().(*net.TCPAddr).IP.String(); got != "127.0.0.1" {
		t.Fatalf("bound %s, want 127.0.0.1", got)
	}
	for _, addr := range []string{"[::1%1]:0", "[::]:0", "10.0.0.1:0"} {
		if ln, err := listenLoopback(addr); err == nil {
			ln.Close()
			t.Errorf("%s was accepted", addr)
		}
	}
}

func TestMCPHTTPExitsCleanlyWhenAskedToStop(t *testing.T) {
	token := strings.Repeat("c", 40)
	ln, err := listenLoopback("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	done := make(chan error, 1)
	go func() {
		done <- serveMCPHTTP(context.Background(), hrnmcp.NewServer(t.TempDir()), ln, token, "w")
	}()
	if err := update.StopMCP(context.Background(), addr, writeTokenFile(t, token+"\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("a requested stop ended with %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the server went on serving")
	}
	if err := ln.Close(); !errors.Is(err, net.ErrClosed) {
		t.Errorf("closing the listener again: %v; want it closed already", err)
	}
}

func TestAnUpdateCannotStopAServerWithARunningCall(t *testing.T) {
	token := strings.Repeat("c", 40)
	ln, err := listenLoopback("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr, file := ln.Addr().String(), writeTokenFile(t, token)
	started, release := make(chan struct{}), make(chan struct{})
	srv := mcp.NewServer(mcp.Implementation{Name: "slow", Version: "1"}, "")
	srv.AddTool(mcp.Tool{Name: "hold", Handler: func(context.Context, mcp.Call) (mcp.CallResult, error) {
		close(started)
		<-release
		return mcp.CallResult{Content: []mcp.Content{mcp.TextContent("finished")}}, nil
	}})
	served := make(chan error, 1)
	go func() { served <- serveMCPHTTP(context.Background(), srv, ln, token, "w") }()

	client := &http.Client{Timeout: 30 * time.Second}
	post := func(session, body string) (*http.Response, error) {
		req, err := http.NewRequest(http.MethodPost, "http://"+addr+mcp.HTTPPath, strings.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/json")
		if session != "" {
			req.Header.Set("Mcp-Session-Id", session)
		}
		return client.Do(req)
	}
	resp, err := post("", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{}}}`)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	answer := make(chan string, 1)
	go func() {
		r, err := post(resp.Header.Get("Mcp-Session-Id"), `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"hold"}}`)
		if err != nil {
			answer <- err.Error()
			return
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		answer <- string(b)
	}()
	select {
	case <-started:
	case <-time.After(30 * time.Second):
		t.Fatal("the call did not start")
	}
	if err := update.StopMCP(context.Background(), addr, file); err == nil || err.Error() != "1 call is running" {
		t.Errorf("a busy server: %v", err)
	}
	close(release)
	if got := <-answer; !strings.Contains(got, "finished") {
		t.Errorf("the running call was cut: %s", got)
	}
	for deadline := time.Now().Add(10 * time.Second); update.StopMCP(context.Background(), addr, file) != nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("an idle server refuses to stop")
		}
	}
	if err := <-served; err != nil {
		t.Errorf("ended with %v", err)
	}
}
