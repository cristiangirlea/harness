package gitenv

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cristiangirlea/harness/internal/nowindow"
)

// Overridable refuses a config key an environment variable cannot name on every system, so cannot turn off.
func Overridable(key string) error {
	if utf8.ValidString(key) {
		return nil
	}
	return fmt.Errorf("git config names %q, which hrn cannot turn off: its name is not valid UTF-8", key)
}

// ProgramsOff disables configured filters and hooks; filtered files may appear changed.
func ProgramsOff(dir string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "--no-optional-locks", "-c", "core.fsmonitor=false", "-C", dir, "config", "--name-only", "--get-regexp", `^(filter|hook)\.`)
	nowindow.Set(cmd)
	cmd.Env = append(WithoutRepoVars(os.Environ()), "GIT_NO_LAZY_FETCH=1", "LC_ALL=C")
	cmd.WaitDelay = 5 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	env := WithoutRepoVars(os.Environ())
	count := 0
	for _, kv := range env {
		key, value, _ := strings.Cut(kv, "=")
		if strings.EqualFold(key, "GIT_CONFIG_COUNT") {
			count, _ = strconv.Atoi(value)
			if count < 0 {
				count = 0
			}
		}
	}
	var off []string
	seen := map[string]bool{}
	for _, key := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		i := strings.LastIndex(key, ".")
		driver := key[:max(i, 0)]
		if !strings.Contains(driver, ".") || seen[driver] {
			continue
		}
		if err := Overridable(key); err != nil {
			return nil, err
		}
		seen[driver] = true
		settings := []string{"clean", "smudge", "process", "required"}
		if strings.HasPrefix(driver, "hook.") {
			settings = []string{"enabled"}
		}
		for _, setting := range settings {
			value := ""
			if setting == "required" || setting == "enabled" {
				value = "false"
			}
			off = append(off, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s.%s", count, driver, setting), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", count, value))
			count++
		}
	}
	return append(off, fmt.Sprintf("GIT_CONFIG_COUNT=%d", count)), nil
}
