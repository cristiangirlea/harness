package batch

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cristiangirlea/harness/internal/gitenv"
	"github.com/cristiangirlea/harness/internal/owner"
	"github.com/cristiangirlea/harness/internal/runlog"
	"github.com/cristiangirlea/harness/internal/tools"
)

// VerifyOptions comes from the operator, never from a task record.
type VerifyOptions struct {
	Check, Policy, Recheck string
	TrustedLocal           bool
	Timeout                time.Duration
}

// VerificationRecipe binds the check to its execution inputs without exposing their contents.
type VerificationRecipe struct {
	Strategy    string        `json:"strategy,omitempty"`
	Check       string        `json:"check_sha256,omitempty"`
	Runner      string        `json:"runner_sha256,omitempty"`
	Git         string        `json:"git_sha256,omitempty"`
	Environment string        `json:"environment_sha256,omitempty"`
	Policy      string        `json:"policy_sha256,omitempty"`
	Gate        string        `json:"gate_sha256,omitempty"`
	Timeout     time.Duration `json:"timeout_ns,omitempty"`
}

// Verification describes a single preview, never permission to merge.
type Verification struct {
	Version       int                `json:"version,omitempty"`
	ID            string             `json:"id,omitempty"`
	Recheck       string             `json:"recheck,omitempty"`
	Inputs        CombinationInputs  `json:"inputs,omitempty"`
	Recipe        VerificationRecipe `json:"recipe,omitempty"`
	Tree          string             `json:"tree,omitempty"`
	Verdict       string             `json:"verdict,omitempty"`
	Stage         string             `json:"stage,omitempty"`
	Conflict      string             `json:"conflict,omitempty"`
	CheckExit     *int               `json:"check_exit,omitempty"`
	CheckDuration time.Duration      `json:"check_duration_ns,omitempty"`
	Evidence      string             `json:"output_sha256,omitempty"`
	Cleanup       string             `json:"cleanup,omitempty"`
	Preserved     string             `json:"preserved,omitempty"`
}

type verifier struct {
	opt                        VerifyOptions
	v                          Verification
	records                    *os.Root
	env                        []string
	git, gate, runner, command string
	previous                   string
	worktrees                  []string
}

func verificationBatch(id string) (Result, error) {
	if !idRE.MatchString(id) {
		return Result{}, errors.New("invalid batch ID")
	}
	r, err := LoadResult(id)
	if err != nil || r.ID != id || owner.Of(r.Owner) != owner.Local() {
		return Result{}, errors.New("local batch unavailable")
	}
	return r, nil
}

// VerifyCombination checks a fresh detached candidate and publishes successful receipts under the merge lock.
func VerifyCombination(ctx context.Context, id string, ids []string, opt VerifyOptions) (Verification, error) {
	return verifyCombination(ctx, id, ids, opt, verificationBatch, nil)
}

type verificationGuard struct {
	inputs    CombinationInputs
	recipe    VerificationRecipe
	notify    func(string)
	authorize func() error
}

// A supervisor can verify provisional branches without publishing a passing batch first.
func verifyCombination(ctx context.Context, id string, ids []string, opt VerifyOptions, load func(string) (Result, error), pinned *verificationGuard) (Verification, error) {
	r, err := load(id)
	if err != nil {
		return Verification{}, err
	}
	home, err := filepath.EvalSymlinks(runlog.Home())
	if err != nil {
		return Verification{}, err
	}
	root, err := filepath.EvalSymlinks(r.Dir)
	if err != nil || !filepath.IsAbs(root) || withinPreview(root, home) {
		return Verification{}, errors.New("need separate batch checkout and record home")
	}
	dir := filepath.Join(home, "verifications")
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return Verification{}, err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || !samePreviewDir(dir, info) || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return Verification{}, errors.New("need private verification directory")
	}
	records, err := os.OpenRoot(dir)
	if err != nil {
		return Verification{}, err
	}
	defer records.Close()
	ctx, cancel := context.WithTimeout(ctx, opt.Timeout)
	defer cancel()
	b := verifier{opt: opt, records: records, v: Verification{Version: 1, ID: runlog.NewID(), Recheck: opt.Recheck, Verdict: "inconclusive", Stage: "inputs", Cleanup: "not_started"}}
	for _, task := range r.Tasks {
		if task.Worktree != "" {
			b.worktrees = append(b.worktrees, task.Worktree)
		}
	}
	err = b.preview(ctx, r, ids, dir, pinned)
	if err == nil && ctx.Err() == nil {
		b.v.Stage = "revalidate"
		if pinned != nil {
			pinned.notify("publish")
		}
		current, loadErr := load(id)
		err = loadErr
		if err == nil {
			_, err = snapshotLocked(ctx, current, ids, func(now CombinationInputs) error {
				if !b.v.Inputs.Equal(now) || !b.unchanged() || !b.priorValid() || !samePreviewDir(dir, info) {
					return errors.New("verification inputs changed")
				}
				if err := ctx.Err(); err != nil {
					return err
				}
				if pinned != nil {
					if err := pinned.authorize(); err != nil {
						return err
					}
				}
				b.v.Stage = "complete"
				b.v.Verdict = "passed"
				return b.publish(ctx)
			})
			if err == nil {
				return b.v, nil
			}
			b.v.Verdict = "inconclusive"
		}
	}
	if ctx.Err() != nil {
		err = ctx.Err()
		b.v.Verdict = "inconclusive"
		if errors.Is(err, context.Canceled) {
			b.v.Verdict = "canceled"
		}
	}
	if saveErr := b.publish(context.Background()); saveErr != nil {
		b.v.Verdict = "inconclusive"
		b.v.Stage = "receipt"
		return b.v, saveErr
	}
	return b.v, err
}

