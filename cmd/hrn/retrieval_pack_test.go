package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cristiangirlea/harness/internal/nowindow"
)

func TestRetrievalPackRequiresAnExplicitExecutablePin(t *testing.T) {
	var out bytes.Buffer
	for _, args := range [][]string{{"pack"}, {"pack", "--adamap", "tool"}, {"pack", "--unknown", "private-test"}} {
		if err := runRetrieval(args, &out); err == nil || !strings.Contains(err.Error(), "--sha256") || strings.Contains(err.Error(), "private-test") || out.Len() != 0 {
			t.Errorf("wrong usage: %v %q", err, out.String())
		}
	}
}

const packSource = "package p\r\nfunc Read() string { return \"café\" }\r\n"
const packIndex = `{"tool":{"name":"fixture"},"documents":[{"path":"p.go"}],"symbols":[{"id":"p/Read().","kind":"Function","display_name":"Read","definition":{"path":"p.go","range":{}}}]}`
const packRendered = "p.go:2\nfunc Read() string { return \"café\" }"

func testPackHash(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func testPackInput() map[string]any {
	return map[string]any{
		"version": 1, "task": "Read", "bytes": 512, "tokens": 128,
		"revision":     testPackHash("p.go\x00" + packSource + "\x00"),
		"index_sha256": testPackHash(packIndex), "index": base64.StdEncoding.EncodeToString([]byte(packIndex)),
		"sources": map[string]string{"p.go": packSource},
	}
}

func testPackOutput() map[string]any {
	return map[string]any{
		"version": 1, "revision": testPackHash("p.go\x00" + packSource + "\x00"), "index_sha256": testPackHash(packIndex),
		"status": "complete", "reason": "", "rendered": packRendered, "digest": testPackHash(packRendered),
		"items": []map[string]any{{
			"id": "p/Read().", "path": "p.go", "reason": "target", "first": 2, "last": 2,
			"from": 11, "to": len(packSource) - 2, "start": 7, "end": len(packRendered), "body": true,
			"source_digest": testPackHash(packSource),
		}},
	}
}

func packFixtureJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return append(b, '\n')
}

func TestHelperPack(t *testing.T) {
	mode := os.Getenv("TEST_PACK_MODE")
	if mode == "" {
		return
	}
	raw, err := io.ReadAll(os.Stdin)
	if err != nil || !bytes.Equal(raw, packFixtureJSON(testPackInput())) || os.Getenv("TEST_PACK_PARENT") != "" {
		os.Exit(4)
	}
	switch mode {
	case "timeout":
		time.Sleep(2 * time.Minute)
	case "error":
		fmt.Fprint(os.Stderr, "private-test")
		os.Exit(2)
	case "stderr":
		fmt.Fprint(os.Stderr, strings.Repeat("x", 8192))
	case "stdout":
		fmt.Fprint(os.Stdout, strings.Repeat("x", 2<<20))
	case "fake":
		fmt.Fprint(os.Stdout, "private-test")
		os.Exit(0)
	}
	os.Stdout.Write(packFixtureJSON(testPackOutput()))
	os.Exit(0)
}

func helperPack(mode string) func(context.Context, string) *exec.Cmd {
	return func(ctx context.Context, exe string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestHelperPack$")
		nowindow.Set(cmd)
		cmd.Env = []string{"TEST_PACK_MODE=" + mode}
		return cmd
	}
}

