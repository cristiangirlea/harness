// Package runlog persists task.json, events.jsonl and result.json per run.
package runlog

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cristiangirlea/harness/internal/kernel"
	"github.com/cristiangirlea/harness/internal/owner"
	"github.com/cristiangirlea/harness/internal/retrieval"
	"github.com/cristiangirlea/harness/internal/route/table"
	"github.com/cristiangirlea/harness/internal/runpaths"
)

// Home is the record home.
func Home() string { return runpaths.Home() }

// ResolveHome returns the absolute record home or an error.
func ResolveHome() (string, error) { return runpaths.ResolveHome() }

// Root is the runs directory under Home.
func Root() string { return runpaths.Root() }

type RoutedBy = table.RoutedBy

// PluginBackend is reserved for plugin calls and must never name an agent backend.
const PluginBackend = "plugin"

type PluginRun struct {
	Name           string          `json:"name"`
	Version        string          `json:"version,omitempty"`
	Protocol       string          `json:"protocol,omitempty"`
	Capability     string          `json:"capability"`
	SHA256         string          `json:"sha256,omitempty"`
	Path           string          `json:"path,omitempty"`
	Installed      bool            `json:"installed,omitempty"`
	Input          json.RawMessage `json:"input,omitempty"`
	InputTruncated bool            `json:"input_truncated,omitempty"`
	// Reported holds evidence claimed by the plugin, separate from verified result evidence.
	Reported []kernel.Evidence `json:"reported_evidence,omitempty"`
}

const RecordVersion = 1

type Record struct {
	RecordVersion int    `json:"record_version,omitempty"`
	StartHead     string `json:"start_head,omitempty"`
	// Repo is the run's remote as host/path, never its URL; Branch is empty on a detached HEAD.
	Repo      string    `json:"repo,omitempty"`
	Branch    string    `json:"branch,omitempty"`
	RoutedBy  *RoutedBy `json:"routed_by,omitempty"`
	RouteNote string    `json:"route_note,omitempty"`
	ID        string    `json:"id"`
	// Owner is empty on records written before ownership; owner.Of reads that as the local user.
	Owner   string        `json:"owner,omitempty"`
	Backend string        `json:"backend"`
	Started time.Time     `json:"started"`
	Task    kernel.Task   `json:"task"`
	Result  kernel.Result `json:"result"`

	Continues string `json:"continues,omitempty"`
	// ContinueRoute records how a follow-up received prior context.
	ContinueRoute string `json:"continue_route,omitempty"`
	RecordError   string `json:"record_error,omitempty"`
	Done          bool   `json:"-"`

	Setup  *kernel.Setup `json:"setup,omitempty"`
	Plugin *PluginRun    `json:"plugin,omitempty"`
}

type Writer struct {
	gitRoot    string
	dir        string
	mu         sync.Mutex
	events     io.WriteCloser
	firstError error
	closeError error
	lostEvents int
	brokenLine bool
	rec        Record
}

// Create starts a run record.
func Create(backend string, task kernel.Task, setup *kernel.Setup) (*Writer, error) {
	return create(backend, task, setup, "", "", nil, "", nil)
}

// CreatePlugin starts a run record with bounded plugin input.
func CreatePlugin(task kernel.Task, run PluginRun) (*Writer, error) {
	if len(run.Input) > 256<<10 {
		run.Input = nil
		run.InputTruncated = true
	}
	run.Input = bytes.Clone(run.Input)
	run.Reported = slices.Clone(run.Reported)
	return create(PluginBackend, task, nil, "", "", nil, "", &run)
}

// CreateContinuing records a continuation.
func CreateContinuing(backend string, task kernel.Task, setup *kernel.Setup, continues string, routed ...*RoutedBy) (*Writer, error) {
	var by *RoutedBy
	if len(routed) > 0 {
		by = routed[0]
	}
	return create(backend, task, setup, continues, "", by, "", nil)
}

// RouteFreshHandover means a new session briefed from the record.
const RouteFreshHandover = "fresh_handover"

// CreateContinuingRoute records a route, empty for default.
func CreateContinuingRoute(backend string, task kernel.Task, setup *kernel.Setup, continues, route string, routed ...*RoutedBy) (*Writer, error) {
	var by *RoutedBy
	if len(routed) > 0 {
		by = routed[0]
	}
	return CreateRouted(backend, task, setup, continues, route, by, "")
}