func (b *verifier) publish(ctx context.Context) error {
	data, err := json.Marshal(b.v)
	if err != nil {
		return err
	}
	// A complete file becomes visible once. An existing receipt is never replaced.
	// A random name lets a second publish pass a partial that Windows would not let go.
	temp := b.v.ID + "." + rand.Text() + ".partial"
	file, err := b.records.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer b.records.Remove(temp)
	_, err = file.Write(data)
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return b.records.Link(temp, b.v.ID+".json")
}

func (b *verifier) preview(ctx context.Context, r Result, ids []string, dir string, pinned *verificationGuard) (result error) {
	v := &b.v
	var err error
	if b.opt.Timeout <= 0 || b.opt.Timeout > maxGateTimeout || b.opt.TrustedLocal == (b.opt.Policy != "") || !gitenv.SupportsNoLazyFetch() {
		return errors.New("unsupported verification settings or Git version")
	}
	if v.Inputs, err = SnapshotCombination(ctx, r, ids); err != nil {
		return err
	}
	v.Stage = "check inputs"
	if v.Recipe, err = b.freeze(); err != nil {
		return err
	}
	if pinned != nil && (v.Recipe != pinned.recipe || v.Inputs.Head != pinned.inputs.Base ||
		v.Inputs.Destination != pinned.inputs.Destination || v.Inputs.Repository != pinned.inputs.Repository) {
		return errors.New("verification recipe changed")
	}
	if b.gate != "" {
		path, e := tools.FindGate(ctx, b.env, b.opt.Policy)
		if e != nil || path != b.gate {
			return errors.New("command policy unavailable")
		}
	}
	v.Stage = "prepare"
	lease, err := newPreviewLease(dir)
	if err != nil {
		if lease != nil {
			v.Cleanup = "preserved"
			v.Preserved = lease.root
		}
		return err
	}
	defer lease.close()
	defer func() {
		v.Cleanup = "preserved"
		v.Preserved = lease.root
		if !errors.Is(result, tools.ErrVerificationChildren) {
			if err := lease.remove(); err == nil {
				v.Cleanup = "removed"
				v.Preserved = ""
				return
			}
		}
		v.Verdict = "inconclusive"
		v.Stage = "cleanup"
		result = errors.New("preview preserved for inspection")
	}()
	git, err := candidateGit(lease, v.Inputs, b.git, b.env)
	if err != nil {
		return err
	}
	v.Stage = "combine"
	listing, err := git.combine(ctx, v)
	if err != nil {
		return err
	}
	v.Stage = "candidate"
	if pinned != nil {
		pinned.notify("check")
	}
	if err := lease.matches(ctx, listing); err != nil {
		return err
	}
	if !b.priorValid() {
		return errors.New("previous pass missing or stale")
	}
	if !b.unchanged() {
		return errors.New("check inputs changed")
	}
	if pinned != nil {
		if err := pinned.authorize(); err != nil {
			return err
		}
	}
	v.Stage = "check"
	deadline, _ := ctx.Deadline()
	start := time.Now()
	if !start.Before(deadline) {
		return context.DeadlineExceeded
	}
	check, err := tools.RunVerification(ctx, b.gate, b.opt.Policy, v.Recipe.Policy, lease.work, v.ID, b.runner, b.command, deadline.Sub(start), b.env)
	v.CheckDuration = time.Since(start)
	if err != nil || check.TimedOut || ctx.Err() != nil {
		return errors.Join(err, errors.New("check incomplete"))
	}
	v.CheckExit = &check.ExitCode
	v.Evidence = digest([]byte(check.Output))
	v.Stage = "postcheck"
	if err := lease.matches(ctx, listing); err != nil {
		return err
	}
	if !b.unchanged() {
		return errors.New("check inputs changed")
	}
	if check.ExitCode != 0 {
		v.Stage = "check"
		if check.ExitCode > 0 && check.ExitCode < 121 {
			v.Verdict = "failed"
		}
		return fmt.Errorf("check exited %d", check.ExitCode)
	}
	return nil
}

