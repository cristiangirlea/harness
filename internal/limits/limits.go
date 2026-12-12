// Package limits stores remembered usage-limit windows.
package limits

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cristiangirlea/harness/internal/kernel"
	"github.com/cristiangirlea/harness/internal/runlog"
)

// Atomic writes prevent partial reads; lost updates cost a limited start.
const fileName = "limits.json"

var mu sync.RWMutex

type entry struct {
	Until        time.Time `json:"until"`
	Reason       string    `json:"reason,omitempty"`
	Model        string    `json:"model,omitempty"`
	DefaultModel bool      `json:"default_model,omitempty"`
}

func path() string { return filepath.Join(runlog.Home(), fileName) }

// Retry Windows sharing conflicts.
func retry(f func() error) error {
	var err error
	for i := 0; i < 20; i++ {
		if err = f(); err == nil || errors.Is(err, fs.ErrNotExist) {
			return err
		}
		time.Sleep(25 * time.Millisecond)
	}
	return err
}

// Caller holds mu; unreadable state costs a limited start.
func load() map[string]entry {
	var data []byte
	if retry(func() (err error) { data, err = os.ReadFile(path()); return err }) != nil {
		return map[string]entry{}
	}
	var m map[string]entry
	if json.Unmarshal(data, &m) != nil || m == nil {
		return map[string]entry{}
	}
	return m
}

// Note persists a known limit reset.
func Note(backend string, res kernel.Result) error {
	return NoteAccount(backend, "", res, "")
}

func NoteAccount(backend, account string, res kernel.Result, requestedModel string) error {
	if res.Status != kernel.StatusLimited || res.LimitResets.IsZero() {
		return nil
	}
	mu.Lock()
	defer mu.Unlock()
	m := load()
	now := time.Now()
	for name, e := range m {
		if !e.Until.After(now) {
			delete(m, name)
		}
	}
	key := accountKey(backend, account)
	e := entry{Until: res.LimitResets, Reason: res.Error, Model: res.LimitModel}
	if e.Model != "" {
		key += "#" + strings.ToLower(e.Model)
		e.DefaultModel = requestedModel == "" || m[key].DefaultModel
	}
	m[key] = e
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path(), data)
}

func writeFile(name string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(name), fileName+".*")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = retry(func() error { return os.Rename(f.Name(), name) })
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// Until returns a reset or zero, bounding implausibly long diversions.
func Until(backend string, now time.Time) time.Time {
	return UntilAccount(backend, "", now)
}

func UntilAccount(backend, account string, now time.Time) time.Time {
	mu.RLock()
	m := load()
	mu.RUnlock()
	return m[accountKey(backend, account)].validUntil(now)
}

// UntilModel returns the last applicable reset for the requested model.
func UntilModel(backend, account, model string, now time.Time) time.Time {
	mu.RLock()
	m := load()
	mu.RUnlock()
	key := accountKey(backend, account)
	until := m[key].validUntil(now)
	model = strings.ToLower(model)
	for k, e := range m {
		if e.Model == "" || !strings.HasPrefix(k, key+"#") {
			continue
		}
		if model == "" && e.DefaultModel || model != "" && strings.Contains(model, strings.ToLower(e.Model)) {
			if reset := e.validUntil(now); reset.After(until) {
				until = reset
			}
		}
	}
	return until
}

func (e entry) validUntil(now time.Time) time.Time {
	if e.Until.After(now) && !e.Until.After(now.Add(kernel.MaxLimitWindow)) {
		return e.Until
	}
	return time.Time{}
}

func accountKey(backend, account string) string {
	if account == "" {
		return backend
	}
	return backend + "@" + account
}

// Status describes a limit or returns "", naming the file for early-reset cleanup.
func Status(backend string, now time.Time) string {
	until := Until(backend, now)
	if until.IsZero() {
		return ""
	}
	return fmt.Sprintf("at its usage limit until %s, as remembered in %s (delete it if the limit has lifted)", when(until), path())
}

type ModelLimit struct {
	Model   string    `json:"model"`
	Until   time.Time `json:"until"`
	Account string    `json:"account,omitempty"`
}

func ModelLimits(backend string, now time.Time) []ModelLimit {
	mu.RLock()
	m := load()
	mu.RUnlock()
	var found []ModelLimit
	for key, e := range m {
		if e.Model == "" {
			continue
		}
		scope, _, _ := strings.Cut(key, "#")
		name, account, _ := strings.Cut(scope, "@")
		if until := e.validUntil(now); name == backend && !until.IsZero() {
			found = append(found, ModelLimit{Model: e.Model, Until: until.UTC(), Account: account})
		}
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].Account != found[j].Account {
			return found[i].Account < found[j].Account
		}
		return found[i].Model < found[j].Model
	})
	return found
}

func (l ModelLimit) String() string {
	line := l.Model + " limit until " + when(l.Until)
	if l.Account != "" {
		return l.Account + ": " + line
	}
	return line
}

func when(t time.Time) string { return t.Local().Format("Jan 2 15:04") }
