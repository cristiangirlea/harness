package batch

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/cristiangirlea/harness/internal/owner"
	"github.com/cristiangirlea/harness/internal/runlog"
	"github.com/cristiangirlea/harness/internal/tools"
	"github.com/cristiangirlea/harness/internal/ws"
)

func verificationPair(t *testing.T, consumer string) (Result, VerifyOptions) {
	t.Helper()
	r := combinationRepo(t)
	r.Owner = owner.Local()
	git(t, r.Dir, "checkout", "-q", "hrn/read")
	name := "consumer"
	if consumer == "conflict" {
		name = "producer"
	}
	if err := os.WriteFile(filepath.Join(r.Dir, name), []byte(consumer), 0600); err != nil {
		t.Fatal(err)
	}
	git(t, r.Dir, "add", name)
	git(t, r.Dir, "commit", "-qm", "read events")
	r.Tasks[1].Commit = git(t, r.Dir, "rev-parse", "HEAD")
	git(t, r.Dir, "checkout", "-q", "main")
	if err := SaveResult(r); err != nil {
		t.Fatal(err)
	}
	opt := VerifyOptions{Check: filepath.Join(t.TempDir(), "trusted check.sh"), Timeout: 2 * time.Minute, TrustedLocal: true}
	writeCheck(t, opt, `emit=A
accept=AB
if test -f producer; then emit=$(cat producer); fi
if test -f consumer; then accept=$(cat consumer); fi
case "$accept" in *"$emit"*) exit 0;; *) exit 1;; esac`)
	return r, opt
}

