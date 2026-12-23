package batch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/cristiangirlea/harness/internal/flow"
	"github.com/cristiangirlea/harness/internal/owner"
	"github.com/cristiangirlea/harness/internal/runlog"
	"github.com/cristiangirlea/harness/internal/ws"
)

// PairReport holds historical receipts only. A current verdict needs fresh verification.
type PairReport struct {
	Version     int            `json:"version,omitempty"`
	Capability  string         `json:"capability,omitempty"`
	Batch       Result         `json:"batch,omitempty"`
	Status      string         `json:"status,omitempty"`
	Sharing     bool           `json:"sharing,omitempty"`
	PeerBytes   [2]int         `json:"peer_bytes,omitempty"`
	Snapshots   [2]string      `json:"snapshots,omitempty"`
	Omitted     [2]int         `json:"omitted,omitempty"`
	Suggestions map[int]string `json:"suggestions,omitempty"`
	Checks      []Verification `json:"checks,omitempty"`
}

type pairRun struct {
	group  pairGroup
	repo   pairRepo
	x      exchange
	report PairReport
	flow   *flow.Writer
	notify func(Event)
}

func (p *pairRun) event(kind, task string) {
	p.flow.Emit(flow.Event{Step: kind + task, Parent: BatchStep, Kind: flow.KindInfo, Status: flow.StatusOK, Name: kind, Task: task})
	if p.notify != nil {
		p.notify(Event{Kind: kind, Task: task})
	}
}

func (p *pairRun) allowed(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.x.stopped() != "" {
		return errExchange
	}
	return nil
}

func (p *pairRun) guard(ctx context.Context) error {
	if err := p.allowed(ctx); err != nil {
		return err
	}
	_, err := p.x.apply(exchangeRequest{action: "view"})
	return err
}

// Cooperate admits only two built-in, offline workers and an explicitly trusted external check.
func Cooperate(ctx context.Context, path string, opt VerifyOptions, notify func(Event)) (PairReport, error) {
	return cooperate(ctx, path, opt, notify, nil)
}

func cooperate(ctx context.Context, path string, opt VerifyOptions, notify func(Event), now func() time.Time) (PairReport, error) {
	var empty PairReport
	raw, err := readPair(path)
	if err != nil {
		return empty, err
	}
	g, err := parsePair(raw, opt)
	if err != nil {
		return empty, err
	}
	ctx, cancel := context.WithDeadline(ctx, time.Unix(g.Deadline, 0))
	defer cancel()
	if err = ctx.Err(); err != nil {
		return empty, err
	}
	git, err := newAgentGit(ctx, g.Batch.Dir)
	if err != nil {
		return empty, err
	}
	defer git.close()
	p := pairRun{group: g, repo: pairRepo{git: git}, notify: notify}
	if err = p.repo.prepare(ctx, g, opt); err != nil {
		return empty, err
	}
	common := p.repo.inputs.Repository
	scope, current := g.access(path, raw, common)
	p.x = fixtureExchange(g, scope, current)
	p.x.committed = new([]exchangeEvent)
	p.x.now = now
	r := Result{ID: g.ID, Owner: g.Owner, Started: time.Now(), Dir: p.repo.inputs.Root, Base: g.Base, Parallel: 2, Ownership: OwnershipClaim}
	for _, t := range g.Batch.Tasks {
		release, busy, err := ws.LockFile(filepath.Join(common, fmt.Sprintf("hrn-fixture-%d.lock", t.Issue)), "offline pair "+g.ID)
		if err != nil || busy != "" {
			return empty, errors.New("fixture issue unavailable")
		}
		defer release()
		r.Tasks = append(r.Tasks, TaskResult{ID: t.ID, Prompt: "Offline format fixture", Branch: "hrn/" + t.ID, Status: StatusRunning})
	}
	for _, name := range []string{filepath.Join(batchesDir(), r.ID+".json"), p.x.path() + ".result", p.x.path() + ".flow"} {
		if _, err = os.Lstat(name); !os.IsNotExist(err) {
			return empty, errors.New("batch ID unavailable")
		}
	}
	if _, err = p.x.apply(exchangeRequest{action: "start"}); err != nil {
		return empty, err
	}
	if err = reservePair(r); err != nil {
		return empty, err
	}
	p.report = PairReport{Version: 1, Capability: pairCapability, Batch: r, Sharing: g.Sharing}
	name := p.x.path() + ".flow"
	f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return empty, err
	}
	if err = f.Close(); err != nil {
		return empty, err
	}
	p.flow, err = flow.Open(name, flow.Event{Batch: r.ID, Owner: r.Owner})
	if err != nil {
		return empty, err
	}
	p.flow.Emit(flow.Event{Step: BatchStep, Kind: flow.KindBatch, Status: flow.StatusStarted, Name: r.ID})
	err = p.execute(ctx, opt)
	return p.finish(ctx, err)
}

