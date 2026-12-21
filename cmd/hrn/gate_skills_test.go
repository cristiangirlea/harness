package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/batch"
	"github.com/cristiangirlea/harness/internal/runlog"
)

// installClaudeShim puts the test binary first in PATH as claude, so no real one can start.
func installClaudeShim(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	dir, name := t.TempDir(), "claude"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	log := filepath.Join(dir, "started")
	t.Setenv("HRN_ZERO_PROVIDER_SHIM_LOG", log)
	return log
}

func TestRunAndBatchRefuseTheGateWithClaudeSkillsOn(t *testing.T) {
	for _, flags := range [][]string{{"--skills"}, {"--lean=false"}} {
		t.Setenv("HRN_HOME", t.TempDir())
		started := installClaudeShim(t)
		if code, err := cmdRun(append([]string{"-b", "claude", "--mode", "yolo", "--gate", "-C", t.TempDir()}, append(flags, "hello")...)); code == 0 {
			t.Errorf("%v: run ended with code 0 (%v)", flags, err)
		}
		recs, err := runlog.List(1)
		if err != nil || len(recs) != 1 || recs[0].Result.Status != agent.StatusError || !strings.Contains(recs[0].Result.Error, "skills must be off") {
			t.Errorf("%v: records = %+v (%v), want the gate refused", flags, recs, err)
		}
		if data, err := os.ReadFile(started); err == nil {
			t.Errorf("%v: the CLI started: %s", flags, data)
		}
	}

	t.Setenv("HRN_HOME", t.TempDir())
	started := installClaudeShim(t)
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "first"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	spec := filepath.Join(t.TempDir(), "batch.json")
	data, err := json.Marshal(map[string]any{"dir": repo, "backend": "claude", "mode": "yolo", "command_gate": true, "skills": true,
		"tasks": []any{map[string]string{"id": "one", "prompt": "x"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(spec, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, err := cmdBatch([]string{spec}); code == 0 {
		t.Errorf("batch ended with code 0 (%v)", err)
	}
	recs, _, err := batch.List()
	if err != nil || len(recs) != 1 || len(recs[0].Tasks) != 1 {
		t.Fatalf("batches = %+v (%v)", recs, err)
	}
	// A second attempt would only wait to be refused again.
	if got := recs[0].Tasks[0].Attempts; len(got) != 1 || !strings.Contains(got[0].Result.Error, "skills must be off") {
		t.Errorf("attempts = %+v, want one refusal", got)
	}
	if data, err := os.ReadFile(started); err == nil {
		t.Errorf("the CLI started for the batch: %s", data)
	}
}