// CreateRouted records route selection evidence alongside the task.
func CreateRouted(backend string, task kernel.Task, setup *kernel.Setup, continues, route string, routed *RoutedBy, note string) (*Writer, error) {
	return create(backend, task, setup, continues, route, routed, note, nil)
}

var createEventsFile = func(path string) (io.WriteCloser, error) {
	return os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
}

// Failed starts must leave no partial record.
func create(backend string, task kernel.Task, setup *kernel.Setup, continues, route string, routed *RoutedBy, note string, plugin *PluginRun) (w *Writer, err error) {
	if _, err := ResolveHome(); err != nil {
		return nil, err
	}
	id := NewID()
	dir := filepath.Join(Root(), id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
		}
	}()
	w = &Writer{dir: dir, rec: Record{RecordVersion: RecordVersion, ID: id, Owner: owner.Local(), Backend: backend, Started: time.Now(), Task: task, Continues: continues, ContinueRoute: route,
		Setup: setup, RouteNote: note, Plugin: plugin}}
	w.gitRoot, w.rec.StartHead = startGit(task.Dir)
	if w.gitRoot != "" {
		w.rec.Repo, w.rec.Branch = startRepo(w.gitRoot)
	}
	if routed != nil {
		by := *routed
		w.rec.RoutedBy = &by
	}
	if err := writeJSON(filepath.Join(dir, "task.json"), w.rec); err != nil {
		return nil, err
	}
	f, err := createEventsFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		return nil, err
	}
	w.events = f
	return w, nil
}

func (w *Writer) ID() string  { return w.rec.ID }
func (w *Writer) Dir() string { return w.dir }

// SetPluginReported saves the plugin's evidence for Close.
func (w *Writer) SetPluginReported(e []kernel.Evidence) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.rec.Plugin != nil {
		w.rec.Plugin.Reported = slices.Clone(e)
	}
}

// Event records whole events, skipping fragments.
func (w *Writer) Event(e kernel.Event) {
	if e.Partial {
		return
	}
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	data, err := json.Marshal(e)
	if err == nil {
		data = append(data, '\n')
		if w.brokenLine {
			// Isolate fragments to preserve the next complete event.
			data = append([]byte{'\n'}, data...)
		}
		var n int
		n, err = w.events.Write(data)
		if err == nil && n < len(data) {
			err = io.ErrShortWrite
		}
		if n > 0 {
			w.brokenLine = data[n-1] != '\n'
		}
	}
	if err != nil {
		if w.firstError == nil {
			w.firstError = err
		}
		w.lostEvents++
	}
}

// Err reports errors safely alongside Event and Close.
func (w *Writer) Err() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.errLocked()
}

// errLocked requires w.mu to be held.
func (w *Writer) errLocked() error {
	var eventErr error
	if w.firstError != nil {
		if w.lostEvents == 1 {
			eventErr = fmt.Errorf("1 event was not recorded: %w", w.firstError)
		} else {
			eventErr = fmt.Errorf("%d events were not recorded: %w", w.lostEvents, w.firstError)
		}
	}
	return errors.Join(eventErr, w.closeError)
}

// ResultWriteError distinguishes unsaved results from lost events.
type ResultWriteError struct {
	Err error
}

func (e *ResultWriteError) Error() string { return e.Err.Error() }
func (e *ResultWriteError) Unwrap() error { return e.Err }

// ResultNotSaved identifies an unsaved result after Close.
func ResultNotSaved(err error) bool {
	var saveErr *ResultWriteError
	return errors.As(err, &saveErr)
}

// CloseMessage distinguishes unsaved results from lost events.
func CloseMessage(err error) string {
	if ResultNotSaved(err) {
		return "saving run: " + err.Error()
	}
	return "run record incomplete: " + err.Error()
}

func (w *Writer) Close(res kernel.Result) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closeError = w.events.Close()
	if w.gitRoot != "" && w.rec.StartHead != "" {
		res.ChangedFiles, res.ChangedFilesTruncated, res.EndHead, res.Commits = changedFiles(w.gitRoot, w.rec.StartHead)
	}
	w.rec.Result = res
	recordErr := w.errLocked()
	if recordErr != nil {
		w.rec.RecordError = recordErr.Error()
	}
	err := writeJSON(filepath.Join(w.dir, "result.json"), w.rec)
	if err != nil {
		err = &ResultWriteError{Err: err}
	}
	return errors.Join(recordErr, err)
}