// Case aliases on a case-insensitive filesystem must never replace a different batch.
func reservePair(r Result) error {
	if err := os.MkdirAll(batchesDir(), 0700); err != nil {
		return err
	}
	root, err := os.OpenRoot(batchesDir())
	if err != nil {
		return err
	}
	defer root.Close()
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return publishExchange(root, r.ID+".json", data, true)
}

func (p *pairRun) phase(ctx context.Context, input [2]fixtureInput) ([2]fixtureAnswer, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.group.PhaseSeconds)*time.Second)
	defer cancel()
	var out [2]fixtureAnswer
	if _, err := p.x.apply(exchangeRequest{action: "view"}); err != nil {
		return out, err
	}
	var errs [2]error
	parallelTasks(2, 2, func(i int) {
		if errs[i] = p.allowed(ctx); errs[i] == nil {
			out[i], errs[i] = runFixture(ctx, input[i])
		}
	})
	return out, errors.Join(errs[0], errs[1], p.allowed(ctx))
}

func (p *pairRun) execute(ctx context.Context, opt VerifyOptions) error {
	var input [2]fixtureInput
	g, x, r := p.group, p.x, &p.report
	for i, t := range g.Batch.Tasks {
		input[i] = fixtureInput{Source: p.repo.sources[i], Propose: t.Propose, Offer: t.Offer}
	}
	p.event("investigate", "")
	own, err := p.phase(ctx, input)
	if err != nil {
		return err
	}
	var suggestions [2]int
	for i, a := range own {
		if !g.Sharing || a.Advice == "" {
			continue
		}
		note, err := x.apply(exchangeRequest{action: "investigate", actor: x.scope.Members[i], data: suggestion(g.Batch.Tasks[i], a.Advice)})
		if err != nil {
			return err
		}
		suggestions[1-i] = note.Seq
	}
	if _, err = x.apply(exchangeRequest{action: "freeze"}); err != nil {
		return err
	}
	p.event("freeze", "")
	for i, m := range x.scope.Members {
		if err = p.allowed(ctx); err != nil {
			return err
		}
		d, err := x.apply(exchangeRequest{action: "deliver", actor: m})
		if err != nil {
			return err
		}
		r.PeerBytes[i], r.Snapshots[i], r.Omitted[i] = len(d.Input), d.Snapshot, d.Omitted
		if len(d.Input) > 0 {
			if r.Suggestions == nil {
				r.Suggestions = map[int]string{}
			}
			r.Suggestions[suggestions[i]] = "unresolved"
		}
		input[i] = fixtureInput{Own: &own[i], Peer: d.Input}
	}
	p.event("implement", "")
	results, err := p.phase(ctx, input)
	if err != nil {
		return err
	}
	for i, a := range results {
		if err = p.guard(ctx); err != nil {
			return err
		}
		t := &r.Batch.Tasks[i]
		if err = p.repo.publish(ctx, i, t, a.Proposal, func() error { return p.guard(ctx) }); err != nil {
			return err
		}
		if err = save(r.Batch); err != nil {
			return err
		}
		if a.Decision != "" {
			_, err = x.apply(exchangeRequest{action: "respond", actor: x.scope.Members[i], data: response(suggestions[i], a.Decision), snapshot: r.Snapshots[i]})
			if err != nil {
				return err
			}
			r.Suggestions[suggestions[i]] = a.Decision
		}
		p.event("import", t.ID)
	}
	p.event("verify", "")
	return p.check(ctx, opt)
}

func (p *pairRun) check(ctx context.Context, opt VerifyOptions) error {
	r := &p.report
	v := verifier{opt: opt, v: Verification{Inputs: p.repo.inputs}}
	recipe, err := v.freeze()
	if err != nil || recipe != p.repo.recipe {
		return errors.New("fixture check changed")
	}
	load := func(id string) (Result, error) {
		if err := p.guard(ctx); err != nil {
			return Result{}, err
		}
		saved, err := verificationBatch(id)
		a, _ := json.Marshal(saved)
		b, _ := json.Marshal(r.Batch)
		if err != nil || !bytes.Equal(a, b) {
			return Result{}, errExchange
		}
		for i := range saved.Tasks {
			saved.Tasks[i].Status = StatusPass
		}
		return saved, nil
	}
	guard := verificationGuard{inputs: p.repo.inputs, recipe: recipe,
		notify: func(stage string) { p.event(stage, fmt.Sprint(len(r.Checks)+1)) },
		authorize: func() error {
			if len(r.Checks) > 0 {
				if err := r.validateReceipts(); err != nil {
					return err
				}
			}
			return p.guard(ctx)
		}}
	a, b := r.Batch.Tasks[0].ID, r.Batch.Tasks[1].ID
	for _, ids := range [][]string{{a}, {b}, {a, b}} {
		check, err := verifyCombination(ctx, r.Batch.ID, ids, opt, load, &guard)
		if check.ID != "" {
			r.Checks = append(r.Checks, check)
		}
		if err != nil {
			return err
		}
		if check.Verdict != "passed" {
			return errors.New("fixture verification changed")
		}
	}
	return p.allowed(ctx)
}

