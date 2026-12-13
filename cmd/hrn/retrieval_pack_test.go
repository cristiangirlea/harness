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
	"runtime"
	"strings"
	"testing"
	"time"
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
	if marker := os.Getenv("TEST_PACK_STARTED"); marker != "" {
		if err := os.WriteFile(marker, []byte("started"), 0600); err != nil {
			os.Exit(5)
		}
	}
	switch mode {
	case "timeout", "stdout":
		if mode == "stdout" {
			fmt.Fprint(os.Stdout, strings.Repeat("x", maxPackReply+1))
		}
		time.Sleep(2 * time.Minute)
	case "error":
		fmt.Fprint(os.Stderr, "private-test")
		os.Exit(2)
	case "stderr":
		fmt.Fprint(os.Stderr, strings.Repeat("x", 8192))
	case "fake":
		fmt.Fprint(os.Stdout, "private-test")
		os.Exit(0)
	}
	os.Stdout.Write(packFixtureJSON(testPackOutput()))
	os.Exit(0)
}

func helperPack(mode string) func(context.Context, string) *exec.Cmd {
	return func(ctx context.Context, exe string) *exec.Cmd {
		cmd := packCommand(ctx, exe)
		cmd.Args[1] = "-test.run=^TestHelperPack$"
		cmd.Env = append(cmd.Environ(), "TEST_PACK_MODE="+mode)
		return cmd
	}
}