func TestRetrievalPackVerifiesBeforeWritingAndStopsTheChild(t *testing.T) {
	t.Setenv("TEST_PACK_PARENT", "private-test")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	pin := fmt.Sprintf("%x", sha256.Sum256(b))
	args := []string{"--adamap", exe, "--sha256", pin}
	for _, mode := range []string{"good", "error", "stdout", "stderr", "fake", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			var out bytes.Buffer
			ctx := t.Context()
			if mode == "timeout" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 2*time.Second)
				defer cancel()
			}
			err := retrievalPack(ctx, args, bytes.NewReader(packFixtureJSON(testPackInput())), &out, helperPack(mode))
			if mode == "good" {
				var got map[string]any
				if err != nil || json.Unmarshal(out.Bytes(), &got) != nil || !bytes.Equal(packFixtureJSON(got), packFixtureJSON(testPackOutput())) {
					t.Fatalf("unexpected result %v %q", err, out.String())
				}
			} else if err == nil || out.Len() != 0 || strings.Contains(err.Error(), "private-test") {
				t.Fatalf("unsafe failure: %v, %d bytes", err, out.Len())
			}
			if mode == "timeout" && ctx.Err() == nil {
				t.Fatal("did not reach deadline")
			}
		})
	}
	for _, args := range [][]string{
		{"--adamap", exe, "--sha256", testPackHash("wrong")},
		{"--adamap", filepath.Join(t.TempDir(), "missing"), "--sha256", pin},
		{"--adamap", "relative", "--sha256", pin},
		{"--adamap", t.TempDir(), "--sha256", pin},
	} {
		unexpected := func(context.Context, string) *exec.Cmd { t.Fatal("launched without a valid pin"); return nil }
		if err := retrievalPack(t.Context(), args, bytes.NewReader(packFixtureJSON(testPackInput())), io.Discard, unexpected); err == nil {
			t.Fatal("invalid pin accepted")
		}
	}
}

func TestRetrievalPackRefusesInvalidOrStaleRequests(t *testing.T) {
	for key, value := range map[string]any{
		"version": 2, "revision": testPackHash("wrong"), "index_sha256": testPackHash("wrong"),
		"task": strings.Repeat("x", 4097), "bytes": 65537, "tokens": 0, "index": "invalid!", "sources": map[string]string{},
		"repo": "private-test",
	} {
		data := testPackInput()
		data[key] = value
		if _, err := readPackInput(packFixtureJSON(data)); err == nil {
			t.Errorf("%s accepted", key)
		}
	}
	raw := packFixtureJSON(testPackInput())
	for _, bad := range [][]byte{
		append([]byte(`{"task":"private-test",`), raw[1:]...),
		append([]byte(`{"TASK":"private-test",`), raw[1:]...),
		append([]byte(`{"task":null,`), raw[1:]...),
		bytes.Replace(raw, []byte("Read"), []byte(`\udc00`), 1), append(bytes.Clone(raw), raw...),
		append(bytes.Repeat([]byte(" "), 8<<20), raw...),
	} {
		if _, err := readPackInput(bad); err == nil {
			t.Fatal("invalid request accepted")
		}
	}
	for _, p := range []string{"../p.go", "/p.go", "a/../p.go", "p\\q.go", "C:/p.go", "p\x00.go"} {
		data := testPackInput()
		data["sources"] = map[string]string{p: packSource}
		data["revision"] = testPackHash(p + "\x00" + packSource + "\x00")
		if _, err := readPackInput(packFixtureJSON(data)); err == nil {
			t.Errorf("path %q accepted", p)
		}
	}
}

func TestRetrievalPackRequiresExactEvidenceAndCoverage(t *testing.T) {
	req, err := readPackInput(packFixtureJSON(testPackInput()))
	if err != nil {
		t.Fatal(err)
	}
	check := func(data map[string]any, valid bool) {
		t.Helper()
		if _, ok := req.verified(packFixtureJSON(data)); ok != valid {
			t.Fatalf("valid=%t for %+v", ok, data)
		}
	}
	for key, value := range map[string]any{
		"version": 2, "revision": testPackHash("wrong"), "index_sha256": testPackHash("wrong"),
		"digest": testPackHash("wrong"), "status": "stale", "reason": "private-test",
		"items": nil, "extra": "private-test",
	} {
		data := testPackOutput()
		data[key] = value
		check(data, false)
	}
	for key, value := range map[string]any{
		"path": "private-test", "from": -1, "to": 1 << 30, "start": 1, "end": 1 << 30, "first": 1, "last": 42,
		"source_digest": testPackHash("wrong"), "id": "not-in-index", "reason": "private-test",
	} {
		data := testPackOutput()
		item := data["items"].([]map[string]any)[0]
		item[key] = value
		check(data, false)
	}
	for _, rendered := range []string{"private" + packRendered[7:], strings.Replace(packRendered, "Read", "Fake", 1), packRendered + "private-test"} {
		data := testPackOutput()
		data["rendered"] = rendered
		data["digest"] = testPackHash(rendered)
		check(data, false)
	}
	for _, status := range []string{"no match", "budget exhausted", "partial", "ambiguous"} {
		data := testPackOutput()
		data["status"] = status
		data["rendered"] = ""
		data["digest"] = testPackHash("")
		data["items"] = []any{}
		if status == "partial" {
			data["reason"] = "declaration unavailable"
		}
		if status == "ambiguous" {
			data["reason"] = "incomplete alternatives"
		}
		check(data, true)
	}
	data := testPackOutput()
	raw := packFixtureJSON(data)
	for _, bad := range [][]byte{append([]byte(`{"status":"stale",`), raw[1:]...), bytes.Replace(raw, []byte(`"body":true,`), nil, 1), append(bytes.Clone(raw), raw...), []byte("null")} {
		if _, ok := req.verified(bad); ok {
			t.Errorf("accepted malformed reply %s", bad)
		}
	}
	req.Bytes = 1
	check(data, false)
	req.Bytes = 512
	req.Tokens = 1
	check(data, false)
}

