package gitenv

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestProgramsOffNamesEveryConfiguredFilterAndHook(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "filter.a.clean", "cat"},
		{"config", "hook.two words.command", "true"},
		{"config", "hook.two words.event", "post-index-change"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	off, err := ProgramsOff(dir)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, kv := range off {
		if name, key, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "GIT_CONFIG_KEY_") {
			keys = append(keys, key)
		}
	}
	for _, want := range []string{"filter.a.clean", "filter.a.smudge", "filter.a.process", "filter.a.required", "hook.two words.enabled"} {
		if !slices.Contains(keys, want) {
			t.Errorf("%s is not turned off: %q", want, keys)
		}
	}

	config := filepath.Join(dir, ".git", "config")
	data, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, append(data, "[hook \"a\xffb\"]\n\tcommand = true\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	if off, err := ProgramsOff(dir); err == nil {
		t.Errorf("a name that cannot be overridden was accepted: %q", off)
	}
}