func TestRetrievalPackVerifiesBeforeWritingAndStopsTheChild(t *testing.T) {
	t.Setenv("TEST_PACK_PARENT", "private-test")
	args := testPackArgs(t)
	exe, pin := args[1], args[3]
	stage := t.TempDir()
	markers := t.TempDir()
	for _, key := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(key, stage)
	}
	clean := func(t *testing.T) {
		t.Helper()
		if files, err := os.ReadDir(stage); err != nil || len(files) != 0 {
			t.Errorf("staged files remain %v %v", files, err)
		}
	}
	for _, mode := range []string{"good", "error", "stdout", "stderr", "fake", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			var out bytes.Buffer
			ctx := t.Context()
			if mode == "timeout" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
			}
			marker := filepath.Join(markers, mode)
			run := func(ctx context.Context, exe string) *exec.Cmd {
				cmd := helperPack(mode)(ctx, exe)
				cmd.Env = append(cmd.Env, "TEST_PACK_STARTED="+marker)
				return cmd
			}
			start := time.Now()
			err := retrievalPack(ctx, args, bytes.NewReader(packFixtureJSON(testPackInput())), &out, run)
			if mode == "timeout" || mode == "stdout" {
				if b, e := os.ReadFile(marker); e != nil || string(b) != "started" || time.Since(start) >= 15*time.Second {
					t.Fatalf("helper did not start or stop promptly: %v %v", e, err)
				}
			}
			clean(t)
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
		clean(t)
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
	for _, status := range []string{"no match", "budget exhausted", "stale", "partial", "ambiguous"} {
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
	for _, bad := range [][]byte{append([]byte(`{"status":"stale",`), raw[1:]...), bytes.Replace(raw, []byte(`"body":true,`), nil, 1), append(bytes.Clone(raw), raw...), []byte("null"), bytes.Replace(raw, []byte(`"body":true`), []byte(`"body":true,"body":true`), 1), append(bytes.Repeat([]byte(" "), maxPackReply+1-len(raw)), raw...)} {
		if _, ok := req.verified(bad); ok {
			t.Errorf("accepted malformed reply of %d bytes", len(bad))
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
	items := data["items"].([]map[string]any)
	items[0]["id"], items[1]["id"] = items[1]["id"], items[0]["id"]
	if _, ok := req.verified(packFixtureJSON(data)); ok {
		t.Error("accepted valid IDs bound to the wrong files")
	}
	items[0]["id"], items[1]["id"] = items[1]["id"], items[0]["id"]
	data["rendered"] = first + "\np.go:2\nRead() string"
	data["digest"] = testPackHash(data["rendered"].(string))
	if _, ok := req.verified(packFixtureJSON(data)); ok {
		t.Fatal("wrong second label accepted")
	}
	items[1]["id"], items[1]["path"] = items[0]["id"], items[0]["path"]
	if _, ok := req.verified(packFixtureJSON(data)); ok {
		t.Error("accepted duplicate IDs")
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
	for _, idx := range []string{
		packIndex + strings.Repeat(" ", (2<<20)+1-len(packIndex)),
		`{"extra":` + strings.Repeat("[", 10) + "0" + strings.Repeat("]", 10) + `}`,
		strings.Replace(packIndex, `"symbols":`, `"symbols":[],"symbols":`, 1),
		strings.Replace(packIndex, `"symbols":`, `"Symbols":`, 1), strings.Replace(packIndex, `"documents":`, `"documents":[`+strings.Repeat("0,", 65536)+`1],"other":`, 1)} {
		data := testPackInput()
		data["index_sha256"], data["index"] = testPackHash(idx), base64.StdEncoding.EncodeToString([]byte(idx))
		if _, err := readPackInput(packFixtureJSON(data)); err == nil {
			t.Error("accepted ambiguous or unbounded index")
		}
	}
}

type packSignalWriter struct {
	io.Writer
	began chan struct{}
}

func (w packSignalWriter) Write(p []byte) (int, error) {
	close(w.began)
	return w.Writer.Write(p)
}

type packShortWriter struct{}

func (packShortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestRetrievalPackCancelsBlockedDeliveryAndCleansFirst(t *testing.T) {
	args := testPackArgs(t)
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	began := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var dir string
	run := func(ctx context.Context, exe string) *exec.Cmd {
		dir = filepath.Dir(exe)
		return helperPack("good")(ctx, exe)
	}
	done := make(chan error, 1)
	go func() {
		done <- retrievalPack(ctx, args, bytes.NewReader(packFixtureJSON(testPackInput())), packSignalWriter{writer, began}, run)
	}()
	select {
	case <-began:
	case err := <-done:
		t.Fatalf("returned before writing: %v", err)
	case <-time.After(15 * time.Second):
		t.Fatal("did not start delivery")
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Error("executable still staged at delivery")
	}
	cancel()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Errorf("blocked output: %v", err)
		}
	case <-time.After(time.Second):
		t.Error("failed to cancel blocked write")
		reader.Close()
		<-done
	}
	for _, sink := range []io.Writer{packShortWriter{}, writer} {
		reader.Close()
		if err := retrievalPack(t.Context(), args, bytes.NewReader(packFixtureJSON(testPackInput())), sink, run); err == nil {
			t.Error("output failure accepted")
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Error("staged binary remains")
		}
	}
}

func testPackArgs(t *testing.T) []string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	return []string{"--adamap", exe, "--sha256", fmt.Sprintf("%x", sha256.Sum256(b))}
}

func TestRetrievalPackLeavesReplacedStagingDirectoryAlone(t *testing.T) {
	parent := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, parent)
	}
	var sentinel string
	replace := func(ctx context.Context, exe string) *exec.Cmd {
		dir := filepath.Dir(exe)
		if err := os.Rename(dir, dir+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		sentinel = filepath.Join(dir, "sentinel")
		if err := os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
		return helperPack("good")(ctx, exe)
	}
	err := retrievalPack(t.Context(), testPackArgs(t), bytes.NewReader(packFixtureJSON(testPackInput())), io.Discard, replace)
	if b, readErr := os.ReadFile(sentinel); err == nil || string(b) != "keep" || readErr != nil {
		t.Fatalf("replacement was touched: %v %v", err, readErr)
	}
}

func TestRetrievalPackRunsFromARelativeTemporaryDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix TMPDIR")
	}
	args := testPackArgs(t)
	t.Chdir(t.TempDir())
	if err := os.Mkdir("staging", 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", "staging")
	if err := retrievalPack(t.Context(), args, bytes.NewReader(packFixtureJSON(testPackInput())), io.Discard, helperPack("good")); err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir("staging"); err != nil || len(files) != 0 {
		t.Errorf("unexpected staging contents %v %v", files, err)
	}
}