func writeCheck(t *testing.T, opt VerifyOptions, script string) {
	t.Helper()
	if err := os.WriteFile(opt.Check, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
}

func verifyPair(t *testing.T, r Result, opt VerifyOptions, want string, ids ...string) Verification {
	t.Helper()
	refs := git(t, r.Dir, "show-ref")
	head := git(t, r.Dir, "rev-parse", "HEAD")
	state := git(t, r.Dir, "status", "--porcelain")
	v, err := VerifyCombination(t.Context(), r.ID, ids, opt)
	if v.Verdict != want || (want == "passed" && err != nil) {
		t.Fatalf("want %s, got %+v: %v", want, v, err)
	}
	if git(t, r.Dir, "show-ref") != refs || git(t, r.Dir, "rev-parse", "HEAD") != head || git(t, r.Dir, "status", "--porcelain") != state {
		t.Fatal("preview modified caller's repository")
	}
	if v.ID == "" {
		t.Fatal("no receipt")
	}
	data, err := os.ReadFile(filepath.Join(runlog.Home(), "verifications", v.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved Verification
	if err := json.Unmarshal(data, &saved); err != nil || saved.Verdict != want || saved.Tree != v.Tree || saved.ID != v.ID {
		t.Fatalf("receipt %s: %v", data, err)
	}
	if strings.Contains(string(data), "$(cat") {
		t.Fatal("receipt exposed check text")
	}
	return v
}

func TestVerifyCombinationDetectsDeliveryFailureOnlyAfterACleanMerge(t *testing.T) {
	r, opt := verificationPair(t, "A")
	for _, id := range []string{"send", "read"} {
		verifyPair(t, r, opt, "passed", id)
	}
	v := verifyPair(t, r, opt, "failed", "read", "send")
	if v.Tree == "" || v.CheckExit == nil || *v.CheckExit != 1 || v.Cleanup != "removed" || v.Inputs.Tasks[0].ID != "send" {
		t.Fatalf("failed delivery: %+v", v)
	}
}

func TestVerifyCombinationRechecksTheExactCandidateAndCheck(t *testing.T) {
	r, opt := verificationPair(t, "BA")
	v := verifyPair(t, r, opt, "passed", "read", "send")
	if v.Tree == "" || v.CheckExit == nil || *v.CheckExit != 0 || v.CheckDuration <= 0 || v.Cleanup != "removed" || v.Recipe.Check == "" || v.Recipe.Runner == "" || v.Recipe.Environment == "" {
		t.Fatalf("incomplete: %+v", v)
	}
	opt.Recheck = v.ID
	second := verifyPair(t, r, opt, "passed", "send", "read")
	if second.ID == v.ID || second.Tree != v.Tree {
		t.Fatal("expected a fresh receipt for the same tree")
	}
	verifyPair(t, r, opt, "inconclusive", "send")
	broken := second
	broken.ID = "incomplete"
	broken.Evidence = ""
	data, err := json.Marshal(broken)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runlog.Home(), "verifications", "incomplete.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	opt.Recheck = broken.ID
	if got := verifyPair(t, r, opt, "inconclusive", "send", "read"); got.CheckExit != nil {
		t.Fatal("reran using incomplete evidence")
	}
	opt.Recheck = v.ID
	writeCheck(t, opt, "exit 0")
	verifyPair(t, r, opt, "inconclusive", "send", "read")
	opt.Recheck = "missing"
	verifyPair(t, r, opt, "inconclusive", "send", "read")
}

func TestVerifyCombinationStopsAtTheFirstConflict(t *testing.T) {
	r, opt := verificationPair(t, "conflict")
	v := verifyPair(t, r, opt, "conflict", "read", "send")
	if v.Conflict != "read" || v.CheckExit != nil || v.Tree != "" || v.Cleanup != "removed" {
		t.Fatalf("conflict: %+v", v)
	}
}

func TestVerifyCombinationRejectsUnprovedResults(t *testing.T) {
	r, opt := verificationPair(t, "AB")
	for _, script := range []string{"  ", "printf change > consumer", "printf changed > '" + filepath.ToSlash(opt.Check) + "'", "exit 127"} {
		writeCheck(t, opt, script)
		verifyPair(t, r, opt, "inconclusive", "send", "read")
	}
	writeCheck(t, opt, "exit 0")
	opt.TrustedLocal = false
	verifyPair(t, r, opt, "inconclusive", "send")
	dir := installCommandGate(t)
	gate := operatorGate(t, dir)
	opt.Policy = gate.policy
	writeCheck(t, opt, "fake-refuse")
	v := verifyPair(t, r, opt, "inconclusive", "send")
	if v.Recipe.Policy == "" || len(commandGateRuns(t, dir)) != 1 {
		t.Fatalf("missing policy evidence %+v", v)
	}
	writeCheck(t, opt, "exit 0")
	verifyPair(t, r, opt, "passed", "send")
	opt.Policy = filepath.Join(dir, "missing")
	verifyPair(t, r, opt, "inconclusive", "send")
	opt = VerifyOptions{Check: filepath.Join(r.Dir, "README.md"), Timeout: time.Minute, TrustedLocal: true}
	verifyPair(t, r, opt, "inconclusive", "send")
	opt.Check = filepath.Join(t.TempDir(), "missing")
	verifyPair(t, r, opt, "inconclusive", "send")
	r.Owner = "user:other"
	if err := SaveResult(r); err != nil {
		t.Fatal(err)
	}
	if v, err := VerifyCombination(t.Context(), r.ID, []string{"send"}, opt); err == nil || v.ID != "" {
		t.Fatalf("other owner: %+v %v", v, err)
	}
}

func TestVerifyCombinationRevalidatesAfterTheCheck(t *testing.T) {
	r, opt := verificationPair(t, "AB")
	// The operator moves a passed branch while the check is active.
	writeCheck(t, opt, "git -C '"+filepath.ToSlash(r.Dir)+"' update-ref refs/heads/hrn/send "+r.Base)
	v, err := VerifyCombination(t.Context(), r.ID, []string{"send", "read"}, opt)
	if err == nil || v.Verdict != "inconclusive" || v.CheckExit == nil || *v.CheckExit != 0 || git(t, r.Dir, "rev-parse", "hrn/send") != r.Base {
		t.Fatalf("stale: %+v %v", v, err)
	}
}

func TestVerifyCombinationHonorsCancellationAndDeadline(t *testing.T) {
	r, opt := verificationPair(t, "AB")
	opt.Timeout = time.Nanosecond
	verifyPair(t, r, opt, "inconclusive", "send")
	opt.Timeout = time.Minute
	ready := filepath.Join(t.TempDir(), "running")
	writeCheck(t, opt, "echo ready > '"+filepath.ToSlash(ready)+"'\nsleep 30")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan Verification, 1)
	go func() { v, _ := VerifyCombination(ctx, r.ID, []string{"send"}, opt); done <- v }()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if _, err := os.Stat(ready); err == nil {
				cancel()
			}
		case v := <-done:
			if v.Verdict != "canceled" || v.Cleanup != "removed" {
				t.Fatalf("cancel: %+v", v)
			}
			return
		}
	}
}