func (p *pairRun) finish(ctx context.Context, err error) (PairReport, error) {
	r := &p.report
	if err == nil {
		err = r.validateReceipts()
	}
	if err == nil {
		err = p.guard(ctx)
	}
	if err == nil {
		_, err = p.x.apply(exchangeRequest{action: "close"})
	} else {
		_, _ = p.x.apply(exchangeRequest{action: "cancel"})
	}
	if err == nil {
		err = p.allowed(ctx)
	}
	status := StatusPass
	r.Status = "passed"
	if err != nil {
		status, r.Status = StatusFail, "failed"
		if ctx.Err() != nil {
			status, r.Status = StatusCanceled, "canceled"
		}
	}
	for i := range r.Batch.Tasks {
		r.Batch.Tasks[i].Status = status
	}
	r.Batch.Duration = time.Since(r.Batch.Started)
	p.flow.Emit(flow.Event{Step: BatchStep, Kind: flow.KindBatch, Status: batchStatus(r.Batch), Text: fmt.Sprintf("%s, checks %d, omitted %v, suggestions %v", r.Status, len(r.Checks), r.Omitted, r.Suggestions)})
	for _, v := range r.Checks {
		p.flow.Emit(flow.Event{Step: v.ID, Parent: BatchStep, Kind: flow.KindGate, Name: v.ID, Text: v.Verdict})
	}
	closed := p.flow.Close()
	if e := p.persist(); e != nil {
		return PairReport{}, errors.Join(e, err, closed)
	}
	return *r, errors.Join(err, closed, save(r.Batch))
}

func (p *pairRun) persist() error {
	path := p.x.path()
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer root.Close()
	data, err := json.Marshal(p.report)
	if err != nil {
		return err
	}
	return publishExchange(root, filepath.Base(path)+".result", append([]byte(digest(data)+"\n"), data...), true)
}

// Cooperation reads only the local owner's private historical report, never a legacy batch.
func Cooperation(id string) (PairReport, error) {
	var empty, r PairReport
	if !exchangeID.MatchString(id) {
		return empty, errExchange
	}
	path := (exchange{scope: exchangeScope{Batch: id}}).path() + ".result"
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || !gateTempPermissionsSafe(info) || info.Size() > 1<<20 {
		return empty, errExchange
	}
	data, err := os.ReadFile(path)
	sum, raw, _ := bytes.Cut(data, []byte("\n"))
	if err != nil || string(sum) != digest(raw) || json.Unmarshal(raw, &r) != nil || r.Batch.Owner != owner.Local() || r.Batch.ID != id || r.Version != 1 || r.Capability != pairCapability {
		return empty, errExchange
	}
	if r.Status == "passed" && (len(r.Checks) != 3 || r.validateReceipts() != nil) {
		return empty, errExchange
	}
	return r, nil
}

func (r PairReport) validateReceipts() error {
	if len(r.Checks) > 3 || len(r.Batch.Tasks) != 2 {
		return errExchange
	}
	batch := r.Batch
	batch.Tasks = slices.Clone(batch.Tasks)
	for i := range batch.Tasks {
		batch.Tasks[i].Status = StatusPass
	}
	id := batch.ID
	records, err := os.OpenRoot(filepath.Join(runlog.Home(), "verifications"))
	if err != nil {
		return errExchange
	}
	defer records.Close()
	for i, check := range r.Checks {
		ids := []string{r.Batch.Tasks[0].ID, r.Batch.Tasks[1].ID}
		if i < 2 {
			ids = ids[i : i+1]
		}
		tasks, err := combinationTasks(batch, ids)
		v := verifier{records: records, opt: VerifyOptions{Recheck: check.ID}, v: check}
		if err != nil || check.ID == "" || check.Verdict != "passed" || check.Inputs.Batch != id || check.Inputs.Owner != r.Batch.Owner || !slices.Equal(check.Inputs.Tasks, tasks) || check.Recipe != r.Checks[0].Recipe || !v.priorValid() {
			return errExchange
		}
		encoded, _ := json.Marshal(check)
		if digest(encoded) != v.previous {
			return errExchange
		}
	}
	return nil
}