func TestRetrievalCorpusDigestKeepsItsOwnUsage(t *testing.T) {
	if err := runRetrieval([]string{"corpus-digest"}, io.Discard); err == nil || err.Error() != "usage: hrn retrieval corpus-digest FILE" {
		t.Errorf("usage changed %v", err)
	}
}
func TestRetrievalPackReportsRequestFailures(t *testing.T) {
	many := map[string]string{}
	for i := range 513 {
		many[fmt.Sprintf("p%d.go", i)] = ""
	}
	for _, tc := range []struct {
		key   string
		value any
		want  string
	}{
		{"index", nil, "missing index"},
		{"revision", testPackHash("old"), "stale source"},
		{"index_sha256", testPackHash("old"), "stale index"},
		{"sources", map[string]string{"p.go": strings.Repeat("x", 2<<20), "q.go": "y"}, "invalid request"},
		{"sources", many, "invalid request"},
	} {
		data := testPackInput()
		if tc.value == nil {
			delete(data, tc.key)
		} else {
			data[tc.key] = tc.value
		}
		if _, err := readPackInput(packFixtureJSON(data)); err == nil || err.Error() != "retrieval pack: "+tc.want {
			t.Errorf("%s: got %v, want %s", tc.key, err, tc.want)
		}
	}
}

func TestRetrievalPackPartialAndCompleteItems(t *testing.T) {
	input := testPackInput()
	index := strings.Replace(packIndex, `"symbols":[`, `"symbols":[{"id":"p/TestRead().","definition":{"path":"p.go"}},{"id":"p/Reader().","definition":{"path":"p.go"}},`, 1)
	input["index"], input["index_sha256"] = base64.StdEncoding.EncodeToString([]byte(index)), testPackHash(index)
	req, err := readPackInput(packFixtureJSON(input))
	if err != nil {
		t.Fatal(err)
	}
	data := testPackOutput()
	data["index_sha256"] = req.IndexSHA
	items := data["items"].([]map[string]any)
	verify := func(want bool) {
		t.Helper()
		if _, ok := req.verified(packFixtureJSON(data)); ok != want {
			t.Fatalf("expected valid=%t for %+v", want, data)
		}
	}
	data["status"], data["reason"] = "partial", "test unavailable"
	verify(true)
	items[0]["body"] = false
	verify(false)
	const signature = "p.go:2\nRead() string"
	items[0]["from"], items[0]["to"], items[0]["end"] = 16, 29, len(signature)
	data["rendered"], data["digest"], data["reason"] = signature, testPackHash(signature), "body exceeds budget"
	verify(true)
	items[0]["body"] = true
	verify(false)
	data["reason"] = "unknown"
	verify(false)
	data = testPackOutput()
	data["index_sha256"] = req.IndexSHA
	items = data["items"].([]map[string]any)
	text := packRendered
	for _, ref := range []struct {
		id, why string
		body    bool
	}{
		{"p/TestRead().", "referencing test", true},
		{"p/Reader().", "direct reference", false},
	} {
		item := testPackOutput()["items"].([]map[string]any)[0]
		item["id"], item["reason"], item["body"] = ref.id, ref.why, ref.body

		item["start"] = len(text) + 8
		if ref.body {
			text += "\n" + packRendered
		} else {
			text += "\n" + signature
			item["from"], item["to"] = 16, 29
		}
		item["end"] = len(text)
		items = append(items, item)
		data["items"], data["rendered"], data["digest"] = items, text, testPackHash(text)
		verify(true)
		item["body"] = !ref.body
		verify(false)
		item["body"], item["reason"] = ref.body, "target"
		verify(false)
		item["reason"] = ref.why
	}
}

func TestRetrievalPackFailsClosedWhenCleanupCannotFinish(t *testing.T) {
	args := testPackArgs(t)
	for _, mode := range []string{"replacement", "extra"} {
		t.Run(mode, func(t *testing.T) {
			parent := t.TempDir()
			for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
				t.Setenv(key, parent)
			}
			var sentinel string
			run := func(ctx context.Context, exe string) *exec.Cmd {
				sentinel = filepath.Join(filepath.Dir(exe), "extra")
				if mode == "replacement" {
					if err := os.Rename(exe, exe+".old"); err != nil {
						t.Fatal(err)
					}
					sentinel = exe
				}
				if err := os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
				return helperPack("good")(ctx, exe)
			}
			var out bytes.Buffer
			err := retrievalPack(t.Context(), args, bytes.NewReader(packFixtureJSON(testPackInput())), &out, run)
			if b, readErr := os.ReadFile(sentinel); err == nil || !strings.Contains(err.Error(), "cleanup failed") || out.Len() != 0 || string(b) != "keep" || readErr != nil {
				t.Fatalf("unexpected cleanup %v %v", err, readErr)
			}
		})
	}
}

