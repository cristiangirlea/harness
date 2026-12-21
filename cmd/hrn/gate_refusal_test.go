package main

import (
	"encoding/json"
	"maps"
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

// installCLIShim puts the test binary first in PATH as an agent CLI, so no real one can start.
func installCLIShim(t *testing.T, name string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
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

func TestRunRefusesTheGateWithClaudeSkillsOn(t *testing.T) {
	for _, flags := range [][]string{{"--skills"}, {"--lean=false"}} {
		t.Setenv("HRN_HOME", t.TempDir())
		started := installCLIShim(t, "claude")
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
}

func TestBatchTriesATaskTheGateRefusesOnce(t *testing.T) {
	for _, tc := range []struct {
		name, backend string
		options       map[string]any
		want          string
	}{
		{"claude with skills on", "claude", map[string]any{"mode": "yolo", "skills": true}, "skills must be off"},
		{"claude in the default mode", "claude", nil, "--mode yolo"},
		{"codex in the default mode", "codex", nil, "--mode yolo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HRN_HOME", t.TempDir())
			started := installCLIShim(t, tc.backend)
			repo := t.TempDir()
			for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "first"}} {
				if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			spec := map[string]any{"dir": repo, "backend": tc.backend, "command_gate": true, "tasks": []any{map[string]string{"id": "one", "prompt": "x"}}}
			maps.Copy(spec, tc.options)
			data, err := json.Marshal(spec)
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(t.TempDir(), "batch.json")
			if err := os.WriteFile(file, data, 0o600); err != nil {
				t.Fatal(err)
			}
			if code, err := cmdBatch([]string{file}); code == 0 {
				t.Errorf("batch ended with code 0 (%v)", err)
			}
			recs, _, err := batch.List()
			if err != nil || len(recs) != 1 || len(recs[0].Tasks) != 1 {
				t.Fatalf("batches = %+v (%v)", recs, err)
			}
			// A second attempt would only wait to be refused again.
			if got := recs[0].Tasks[0].Attempts; len(got) != 1 || !strings.Contains(got[0].Result.Error, tc.want) {
				t.Errorf("attempts = %+v, want one refusal naming %q", got, tc.want)
			}
			if data, err := os.ReadFile(started); err == nil {
				t.Errorf("the CLI started: %s", data)
			}
		})
	}
}