// NewID returns a sortable timestamp with random suffix.
func NewID() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return time.Now().Format(idTimeLayout) + "-" + hex.EncodeToString(b)
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

// List returns newest runs, capped by positive limit; no result means Done=false.
func List(limit int) ([]Record, error) {
	recs, _, err := list(time.Time{}, limit, nil)
	return recs, err
}

// ListFor is List of the runs v may read; others are skipped before they count toward limit.
func ListFor(v owner.Viewer, limit int) ([]Record, error) {
	recs, _, err := list(time.Time{}, limit, func(r Record) bool { return v.CanReadRecord(r.Owner, r.Task.Dir) })
	return recs, err
}

// LoadFor is Load behind the read decision; a run v may not read is reported as missing.
func LoadFor(v owner.Viewer, id string) (Record, error) {
	rec, err := Load(id)
	if err != nil {
		return rec, err
	}
	if !v.ReadRecord(id, rec.Owner, rec.Task.Dir) {
		return Record{}, fmt.Errorf("run %s: %w", id, os.ErrNotExist)
	}
	return rec, nil
}

// ListMatching lists up to limit runs keep accepts, newest first, opening only folders started since.
// The day of clock slack ListSince allows applies too; callers filter by recorded time.
func ListMatching(since time.Time, limit int, keep func(Record) bool) ([]Record, error) {
	recs, _, err := list(since, limit, keep)
	return recs, err
}

// ListSince lists recent runs and unreadable counts with a day of clock slack.
// Ids start with the local start time, so older ones are skipped unopened; callers filter by recorded time.
func ListSince(since time.Time) ([]Record, int, error) {
	return list(since, 0, nil)
}

const idTimeLayout = "20060102-150405"