func TestRetrievalPackVerifiesAdditionalItemsAndRejectsBadLabels(t *testing.T) {
	raw := testPackInput()
	index := strings.Replace(packIndex, `"documents":[`, `"documents":[{"path":"q.go"},`, 1)
	index = strings.Replace(index, `"symbols":[`, `"symbols":[{"id":"q/Read().","definition":{"path":"q.go"}},`, 1)
	raw["index_sha256"] = testPackHash(index)
	raw["index"] = base64.StdEncoding.EncodeToString([]byte(index))
	raw["sources"] = map[string]string{"p.go": packSource, "q.go": packSource}
	raw["revision"] = testPackHash("p.go\x00" + packSource + "\x00q.go\x00" + packSource + "\x00")
	req, err := readPackInput(packFixtureJSON(raw))
	if err != nil {
		t.Fatal(err)
	}
	const first = "p.go:2\nRead() string"
	const text = first + "\nq.go:2\nRead() string"
	data := testPackOutput()
	data["status"], data["rendered"], data["digest"] = "ambiguous", text, testPackHash(text)
	data["revision"], data["index_sha256"] = req.Revision, req.IndexSHA
	data["items"] = []map[string]any{}
	for i, key := range []string{"p", "q"} {
		item := testPackOutput()["items"].([]map[string]any)[0]
		item["reason"], item["body"] = "alternative", false
		item["path"], item["id"] = key+".go", key+"/Read()."
		item["from"], item["to"] = 16, 29
		item["start"], item["end"] = i*(len(first)+1)+7, i*(len(first)+1)+len(first)
		data["items"] = append(data["items"].([]map[string]any), item)
	}
	if _, ok := req.verified(packFixtureJSON(data)); !ok {
		t.Fatal("valid alternatives rejected")
	}
	data["rendered"] = first + "\np.go:2\nRead() string"
	data["digest"] = testPackHash(data["rendered"].(string))
	if _, ok := req.verified(packFixtureJSON(data)); ok {
		t.Fatal("wrong second label accepted")
	}
}

func TestRetrievalPackStopsWaitingForInputOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	reader, writer := io.Pipe()
	defer writer.Close()
	defer reader.Close()
	cancel()
	err := retrievalPack(ctx, []string{"--adamap", os.Args[0], "--sha256", testPackHash("pin")}, reader, io.Discard, packCommand)
	if err != context.Canceled {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestRetrievalPackChecksTheIndexBudgetBeforeLoadingSymbols(t *testing.T) {
	for _, idx := range []string{strings.Replace(packIndex, `"symbols":`, `"symbols":[],"symbols":`, 1),
		strings.Replace(packIndex, `"symbols":`, `"Symbols":`, 1), strings.Replace(packIndex, `"documents":`, `"documents":[`+strings.Repeat("0,", 65536)+`1],"other":`, 1)} {
		data := testPackInput()
		data["index_sha256"], data["index"] = testPackHash(idx), base64.StdEncoding.EncodeToString([]byte(idx))
		if _, err := readPackInput(packFixtureJSON(data)); err == nil {
			t.Error("accepted ambiguous or unbounded index")
		}
	}
}