func TestVerifyCombinationDoesNotPublishDuringAMerge(t *testing.T) {
	r, opt := verificationPair(t, "AB")
	ready := filepath.Join(t.TempDir(), "ready")
	writeCheck(t, opt, "echo ready > '"+filepath.ToSlash(ready)+"'\nwhile test -e '"+filepath.ToSlash(ready)+"'; do sleep 0.1; done")
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	done := make(chan Verification, 1)
	go func() { v, _ := VerifyCombination(ctx, r.ID, []string{"send"}, opt); done <- v }()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if _, err := os.Stat(ready); err != nil {
				continue
			}
			release, busy, err := ws.LockFile(filepath.Join(r.Dir, ".git", "hrn-merge.lock"), "concurrent merge")
			if err != nil || busy != "" {
				t.Fatalf("merge blocked while check runs: %s %v", busy, err)
			}
			defer release()
			if err := os.Remove(ready); err != nil {
				t.Fatal(err)
			}
		case v := <-done:
			if v.Verdict != "inconclusive" || v.Stage != "revalidate" || v.CheckExit == nil || *v.CheckExit != 0 {
				t.Fatalf("unexpected result %+v", v)
			}
			return
		}
	}
}

func TestVerifyCombinationKeepsOrphansAndRefusesChangedLeases(t *testing.T) {
	r, opt := verificationPair(t, "AB")
	writeCheck(t, opt, "printf replaced > ../lease")
	v := verifyPair(t, r, opt, "inconclusive", "send")
	if v.Cleanup != "preserved" || v.Preserved == "" {
		t.Fatalf("lost lease: %+v", v)
	}
	writeCheck(t, opt, "test -f producer")
	verifyPair(t, r, opt, "passed", "send")
	if data, err := os.ReadFile(filepath.Join(v.Preserved, "tree", "producer")); err != nil || string(data) != "B" {
		t.Fatalf("lost orphan %q: %v", data, err)
	}
}

func TestVerifyCombinationRefusesDirtyDestinationsAndIncludesNoChangeTasks(t *testing.T) {
	r := combinationRepo(t)
	r.Owner = owner.Local()
	if err := SaveResult(r); err != nil {
		t.Fatal(err)
	}
	opt := VerifyOptions{Check: filepath.Join(t.TempDir(), "external.sh"), Timeout: 2 * time.Minute, TrustedLocal: true}
	writeCheck(t, opt, "test -f producer")
	v := verifyPair(t, r, opt, "passed", "send", "read")
	if len(v.Inputs.Tasks) != 2 || v.Inputs.Tasks[1].Tip != r.Base {
		t.Fatalf("lost no-change task: %+v", v)
	}
	if err := os.WriteFile(filepath.Join(r.Dir, "README.md"), []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	git(t, r.Dir, "add", "README.md")
	verifyPair(t, r, opt, "inconclusive", "send")
	if git(t, r.Dir, "show", ":README.md") != "mine" {
		t.Fatal("staged change lost")
	}
}

func testPreviewLease(t *testing.T) *previewLease {
	t.Helper()
	// Production resolves the record home first. Windows temp paths may use short names.
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	lease, err := newPreviewLease(parent)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lease.close)
	if !lease.valid() {
		t.Fatal("invalid starting lease")
	}
	return lease
}

