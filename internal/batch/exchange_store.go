package batch

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"

	"github.com/cristiangirlea/harness/internal/runlog"
	"github.com/cristiangirlea/harness/internal/ws"
)

type exchangeJournal struct {
	Version int             `json:"version,omitempty"`
	Scope   exchangeScope   `json:"scope,omitempty"`
	Events  []exchangeEvent `json:"events,omitempty"`
	Stopped string          `json:"stopped,omitempty"`
}

type exchangeRecord struct {
	Journal exchangeJournal `json:"journal,omitempty"`
	Digest  string          `json:"digest,omitempty"`
}

func (x exchange) path() string {
	return filepath.Join(runlog.Home(), "exchanges", digest([]byte(x.scope.Batch))+".json")
}

func (j exchangeJournal) encode() ([]byte, error) {
	body, err := json.Marshal(j)
	if err != nil {
		return nil, err
	}
	return json.Marshal(exchangeRecord{j, digest(body)})
}

func (x exchange) load(root *os.Root, name string) (exchangeJournal, error) {
	var empty exchangeJournal
	info, err := root.Lstat(name)
	if err != nil {
		return empty, err
	}
	if !info.Mode().IsRegular() || !gateTempPermissionsSafe(info) {
		return empty, errExchange
	}
	f, err := root.Open(name)
	if err != nil {
		return empty, err
	}
	defer f.Close()
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	var record exchangeRecord
	if err != nil || len(data) > limit || json.Unmarshal(data, &record) != nil || record.Journal.Version != exchangeVersion || record.Journal.Scope != x.scope {
		return empty, errExchange
	}
	canonical, err := record.Journal.encode()
	if err != nil || !bytes.Equal(data, canonical) {
		return empty, errExchange
	}
	return record.Journal, nil
}

// Windows does not support File.Sync on directories.
func syncExchangeDir(dir *os.Root) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

var syncExchangeJournal = syncExchangeDir

// Publish a single bounded journal. A crash before rename leaves only an ignored partial.
func (j exchangeJournal) save(root *os.Root, name string) error {
	data, err := j.encode()
	if err != nil {
		return err
	}
	return publishExchange(root, name, data, len(j.Events) == 0 && j.Stopped == "")
}

func publishExchange(root *os.Root, name string, data []byte, create bool) error {
	tmp := rand.Text() + ".partial"
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if create {
		err = root.Link(tmp, name)
	} else {
		// A scanner that has the journal open makes Windows refuse the rename for a moment.
		err = whenFree(func() error { return saveRename(root, tmp, name) })
	}
	if err != nil {
		return err
	}
	return syncExchangeJournal(root)
}

// A busy cross-process lease is retriable. Serialize callbacks within this supervisor.
var exchangeMu sync.Mutex

func (x exchange) apply(r exchangeRequest) (exchangeResult, error) {
	exchangeMu.Lock()
	defer exchangeMu.Unlock()
	var empty exchangeResult
	if !x.scope.valid() {
		return empty, errExchange
	}
	home, err := filepath.EvalSymlinks(runlog.Home())
	if err != nil || !filepath.IsAbs(home) {
		return empty, errExchange
	}
	dir := filepath.Join(home, "exchanges")
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return empty, err
	}
	info, err := os.Lstat(dir)
	if err != nil || !gateTempPermissionsSafe(info) || !samePreviewDir(dir, info) {
		return empty, errExchange
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return empty, err
	}
	defer root.Close()
	name := filepath.Base(x.path())
	release, busy, err := ws.LockFile(filepath.Join(dir, name+".lock"), "exchange")
	if err != nil || busy != "" {
		return empty, errExchange
	}
	defer release()
	if !samePreviewDir(dir, info) {
		return empty, errExchange
	}
	j, err := x.load(root, name)
	if r.action == "start" && os.IsNotExist(err) {
		if x.stopped() != "" || r.actor != (exchangeMember{}) || r.snapshot != "" || len(r.data) != 0 {
			return empty, errExchange
		}
		parent, err := os.OpenRoot(home)
		if err != nil {
			return empty, err
		}
		if err = errors.Join(syncExchangeDir(parent), parent.Close()); err != nil {
			return empty, err
		}
		j = exchangeJournal{Version: exchangeVersion, Scope: x.scope}
		return empty, j.save(root, name)
	}
	if err != nil {
		return empty, err
	}
	if j.Stopped != "" || x.committed != nil && !slices.Equal(*x.committed, j.Events) {
		return empty, errExchange
	}
	stop := func(reason string) (exchangeResult, error) {
		j.Stopped = reason
		if err := j.save(root, name); err != nil {
			return empty, err
		}
		return empty, errExchange
	}
	if reason := x.stopped(); reason != "" {
		return stop(reason)
	}
	switch r.action {
	case "start":
		return empty, errExchange
	case "cancel", "close", "view":
		if r.actor != (exchangeMember{}) || r.snapshot != "" || len(r.data) != 0 {
			return empty, errSubmission
		}
		if r.action != "view" {
			j.Stopped = r.action
			return empty, j.save(root, name)
		}
	}
	state, err := x.replay(j.Events)
	if err != nil {
		return stop("unavailable")
	}
	var result exchangeResult
	if r.action == "view" {
		result.Suggestions, result.Reports = state.suggestions, state.reports
	} else {
		result, err = state.step(x, r)
		if err != nil {
			return empty, err
		}
	}
	if reason := x.stopped(); reason != "" {
		return stop(reason)
	}
	if len(state.events) != len(j.Events) {
		j.Events = state.events
		err = j.save(root, name)
	} else {
		// A previous publication may have succeeded without a durable acknowledgement.
		err = syncExchangeJournal(root)
	}
	if err != nil {
		return empty, err
	}
	if reason := x.stopped(); reason != "" {
		return stop(reason)
	}
	if x.committed != nil {
		*x.committed = slices.Clone(j.Events)
	}
	return result, nil
}