// A prior pass must remain readable and identical through the final snapshot.
func (b *verifier) priorValid() bool {
	if b.opt.Recheck == "" {
		return true
	}
	if !idRE.MatchString(b.opt.Recheck) {
		return false
	}
	name := b.opt.Recheck + ".json"
	info, err := b.records.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return false
	}
	data, err := b.records.ReadFile(name)
	if err != nil {
		return false
	}
	if b.previous != "" {
		return b.previous == digest(data)
	}
	var old Verification
	v := b.v
	if json.Unmarshal(data, &old) != nil || old.Version != v.Version || old.ID != b.opt.Recheck || old.Verdict != "passed" ||
		old.Stage != "complete" || old.Cleanup != "removed" || old.CheckExit == nil || *old.CheckExit != 0 || old.CheckDuration <= 0 ||
		!old.Inputs.Equal(v.Inputs) || old.Recipe != v.Recipe || old.Tree != v.Tree {
		return false
	}
	if raw, err := hex.DecodeString(old.Evidence); err != nil || len(raw) != sha256.Size {
		return false
	}
	b.previous = digest(data)
	return true
}

func withinPreview(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func (v *verifier) external(name string) (*os.File, error) {
	if !filepath.IsAbs(name) {
		return nil, errors.New("check and tools require absolute paths")
	}
	path, err := filepath.EvalSymlinks(name)
	if err != nil {
		return nil, err
	}
	if withinPreview(v.v.Inputs.Root, path) || withinPreview(v.v.Inputs.Repository, path) {
		return nil, errors.New("check inputs must be outside the repository")
	}
	for _, wt := range v.worktrees {
		if actual, e := filepath.EvalSymlinks(wt); e == nil && withinPreview(actual, path) {
			return nil, errors.New("check inputs must be outside task worktrees")
		}
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular file")
	}
	return os.Open(path)
}

func (v *verifier) fileSum(path string) (string, error) {
	file, err := v.external(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func (v *verifier) unchanged() bool {
	copy := *v
	recipe, err := copy.freeze()
	return err == nil && recipe == v.v.Recipe && copy.git == v.git && copy.gate == v.gate
}

func (v *verifier) freeze() (VerificationRecipe, error) {
	r := VerificationRecipe{Strategy: "merge-no-ff", Timeout: v.opt.Timeout}
	f, err := v.external(v.opt.Check)
	if err != nil {
		return r, err
	}
	defer f.Close()
	const maxScript = 16 << 10
	data, err := io.ReadAll(io.LimitReader(f, maxScript+1))
	if err != nil || len(data) > maxScript || !utf8.Valid(data) || strings.IndexByte(string(data), 0) >= 0 || strings.TrimSpace(string(data)) == "" {
		return r, errors.New("invalid check file")
	}
	v.command = string(data)
	r.Check = digest(data)
	name, argv := tools.Shell()
	if name != "bash" && name != "sh" {
		return r, errors.New("a POSIX shell is required")
	}
	runner := argv("")[0]
	v.runner = runner
	if r.Runner, err = v.fileSum(runner); err != nil {
		return r, err
	}
	if v.git, err = exec.LookPath("git"); err != nil {
		return r, err
	}
	if r.Git, err = v.fileSum(v.git); err != nil {
		return r, err
	}
	v.env = []string{"LC_ALL=C", "LANG=C"}
	for _, key := range []string{"PATH", "SystemRoot", "ComSpec", "PATHEXT", "HOME", "USERPROFILE", "TMP", "TEMP", "TMPDIR"} {
		if val, ok := os.LookupEnv(key); ok {
			v.env = append(v.env, key+"="+val)
		}
	}
	if v.opt.Policy != "" {
		if v.gate, err = exec.LookPath(tools.GateName); err != nil {
			return r, err
		}
		if r.Gate, err = v.fileSum(v.gate); err != nil {
			return r, err
		}
		if r.Policy, err = v.fileSum(v.opt.Policy); err != nil {
			return r, err
		}
	}
	r.Environment = digest([]byte(strings.Join(append([]string{runtime.GOOS, runtime.GOARCH, runner, v.git, v.gate}, v.env...), "\x00")))
	return r, nil
}