func TestVerificationLeasePreservesUnownedTargets(t *testing.T) {
	for _, bad := range []string{"root", "outside", "replaced", "lease", "redirected"} {
		t.Run(bad, func(t *testing.T) {
			lease := testPreviewLease(t)
			target := lease.work
			outside := t.TempDir()
			switch bad {
			case "root":
				lease.work = lease.root
			case "outside":
				lease.work = outside
			case "replaced", "redirected":
				if err := os.Rename(target, target+"-original"); err != nil {
					t.Fatal(err)
				}
				var err error
				if bad == "replaced" {
					err = os.Mkdir(target, 0700)
				} else if runtime.GOOS == "windows" {
					err = exec.Command("cmd", "/c", "mklink", "/J", target, outside).Run()
				} else {
					err = os.Symlink(outside, target)
				}
				if err != nil {
					t.Fatal(err)
				}
			case "lease":
				if err := os.WriteFile(filepath.Join(lease.root, "lease"), []byte("different"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			keep := filepath.Join(lease.work, "keep")
			if err := os.WriteFile(keep, []byte("safe"), 0600); err != nil {
				t.Fatal(err)
			}
			if lease.remove() == nil {
				t.Fatal("unsafe cleanup accepted")
			}
			if b, e := os.ReadFile(keep); e != nil || string(b) != "safe" {
				t.Fatalf("lost target: %q %v", b, e)
			}
		})
	}
}

// A recheck needs the same prior evidence through publication.
func TestVerifyCombinationRequiresLiveEvidence(t *testing.T) {
	r, opt := verificationPair(t, "AB")
	prior := verifyPair(t, r, opt, "passed", "send")
	name := filepath.Join(runlog.Home(), "verifications", prior.ID+".json")
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	opt.Recheck = prior.ID
	if err := os.WriteFile(name, []byte(strings.Replace(string(data), prior.Evidence, strings.Repeat("x", 64), 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if got := verifyPair(t, r, opt, "inconclusive", "send"); got.CheckExit != nil {
		t.Fatal("malformed evidence accepted")
	}
	opt.Recheck = ""
	remove := filepath.Join(runlog.Home(), "verifications", "previous.json")
	writeCheck(t, opt, "if test -f '"+filepath.ToSlash(remove)+"'; then rm '"+filepath.ToSlash(remove)+"'; fi")
	prior = verifyPair(t, r, opt, "passed", "send")
	prior.ID = "previous"
	data, err = json.Marshal(prior)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(remove, data, 0600); err != nil {
		t.Fatal(err)
	}
	opt.Recheck = prior.ID
	if got := verifyPair(t, r, opt, "inconclusive", "send"); got.CheckExit == nil || *got.CheckExit != 0 {
		t.Fatal("expected removal during check")
	}
}

func TestVerifyCombinationPinsGatedRunner(t *testing.T) {
	r, opt := verificationPair(t, "AB")
	dir := installCommandGate(t)
	gate := operatorGate(t, dir)
	opt.Policy, opt.TrustedLocal = gate.policy, false
	writeCheck(t, opt, "exit 0")
	first := verifyPair(t, r, opt, "passed", "send")
	_, argv := tools.Shell()
	args := commandGateRuns(t, dir)[0]
	if len(args) < 4 || args[len(args)-3] != argv("")[0] || args[len(args)-2] != "-c" {
		t.Fatalf("unbound shell %q", args)
	}
	opt.Recheck = first.ID
	if err := os.WriteFile(gate.policy, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	verifyPair(t, r, opt, "inconclusive", "send")
	if len(commandGateRuns(t, dir)) != 1 {
		t.Fatal("reused changed policy")
	}
}

func TestVerifyCombinationRequiresSameEnvironmentAndTools(t *testing.T) {
	r, opt := verificationPair(t, "AB")
	first := verifyPair(t, r, opt, "passed", "send")
	opt.Recheck = first.ID
	t.Setenv("TMP", t.TempDir())
	verifyPair(t, r, opt, "inconclusive", "send")
	if runtime.GOOS != "windows" {
		dir := t.TempDir()
		runner := filepath.Join(dir, "bash")
		if err := os.WriteFile(runner, []byte("#!/bin/sh\nexec /bin/sh \"$@\"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
		opt.Recheck = ""
		first = verifyPair(t, r, opt, "passed", "send")
		if err := os.WriteFile(runner, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
			t.Fatal(err)
		}
		opt.Recheck = first.ID
		verifyPair(t, r, opt, "inconclusive", "send")
	}
}

func TestVerifyCombinationPreservesAfterGateCrash(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("separate Unix process group")
	}
	r, opt := verificationPair(t, "AB")
	dir := t.TempDir()
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	opt.Policy, opt.TrustedLocal = filepath.Join(dir, "policy"), false
	if err := os.WriteFile(opt.Policy, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, stop := range []string{"exit 2", "exit 120", "kill -KILL $$"} {
		t.Run(stop, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, tools.GateName), []byte(`#!/bin/sh
if test "$1" = check; then echo '{"version":"adanext-exec/1","decision":"allow"}'; exit; fi
setsid sh -c 'touch started; sleep 1; touch ended' >/dev/null 2>&1 &
while ! test -f started; do sleep .01; done
`+stop+"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			got := verifyPair(t, r, opt, "inconclusive", "send")
			if got.Cleanup != "preserved" {
				t.Fatal("removed preview after abnormal gate exit")
			}
			deadline := time.Now().Add(10 * time.Second)
			for {
				if _, err := os.Stat(filepath.Join(got.Preserved, "tree", "ended")); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("missing foreground child marker")
				}
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
}

func TestVerifyCombinationChecksLiveBatchAndTree(t *testing.T) {
	r, opt := verificationPair(t, "AB")
	for _, s := range []string{"touch generated", "printf C > producer", "rm producer"} {
		writeCheck(t, opt, s)
		verifyPair(t, r, opt, "inconclusive", "send")
	}
	if runtime.GOOS != "windows" {
		writeCheck(t, opt, "chmod +x producer")
		verifyPair(t, r, opt, "inconclusive", "send")
	}
	writeCheck(t, opt, "printf '{}' > '"+filepath.ToSlash(filepath.Join(batchesDir(), r.ID+".json"))+"'")
	if got := verifyPair(t, r, opt, "inconclusive", "send"); got.Stage != "revalidate" {
		t.Fatalf("unexpected stage %q", got.Stage)
	}
}

func TestVerificationLeaseRejectsNonFiles(t *testing.T) {
	lease := testPreviewLease(t)
	for _, header := range []string{"120000 blob ", "160000 commit "} {
		if err := lease.matches(t.Context(), header+strings.Repeat("a", 40)+"\tlink\x00"); err == nil || err.Error() != "unsupported tree entry" {
			t.Fatalf("expected unsupported tree entry, got %v", err)
		}
	}
}

func TestVerifyCombinationRunningDeadline(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux check deadline")
	}
	r, opt := verificationPair(t, "AB")
	ready := filepath.Join(t.TempDir(), "running")
	opt.Timeout = 5 * time.Second
	writeCheck(t, opt, "touch '"+ready+"'; sleep 60")
	v := verifyPair(t, r, opt, "inconclusive", "send")
	if _, err := os.Stat(ready); err != nil || v.CheckDuration <= 0 || v.Cleanup != "removed" {
		t.Fatalf("running timeout: %+v %v", v, err)
	}
}

type cancelAtLink struct {
	context.Context
	records *os.Root
	partial string
}

func (c *cancelAtLink) Err() error {
	if found, _ := fs.Glob(c.records.FS(), "*.partial"); len(found) == 1 {
		c.partial = found[0]
		return context.Canceled
	}
	return c.Context.Err()
}

func TestVerifyCombinationPublishesOnceUnlessCanceled(t *testing.T) {
	records, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer records.Close()
	b := verifier{records: records, v: Verification{ID: "receipt", Verdict: "passed"}}
	canceled := &cancelAtLink{Context: t.Context(), records: records}
	if err := b.publish(canceled); err != context.Canceled {
		t.Fatalf("expected cancellation: %v", err)
	}
	if _, err := records.Stat("receipt.json"); !os.IsNotExist(err) {
		t.Fatal("published canceled pass")
	}
	// Another program can keep the canceled partial from being removed.
	if _, err := records.Stat(canceled.partial); os.IsNotExist(err) {
		if err := records.WriteFile(canceled.partial, []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
	} else if runtime.GOOS != "windows" {
		t.Fatal("left the canceled partial")
	}
	if err := b.publish(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.v.Verdict = "failed"
	if err := b.publish(t.Context()); err == nil {
		t.Fatal("overwrote prior receipt")
	}
	data, err := records.ReadFile("receipt.json")
	if err != nil || !strings.Contains(string(data), "passed") {
		t.Fatalf("lost original %s %v", data, err)
	}
	// Windows lets another program refuse the removal this checks.
	if left, err := fs.Glob(records.FS(), "*.partial"); runtime.GOOS != "windows" && (err != nil || len(left) != 1 || left[0] != canceled.partial) {
		t.Fatalf("partial receipts %v %v; want only the one put back", left, err)
	}
}

func TestVerifyCombinationNoPolicyFallback(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("PATH fixture with Unix symlinks")
	}
	r, opt := verificationPair(t, "AB")
	marker := filepath.Join(t.TempDir(), "ran")
	writeCheck(t, opt, "echo ran > '"+marker+"'")
	path := t.TempDir()
	for _, tool := range []string{"git", "bash"} {
		src, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(src, filepath.Join(path, tool)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", path)
	opt.Policy, opt.TrustedLocal = filepath.Join(path, "policy"), false
	if err := os.WriteFile(opt.Policy, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := verifyPair(t, r, opt, "inconclusive", "send"); got.Stage != "check inputs" {
		t.Fatalf("missing gate: %+v", got)
	}
	if err := os.WriteFile(filepath.Join(path, tools.GateName), []byte(`#!/bin/sh
if test "$1" = check; then echo '{"version":"adanext-exec/1","decision":"allow"}'; exit; fi
echo 'adanext-exec: refused' >&2
exit 125
`), 0700); err != nil {
		t.Fatal(err)
	}
	if got := verifyPair(t, r, opt, "inconclusive", "send"); got.Stage != "check" || got.CheckExit != nil {
		t.Fatalf("refusal: %+v", got)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("ran locally")
	}
}

func TestVerifyCombinationUsesSelectedShellThroughGate(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Unix shell fixture")
	}
	r, opt := verificationPair(t, "AB")
	dir := t.TempDir()
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	opt.Policy, opt.TrustedLocal = filepath.Join(dir, "policy"), false
	writeCheck(t, opt, `test "$SELECTED" = yes`)
	for name, script := range map[string]string{
		"policy": "{}",
		"bash":   "#!/bin/sh\nexport SELECTED=yes\nexec /bin/sh \"$@\"\n",
		tools.GateName: `#!/bin/sh
if test "$1" = check; then
  decision=allow
  case "$(cat)" in *SELECTED*) test -e "$0.block" && decision=refuse;; esac
  echo '{"version":"adanext-exec/1","decision":"'"$decision"'"}'
  exit
fi
shift
if test "$1" = --shell; then exec /bin/sh -c 'exit 1'; fi
while test "$#" -gt 0 && test "$1" != --; do shift; done
shift
exec "$@"`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	verifyPair(t, r, opt, "passed", "send")
	if err := os.WriteFile(filepath.Join(dir, tools.GateName+".block"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if got := verifyPair(t, r, opt, "inconclusive", "send"); got.CheckExit != nil {
		t.Fatal("script denial ignored")
	}
}

func TestVerifyCombinationFailsWhenReceiptAlreadyExists(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Unix gate fixture")
	}
	r, opt := verificationPair(t, "AB")
	dir := t.TempDir()
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	opt.Policy, opt.TrustedLocal = filepath.Join(dir, "policy"), false
	if err := os.WriteFile(opt.Policy, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, tools.GateName), []byte(`#!/bin/sh
if test "$1" = check; then echo '{"version":"adanext-exec/1","decision":"allow"}'; exit; fi
while test "$#" -gt 0 && test "$1" != --run-id; do shift; done
test "$1" = --run-id || exit 121
set -C
printf existing > "../../$2.json" || exit 120
`), 0700); err != nil {
		t.Fatal(err)
	}
	v, err := VerifyCombination(t.Context(), r.ID, []string{"send"}, opt)
	if err == nil || v.Stage != "receipt" || v.Verdict != "inconclusive" || v.CheckExit == nil || *v.CheckExit != 0 || v.Cleanup != "removed" {
		t.Fatalf("publication: %+v %v", v, err)
	}
	data, err := os.ReadFile(filepath.Join(runlog.Home(), "verifications", v.ID+".json"))
	if err != nil || string(data) != "existing" {
		t.Fatalf("receipt collision: %q %v", data, err)
	}
}