func TestRetrievalPackDetectsDirectoryReplacementEvenWithOriginalBinary(t *testing.T) {
	parent := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, parent)
	}
	marker := filepath.Join(parent, "launched")
	var path string
	run := func(ctx context.Context, exe string) *exec.Cmd {
		path = exe
		dir := filepath.Dir(exe)
		if err := os.Rename(dir, dir+".saved"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(dir+".saved", filepath.Base(exe)), exe); err != nil {
			t.Fatal(err)
		}
		cmd := helperPack("good")(ctx, exe)
		cmd.Env = append(cmd.Env, "TEST_PACK_STARTED="+marker)
		return cmd
	}
	var out bytes.Buffer
	err := retrievalPack(t.Context(), testPackArgs(t), bytes.NewReader(packFixtureJSON(testPackInput())), &out, run)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Error("launched with a replaced directory")
	}
	if _, readErr := os.Stat(path); err == nil || out.Len() != 0 || readErr != nil {
		t.Fatalf("used a replacement directory %v %v", err, readErr)
	}
}

func TestRetrievalPackResolvesTemporarySymlinksBeforeParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix TMPDIR")
	}
	args := testPackArgs(t)
	base := t.TempDir()
	target := filepath.Join(base, "trusted")
	if err := os.MkdirAll(filepath.Join(target, "child"), 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(filepath.Join(target, "child"), link); err != nil {
		t.Fatal(err)
	}
	t.Chdir(base)
	run := func(ctx context.Context, exe string) *exec.Cmd {
		want, err := os.Stat(target)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.Stat(filepath.Dir(filepath.Dir(exe)))
		if err != nil || !os.SameFile(want, got) {
			t.Fatal("temporary directory resolved to the wrong parent")
		}
		return helperPack("good")(ctx, exe)
	}
	for _, tmp := range []string{"link/..", link + "/.."} {
		t.Setenv("TMPDIR", tmp)
		if err := retrievalPack(t.Context(), args, bytes.NewReader(packFixtureJSON(testPackInput())), io.Discard, run); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRetrievalPackHelperRequiresOptIn(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHelperPackMain$", "--")
	cmd.Env = append(cmd.Environ(), "TEST_PACK_MAIN=")
	if err := cmd.Run(); err != nil {
		t.Fatalf("unrequested pack dispatch: %v", err)
	}
}

func TestHelperPackMain(t *testing.T) {
	if os.Getenv("TEST_PACK_MAIN") != "1" || len(os.Args) < 3 || os.Args[2] != "--" {
		return
	}
	os.Args = append([]string{"hrn", "retrieval", "pack"}, os.Args[3:]...)
	main()
}

func fakeLargePack() int {
	input, err := io.ReadAll(os.Stdin)
	if err != nil || !bytes.Equal(input, packFixtureJSON(testPackInput())) {
		return 4
	}
	reply := packFixtureJSON(testPackOutput())
	if _, err := os.Stdout.Write(append(bytes.Repeat([]byte(" "), maxPackReply-len(reply)), reply...)); err != nil {
		return 5
	}
	return 0
}

func TestRetrievalPackCLIExitsWithAFullSharedPipe(t *testing.T) {
	args := testPackArgs(t)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	ctx, cancel := context.WithTimeout(t.Context(), packDeadline+10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[1], append([]string{"-test.run=^TestHelperPackMain$", "--"}, args...)...)
	cmd.Stdin = bytes.NewReader(packFixtureJSON(testPackInput()))
	cmd.Env = append(cmd.Environ(), "TEST_PACK_MAIN=1")
	cmd.Stdout, cmd.Stderr = writer, writer
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	writer.Close()
	var one [1]byte
	n, err := reader.Read(one[:])
	if n == 1 && one[0] == ' ' && runtime.GOOS != "windows" {
		_ = cmd.Process.Signal(os.Interrupt)
	}
	wait := cmd.Wait()
	if n != 1 || err != nil || one[0] != ' ' || ctx.Err() != nil || wait == nil || cmd.ProcessState.ExitCode() != 1 {
		t.Fatalf("reply or bounded exit failed: %d %q %v %v %v", n, one, err, wait, ctx.Err())
	}
}
