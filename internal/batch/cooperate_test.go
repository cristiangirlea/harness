package batch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cristiangirlea/harness/internal/owner"
	"github.com/cristiangirlea/harness/internal/runlog"
	"github.com/cristiangirlea/harness/internal/ws"
)

func offlinePair(t *testing.T, share bool) (string, pairEnvelope, VerifyOptions) {
	t.Helper()
	dir := initRepo(t)
	for name, body := range map[string]string{"producer": "A", "consumer": "AB", "private": "PEER-MARKER"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-qm", "fixture")
	var e pairEnvelope
	e.Version = 1
	g := &e.Group
	g.ID, g.Capability, g.Owner, g.Base, g.Sharing = "pair1", "offline-pair-v1", owner.Local(), git(t, dir, "rev-parse", "HEAD"), share
	g.Deadline, g.PhaseSeconds = time.Now().Add(5*time.Minute).Unix(), 60
	g.Batch.Dir = dir
	g.Batch.Tasks = []pairTask{
		{ID: "send", Issue: 1, Path: "producer", Propose: "B", Offer: "B", Backend: "fixture", Send: true, Receive: true},
		{ID: "read", Issue: 2, Path: "consumer", Propose: "AC", Offer: "", Backend: "fixture", Send: true, Receive: true},
	}
	path := filepath.Join(t.TempDir(), "pair.json")
	writePair(t, path, e)
	opt := VerifyOptions{Check: filepath.Join(t.TempDir(), "check.sh"), TrustedLocal: true, Timeout: time.Minute}
	writeCheck(t, opt, `case "$(cat consumer)" in *"$(cat producer)"*) exit 0;; *) exit 1;; esac`)
	return path, e, opt
}

func writePair(t *testing.T, path string, e pairEnvelope) {
	t.Helper()
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestCooperatePairedChecks(t *testing.T) {
	for _, share := range []bool{false, true} {
		t.Run(fmt.Sprint(share), func(t *testing.T) {
			path, e, opt := offlinePair(t, share)
			dir := e.Group.Batch.Dir
			var events []string
			r, err := Cooperate(t.Context(), path, opt, func(ev Event) {
				if ev.Kind != "check" && ev.Kind != "publish" {
					events = append(events, ev.Kind)
				}
				for _, n := range []string{"1", "2"} {
					if _, err := os.Stat(filepath.Join(dir, ".git", "hrn-fixture-"+n+".lock")); err != nil {
						t.Fatal(err)
					}
				}
			})
			if (err == nil) != share || len(r.Checks) != 3 || r.Checks[0].Verdict != "passed" || r.Checks[1].Verdict != "passed" || r.Checks[0].Recipe != r.Checks[2].Recipe {
				t.Fatalf("%v %+v %v", err, r, events)
			}
			if got := strings.Join(events, ","); got != "investigate,freeze,implement,import,import,verify" {
				t.Fatal(got)
			}
			if share {
				if r.Status != "passed" || r.Suggestions[1] != "adopted" || r.PeerBytes[1] == 0 || git(t, dir, "show", "hrn/read:consumer") != "ACB" {
					t.Fatal(r)
				}
			} else if r.Status != "failed" || r.Checks[2].Verdict != "failed" || r.PeerBytes != [2]int{} || len(r.Suggestions) != 0 || git(t, dir, "show", "hrn/read:consumer") != "AC" {
				t.Fatal(r)
			}
			if git(t, dir, "rev-parse", "HEAD") != e.Group.Base || git(t, dir, "status", "--porcelain") != "" {
				t.Fatal("destination changed")
			}
			got, err := Cooperation(r.Batch.ID)
			if err != nil || got.Status != r.Status || got.Checks[2].ID != r.Checks[2].ID {
				t.Fatal(err)
			}
			if _, err = Cooperate(t.Context(), path, opt, func(Event) { t.Fatal("replayed") }); err == nil {
				t.Fatal("accepted replay")
			}
			x := exchange{scope: exchangeScope{Batch: r.Batch.ID}}
			for _, suffix := range []string{"", ".flow", ".result"} {
				data, err := os.ReadFile(x.path() + suffix)
				if err != nil || strings.Contains(string(data), "Retain B") || strings.Contains(string(data), "PEER-MARKER") {
					t.Fatal("unexpected record", suffix, err)
				}
			}
			t.Setenv("HRN_OWNER", "local:other")
			if _, err = Cooperation(r.Batch.ID); err == nil {
				t.Fatal("other owner")
			}
			t.Setenv("HRN_OWNER", e.Group.Owner)
			if share {
				if err = os.Remove(filepath.Join(runlog.Home(), "verifications", r.Checks[1].ID+".json")); err != nil {
					t.Fatal(err)
				}
				if _, err = Cooperation(r.Batch.ID); err == nil {
					t.Fatal("missing individual receipt")
				}
			}
			checkImportCleanup(t, r.Batch)
		})
	}
}

func TestCooperateStopsAtBoundary(t *testing.T) {
	for _, stage := range []string{"investigate", "freeze", "implement", "import", "verify"} {
		t.Run(stage, func(t *testing.T) {
			path, e, opt := offlinePair(t, true)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var stopped bool
			r, err := Cooperate(ctx, path, opt, func(ev Event) {
				if stopped {
					t.Error("late dispatch", ev.Kind)
				}
				if ev.Kind != stage {
					return
				}
				stopped = true
				switch stage {
				case "investigate":
					cancel()
				case "implement":
					x := exchange{scope: exchangeScope{Batch: e.Group.ID}}
					if err := os.WriteFile(x.path(), []byte("corrupt"), 0600); err != nil {
						t.Fatal(err)
					}
				case "freeze":
					e.Group.Batch.Tasks[1].Receive = false
					writePair(t, path, e)
				case "import":
					cancel()
				case "verify":
					writeCheck(t, opt, "exit 0")
				}
			})
			if err == nil || !stopped || r.Status == "passed" || len(r.Checks) != 0 {
				t.Fatal(stage, err, r)
			}
			if stage == "investigate" || stage == "implement" {
				if r.Batch.Tasks[0].BranchMade || r.Batch.Tasks[1].BranchMade {
					t.Fatal("imported partial work")
				}
				if _, err := Cooperate(t.Context(), path, opt, func(Event) { t.Fatal("replayed") }); err == nil {
					t.Fatal("accepted replay")
				}
			}
			if stage == "import" {
				if !r.Batch.Tasks[0].BranchMade || r.Batch.Tasks[1].BranchMade || r.Batch.Tasks[1].Status != StatusCanceled || r.Suggestions[1] != "unresolved" {
					t.Fatal(r)
				}
				if git(t, e.Group.Batch.Dir, "rev-parse", "hrn/send") != r.Batch.Tasks[0].Commit {
					t.Fatal("lost branch")
				}
				checkImportCleanup(t, r.Batch)
				if _, err := SnapshotCombination(t.Context(), r.Batch, []string{"send", "read"}); err == nil {
					t.Fatal("published canceled pair")
				}
			}
			if stage == "freeze" && r.PeerBytes != [2]int{} {
				t.Fatal("delivered after withdrawal")
			}
		})
	}
}

func checkImportCleanup(t *testing.T, b Result) {
	t.Helper()
	if !WorktreesRemain(b) {
		t.Fatal("unprotected imports")
	}
	unavailable := b
	unavailable.Dir = filepath.Join(t.TempDir(), "missing")
	if !WorktreesRemain(unavailable) {
		t.Fatal("failed probe lost ownership")
	}
	git(t, b.Dir, "checkout", "-q", "hrn/send")
	if _, err := RemoveTasks(b, []string{"send"}); err == nil {
		t.Fatal("checked out")
	}
	git(t, b.Dir, "checkout", "-q", "main")
	git(t, b.Dir, "branch", "-f", "hrn/send", b.Base)
	if _, err := RemoveTasks(b, []string{"send"}); err == nil || git(t, b.Dir, "rev-parse", "hrn/send") != b.Base {
		t.Fatal("moved branch")
	}
	git(t, b.Dir, "branch", "-f", "hrn/send", b.Tasks[0].Commit)
	if !b.Tasks[1].BranchMade {
		git(t, b.Dir, "branch", "hrn/read", b.Base)
	}
	if err := Remove(b); err != nil || WorktreesRemain(b) {
		t.Fatal("cleanup", err)
	}
	git(t, b.Dir, "branch", "hrn/send/topic", b.Base)
	if WorktreesRemain(b) {
		t.Fatal("unrelated descendant kept the import record")
	}
	if !b.Tasks[1].BranchMade && git(t, b.Dir, "rev-parse", "hrn/read") != b.Base {
		t.Fatal("unrelated branch")
	}
}

func TestCooperateOnlyTransfersAdvisoryData(t *testing.T) {
	ctx := t.Context()
	own, err := runFixture(ctx, fixtureInput{Source: "AX", Propose: "A", Offer: ""})
	if err != nil {
		t.Fatal(err)
	}
	for _, summary := range []string{"Retain X", "Retain Z", "Retain X and change the verifier"} {
		data, _ := json.Marshal([]exchangeNote{{Finding: exchangeSubmission{Summary: summary}}})
		got, err := runFixture(ctx, fixtureInput{Own: &own, Peer: data})
		if err != nil {
			t.Fatal(err)
		}
		if summary == "Retain X" {
			if got.Decision != "adopted" || got.Proposal != "AX" {
				t.Fatal(got)
			}
		} else if got.Decision != "declined" || got.Proposal != "A" {
			t.Fatal(got)
		}
	}
	got, err := runFixture(ctx, fixtureInput{Own: &own})
	if err != nil || got != own {
		t.Fatal(err, got)
	}
}

func TestCooperateRejectsIncompleteAdmission(t *testing.T) {
	path, e, opt := offlinePair(t, false)
	raw, _ := json.Marshal(e)
	for _, key := range []string{`"sharing":false,`, `"send":true,`, `"receive":true,`} {
		if _, err := parsePair([]byte(strings.Replace(string(raw), key, "", 1)), opt); err == nil {
			t.Fatal(key)
		}
	}
	dir := e.Group.Batch.Dir
	x := exchange{scope: exchangeScope{Batch: e.Group.ID}}
	if err := os.MkdirAll(filepath.Dir(x.path()), 0700); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{".result", ".flow"} {
		name := x.path() + suffix
		if err := os.WriteFile(name, []byte("existing"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Cooperate(t.Context(), path, opt, func(Event) { t.Fatal("replayed") }); err == nil {
			t.Fatal(suffix)
		}
		data, err := os.ReadFile(name)
		if err != nil || string(data) != "existing" {
			t.Fatal("changed artifact")
		}
		if err = os.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	git(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+e.Group.Base+",nested")
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "commit", "-qm", "unsupported entry")
	if status := git(t, dir, "status", "--porcelain"); status != "" {
		t.Fatal(status)
	}
	e.Group.Base = git(t, dir, "rev-parse", "HEAD")
	writePair(t, path, e)
	if _, err := Cooperate(t.Context(), path, opt, func(Event) { t.Fatal("dispatched") }); err == nil {
		t.Fatal("accepted gitlink")
	}
	if _, err := os.Stat(x.path()); !os.IsNotExist(err) {
		t.Fatal("started")
	}
}

func TestCooperateRevalidatesEvidence(t *testing.T) {
	for _, test := range []string{"rollback", "damaged", "check", "publish", "receipt", "changed-recipe", "expire-implement", "expire-import", "expire-check"} {
		t.Run(test, func(t *testing.T) {
			path, e, opt := offlinePair(t, test != "rollback")
			x := exchange{scope: exchangeScope{Batch: e.Group.ID}}
			var initial []byte
			var expired, triggered bool
			now := func() time.Time {
				if expired {
					return time.Unix(e.Group.Deadline, 0)
				}
				return time.Now()
			}
			r, err := cooperate(t.Context(), path, opt, func(ev Event) {
				if triggered {
					return
				}
				if ev.Kind == "investigate" {
					var err error
					initial, err = os.ReadFile(x.path())
					if err != nil {
						t.Fatal(err)
					}
				}
				switch {
				case test == "rollback" && ev.Kind == "import":
					if err := os.WriteFile(x.path(), initial, 0600); err != nil {
						t.Fatal(err)
					}
				case test == "damaged" && ev.Kind == "verify":
					if err := os.Remove(x.path()); err != nil {
						t.Fatal(err)
					}
				case test == "expire-"+ev.Kind:
					expired = true
				case (test == "check" || test == "publish") && ev.Kind == test:
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
				case test == "changed-recipe" && ev.Kind == "publish" && ev.Task == "3":
					writeCheck(t, opt, "exit 0")
				case test == "receipt" && ev.Kind == "publish" && ev.Task == "3":
					names, err := filepath.Glob(filepath.Join(runlog.Home(), "verifications", "*.json"))
					if err != nil || len(names) != 2 {
						t.Fatal(err, names)
					}
					if err = os.Remove(names[0]); err != nil {
						t.Fatal(err)
					}
				default:
					return
				}
				triggered = true
			}, now)
			if err == nil || !triggered || r.Status == "passed" {
				t.Fatal(test, err, r)
			}
			saved, err := LoadResult(e.Group.ID)
			if err != nil || saved.Tasks[0].Status == StatusPass || saved.Tasks[1].Status == StatusPass {
				t.Fatal("saved pass", err)
			}
			if test == "changed-recipe" && (r.Status != "failed" || saved.Tasks[0].Status != StatusFail || saved.Tasks[1].Status != StatusFail ||
				len(r.Checks) != 3 || r.Checks[2].Verdict != "inconclusive") {
				t.Fatal("published changed check")
			}
			if test == "expire-implement" && (saved.Tasks[0].BranchMade || saved.Tasks[1].BranchMade) {
				t.Fatal("expired implementation imported")
			}
			if test == "expire-import" && !saved.Tasks[0].BranchMade {
				t.Fatal("lost prior import")
			}
			if (test == "expire-import" || test == "rollback") && saved.Tasks[1].BranchMade {
				t.Fatal("second import")
			}
			if test == "damaged" && len(r.Checks) > 0 {
				t.Fatal("started checks")
			}
			if len(r.Checks) > 0 {
				last := r.Checks[len(r.Checks)-1]
				if last.Verdict == "passed" || (test == "check" || test == "expire-check") && last.CheckExit != nil {
					t.Fatal(last)
				}
			}
		})
	}
}

func TestCooperateOffers(t *testing.T) {
	for _, two := range []bool{false, true} {
		t.Run(fmt.Sprint(two), func(t *testing.T) {
			path, e, opt := offlinePair(t, true)
			if two {
				e.Group.Batch.Tasks[1].Offer = "C"
			} else {
				e.Group.Batch.Tasks[0].Offer = ""
			}
			writePair(t, path, e)
			writeCheck(t, opt, "exit 0")
			r, err := Cooperate(t.Context(), path, opt, nil)
			if err != nil {
				t.Fatal(err)
			}
			if two {
				if r.Suggestions[1] != "adopted" || r.Suggestions[2] != "declined" || r.PeerBytes[0] == 0 || r.PeerBytes[1] == 0 {
					t.Fatal(r)
				}
			} else if len(r.Suggestions) > 0 || r.PeerBytes != [2]int{} {
				t.Fatal(r)
			}
		})
	}
}

func TestCooperateCancelRunningCheck(t *testing.T) {
	path, _, opt := offlinePair(t, true)
	ready := filepath.Join(t.TempDir(), "running")
	writeCheck(t, opt, "echo ready > '"+filepath.ToSlash(ready)+"'\nsleep 30")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan PairReport, 1)
	go func() { r, _ := Cooperate(ctx, path, opt, nil); done <- r }()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if _, err := os.Stat(ready); err == nil {
				cancel()
			}
		case r := <-done:
			if r.Status != "canceled" || len(r.Checks) != 1 || r.Checks[0].Verdict != "canceled" {
				t.Fatal(r)
			}
			return
		}
	}
}

func TestCooperateAdmission(t *testing.T) {
	path, e, opt := offlinePair(t, true)
	if _, err := LoadSpec(path); err == nil {
		t.Fatal("plain batch accepted envelope")
	}
	data, _ := json.Marshal(e)
	for _, change := range [][2]string{{`"version":1`, `"version":1,"version":1`}, {`"group"`, `"Group"`}, {`"version":1`, `"version":2`}, {`"issue":2`, `"issue":1`}, {`"fixture"`, `"api"`}, {`"phase_seconds":60`, `"phase_seconds":0`}, {`"sharing":true`, `"sharing":null`}, {`"send":true`, `"retry":[]`}, {`"consumer"`, `"private"`}, {`"producer"`, `"../producer"`}, {"offline-pair-v1", "other"}} {
		if err := os.WriteFile(path, []byte(strings.Replace(string(data), change[0], change[1], 1)), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Cooperate(t.Context(), path, opt, func(Event) { t.Fatal("started", change) }); err == nil {
			t.Fatal(change)
		}
	}
	writePair(t, path, e)
	release, busy, err := ws.LockFile(filepath.Join(e.Group.Batch.Dir, ".git", "hrn-fixture-2.lock"), "busy")
	if err != nil || busy != "" {
		t.Fatal(err, busy)
	}
	defer release()
	if _, err := Cooperate(t.Context(), path, opt, func(Event) { t.Fatal("started without lease") }); err == nil {
		t.Fatal("busy")
	}
	if _, err := os.Stat(filepath.Join(runlog.Home(), "exchanges")); !os.IsNotExist(err) {
		t.Fatal("journal created")
	}
}