// IDsSince yields recent run folder names newest first, including runs whose records cannot be loaded.
func IDsSince(since time.Time) (iter.Seq[string], error) {
	if _, err := ResolveHome(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(Root())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var cutoff time.Time
	if !since.IsZero() {
		cutoff = since.Add(-24 * time.Hour)
	}
	return func(yield func(string) bool) {
		for _, e := range slices.Backward(entries) {
			if e.IsDir() && !idBefore(e.Name(), cutoff) && !yield(e.Name()) {
				return
			}
		}
	}, nil
}

func list(since time.Time, limit int, keep func(Record) bool) (recs []Record, unreadable int, err error) {
	ids, err := IDsSince(since)
	if err != nil {
		return nil, 0, err
	}
	for id := range ids {
		rec, err := Load(id)
		if err != nil {
			unreadable++
			continue
		}
		if keep != nil && !keep(rec) {
			continue
		}
		recs = append(recs, rec)
		if limit > 0 && len(recs) == limit {
			break
		}
	}
	return recs, unreadable, nil
}

func idBefore(id string, t time.Time) bool {
	if t.IsZero() || len(id) < len(idTimeLayout) {
		return false
	}
	ts, err := time.ParseInLocation(idTimeLayout, id[:len(idTimeLayout)], time.Local)
	return err == nil && ts.Before(t)
}

// ErrInvalidID marks an id that cannot name a run folder.
var ErrInvalidID = errors.New("invalid run id")

// Reject run-directory traversal.
func validID(id string) error {
	if id == "" || strings.ContainsAny(id, `/\`) || id == "." || id == ".." {
		return fmt.Errorf("%w %q", ErrInvalidID, id)
	}
	return nil
}

func Load(id string) (Record, error) {
	home, err := ResolveHome()
	if err != nil {
		return Record{}, err
	}
	return LoadFrom(home, id)
}

// LoadFrom reads a run from the given record home.
func LoadFrom(home, id string) (Record, error) {
	if err := validID(id); err != nil {
		return Record{}, err
	}
	dir := filepath.Join(home, "runs", id)
	var rec Record
	if data, err := os.ReadFile(filepath.Join(dir, "result.json")); err == nil {
		rec.Done = true
		if err := json.Unmarshal(data, &rec); err != nil {
			return rec, err
		}
		rec.ID = id
		return rec, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return rec, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "task.json"))
	if err != nil {
		return rec, err
	}
	if err := json.Unmarshal(data, &rec); err != nil {
		return rec, err
	}
	rec.ID = id
	return rec, nil
}

func Events(id string) ([]kernel.Event, error) {
	if err := validID(id); err != nil {
		return nil, err
	}
	if _, err := ResolveHome(); err != nil {
		return nil, err
	}
	f, err := os.Open(filepath.Join(Root(), id, "events.jsonl"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []kernel.Event
	r := bufio.NewReader(f)
	checked, recoverBroken := false, false
	for {
		line, readErr := r.ReadBytes('\n')
		if readErr != nil && readErr != io.EOF {
			return out, readErr
		}
		if line = bytes.TrimSpace(line); len(line) != 0 {
			var e kernel.Event
			if err := json.Unmarshal(line, &e); err != nil {
				if !checked {
					// Skip broken lines only after a saved recording failure.
					rec, loadErr := Load(id)
					recoverBroken, checked = loadErr == nil && rec.RecordError != "", true
				}
				if !recoverBroken {
					return out, err
				}
			} else {
				out = append(out, e)
			}
		}
		if readErr == io.EOF {
			return out, nil
		}
	}
}

// ErrNoConversation marks a record with no saved API history.
var ErrNoConversation = errors.New("no saved conversation")

// LoadConversation returns a record and saved API history.
func LoadConversation(id string) (Record, kernel.Conversation, error) {
	var conv kernel.Conversation
	rec, err := Load(id)
	if err != nil {
		return rec, conv, err
	}
	data, err := os.ReadFile(filepath.Join(Root(), id, "messages.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return rec, conv, fmt.Errorf("run %s has no saved conversation: only api runs save one: %w", id, ErrNoConversation)
		}
		return rec, conv, err
	}
	if err := kernel.UnmarshalExact(data, &conv); err != nil {
		return rec, conv, err
	}
	// Missing results must not discard pre-execution pins.
	data, err = os.ReadFile(filepath.Join(Root(), id, "retrieval.json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return rec, conv, err
	}
	if err == nil {
		var saved *retrieval.Record
		if err := json.Unmarshal(data, &saved); err != nil {
			return rec, conv, fmt.Errorf("invalid persisted retrieval: %w", err)
		}
		if saved == nil {
			return rec, conv, fmt.Errorf("empty persisted retrieval")
		}
		if err := kernel.ValidateContinuationPin(saved, &conv); err != nil {
			return rec, conv, err
		}
		if !rec.Done {
			rec.Result.Retrieval = saved
		}
	} else if rec.Result.Retrieval != nil || conv.Retrieval != nil || (rec.Task.Retrieval != "" && rec.Task.Retrieval != "off") {
		return rec, conv, fmt.Errorf("persisted retrieval metadata missing")
	}
	if r := conv.Retrieval; r != nil {
		if rec.Done && rec.Result.Model != "" && rec.Result.Model != conv.Model {
			return rec, conv, fmt.Errorf("saved conversation differs from reported model")
		}
		o := rec.Task.Options
		original := rec.Task.OriginalPrompt
		if original == "" {
			original = rec.Task.Prompt
		}
		if r.OriginalPrompt != original {
			return rec, conv, fmt.Errorf("saved retrieval original task mismatch")
		}
		if rec.Backend != "api" || (o.Model != "" && o.Model != r.Scope.Model) || (o.Retrieval != "" && o.Retrieval != r.Mode) || (o.RetrievalTenant != "" && o.RetrievalTenant != r.Scope.TenantID) || (o.RetrievalProject != "" && o.RetrievalProject != r.Scope.ProjectID) || (o.RetrievalRevision != "" && o.RetrievalRevision != r.Scope.Revision) || (o.RetrievalVersion != "" && (r.Packet == nil || o.RetrievalVersion != r.Packet.VersionID)) {
			return rec, conv, fmt.Errorf("saved task differs from retrieval scope or mode")
		}
	}
	return rec, conv, kernel.ValidateContinuationPin(rec.Result.Retrieval, &conv)
}

// Chain returns runs oldest first and names any missing predecessor.
func Chain(id string) (chain []Record, missing string, err error) {
	seen := map[string]bool{}
	for next := id; next != ""; {
		if seen[next] {
			return nil, "", fmt.Errorf("run %s: its continue chain loops at %s", id, next)
		}
		seen[next] = true
		rec, err := Load(next)
		if err != nil {
			if next == id {
				return nil, "", err
			}
			if !errors.Is(err, os.ErrNotExist) {
				// Refuse broken history rather than silently dropping it.
				return nil, "", fmt.Errorf("run %s continues %s, which cannot be read: %w", id, next, err)
			}
			missing = next
			break
		}
		chain = append(chain, rec)
		next = rec.Continues
	}
	slices.Reverse(chain)
	return chain, missing, nil
}
