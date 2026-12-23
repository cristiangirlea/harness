package batch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/gitenv"
	"github.com/cristiangirlea/harness/internal/owner"
	"github.com/cristiangirlea/harness/internal/runlog"
)

const pairCapability = "offline-pair-v1"

var errPair = errors.New("need an authorized offline-pair-v1 fixture")

type pairEnvelope struct {
	Version int       `json:"version"`
	Group   pairGroup `json:"group"`
}

type pairGroup struct {
	ID           string `json:"id"`
	Capability   string `json:"capability"`
	Owner        string `json:"owner"`
	Base         string `json:"base"`
	Deadline     int64  `json:"deadline"`
	PhaseSeconds int    `json:"phase_seconds"`
	Sharing      bool   `json:"sharing"`
	Batch        struct {
		Dir   string     `json:"dir"`
		Tasks []pairTask `json:"tasks"`
	} `json:"batch"`
}

type pairTask struct {
	ID      string `json:"id"`
	Issue   int    `json:"issue"`
	Backend string `json:"backend"`
	Send    bool   `json:"send"`
	Receive bool   `json:"receive"`
	Path    string `json:"path"`
	Propose string `json:"propose"`
	Offer   string `json:"offer"`
}

func readPair(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errPair
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const limit = 16 << 10
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit {
		return nil, errPair
	}
	return data, nil
}

func parsePair(data []byte, opt VerifyOptions) (pairGroup, error) {
	var e pairEnvelope
	if agent.ValidateJSON(data) != nil || json.Unmarshal(data, &e) != nil {
		return pairGroup{}, errPair
	}
	// Comparing both objects also rejects case aliases, nulls and missing false-valued grants.
	canonical, _ := json.Marshal(e)
	var input, expected any
	if json.Unmarshal(data, &input) != nil || json.Unmarshal(canonical, &expected) != nil || !reflect.DeepEqual(input, expected) {
		return pairGroup{}, errPair
	}
	g := e.Group
	if e.Version != 1 || g.Capability != pairCapability || !exchangeID.MatchString(g.ID) || g.Owner != owner.Local() || !fullObjectID.MatchString(g.Base) || len(g.Batch.Tasks) != 2 || !filepath.IsAbs(g.Batch.Dir) {
		return pairGroup{}, errPair
	}
	if g.PhaseSeconds < 1 || g.PhaseSeconds > 300 || g.Deadline <= time.Now().Unix() || g.Deadline > time.Now().Add(time.Hour).Unix() || !opt.TrustedLocal || opt.Policy != "" || opt.Recheck != "" || opt.Timeout <= 0 || opt.Timeout > maxGateTimeout || !gitenv.SupportsNoLazyFetch() {
		return pairGroup{}, errors.New("invalid offline budgets, trust options or unsupported Git")
	}
	a, b := g.Batch.Tasks[0], g.Batch.Tasks[1]
	if strings.EqualFold(a.ID, b.ID) || a.Issue == b.Issue || strings.EqualFold(a.Path, b.Path) {
		return pairGroup{}, errPair
	}
	spec := Spec{Dir: g.Batch.Dir, Parallel: 2}
	for _, t := range g.Batch.Tasks {
		if !exchangeID.MatchString(t.ID) || t.Issue < 1 || t.Backend != "fixture" || !t.Send || !t.Receive || !validAnchor(t.Path) || strings.Contains(t.Path, "/") || !formats(t.Propose) || t.Offer != "" && (len(t.Offer) != 1 || !strings.Contains(t.Propose, t.Offer)) {
			return pairGroup{}, errPair
		}
		spec.Tasks = append(spec.Tasks, Task{ID: t.ID, Prompt: "Offline format fixture", OutputSchema: json.RawMessage(fixtureSchema)})
	}
	return g, spec.normalize()
}

type pairRepo struct {
	git     *agentGit
	inputs  CombinationInputs
	listing string
	entries [2]string
	sources [2]string
	recipe  VerificationRecipe
}

func (p *pairRepo) prepare(ctx context.Context, g pairGroup, opt VerifyOptions) error {
	root, err := filepath.EvalSymlinks(g.Batch.Dir)
	if err != nil {
		return err
	}
	top, err := repoRoot(ctx, root)
	if err != nil || root != top {
		return errors.New("need the project root")
	}
	home, err := filepath.EvalSymlinks(runlog.Home())
	if err != nil || !filepath.IsAbs(home) || withinPreview(root, home) {
		return errPair
	}
	git := p.git
	git.pin = append(git.pin, "GIT_NO_REPLACE_OBJECTS=1", "GIT_GRAFT_FILE="+os.DevNull, "GIT_OPTIONAL_LOCKS=0")
	dir, err := git.out(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	common, err := filepath.EvalSymlinks(filepath.FromSlash(dir))
	if err != nil || withinPreview(common, home) {
		return errPair
	}
	p.inputs = CombinationInputs{Root: root, Repository: common, Base: g.Base}
	if err = p.inputs.readGit(ctx, git); err != nil {
		return err
	}
	if p.inputs.Head != g.Base {
		return errors.New("destination differs from pinned base")
	}
	v := verifier{opt: opt, v: Verification{Inputs: p.inputs}}
	if p.recipe, err = v.freeze(); err != nil {
		return err
	}
	all, err := git.stdout(ctx, "ls-tree", "-r", "-z", g.Base)
	if err != nil {
		return err
	}
	for row := range strings.SplitSeq(all, "\x00") {
		if row == "" {
			continue
		}
		header, path, ok := strings.Cut(row, "\t")
		mode, _, blob := strings.Cut(header, " blob ")
		if !ok || !fs.ValidPath(path) || !blob || mode != "100644" && mode != "100755" {
			return errors.New("unsupported fixture tree entry")
		}
	}
	p.listing, err = git.stdout(ctx, "ls-tree", "-z", g.Base)
	if err != nil {
		return err
	}
	for i, t := range g.Batch.Tasks {
		refs, err := git.stdout(ctx, "for-each-ref", "--ignore-case", "--format=%(refname)", "--", "refs/heads/hrn/"+t.ID)
		if err != nil || refs != "" {
			return errors.New("fixture branch unavailable")
		}
		for entry := range strings.SplitSeq(p.listing, "\x00") {
			obj, name, _ := strings.Cut(entry, "\t")
			if name != t.Path {
				continue
			}
			blob, ok := strings.CutPrefix(obj, "100644 blob ")
			if !ok || !fullObjectID.MatchString(blob) {
				return errPair
			}
			size, err := git.out(ctx, "cat-file", "-s", blob)
			n, parse := strconv.Atoi(size)
			if err != nil || parse != nil || n < 1 || n > 26 {
				return errPair
			}
			source, err := git.stdout(ctx, "cat-file", "blob", blob)
			if err != nil || !formats(source) || t.Offer != "" && strings.Contains(source, t.Offer) {
				return errPair
			}
			p.sources[i], p.entries[i] = source, entry
		}
		if p.entries[i] == "" {
			return fmt.Errorf("task %s needs a regular fixture at the base", t.ID)
		}
	}
	return nil
}

// Build each tree from the original listing, never from another task's output or the user's index.
func (p *pairRepo) publish(ctx context.Context, i int, t *TaskResult, body string, allowed func() error) error {
	git := p.git
	blob, err := git.in(ctx, body, "hash-object", "-w", "--stdin")
	if err != nil || !fullObjectID.MatchString(blob) {
		return errors.New("fixture blob unavailable")
	}
	_, name, _ := strings.Cut(p.entries[i], "\t")
	original := "\x00" + p.entries[i] + "\x00"
	replacement := "\x00" + "100644 blob " + blob + "\t" + name + "\x00"
	listing := strings.Replace("\x00"+p.listing, original, replacement, 1)
	tree, err := git.in(ctx, listing[1:], "mktree", "-z")
	if err != nil || !fullObjectID.MatchString(tree) {
		return errors.New("fixture tree unavailable")
	}
	base := p.inputs.Base
	tip, err := git.out(ctx, "commit-tree", tree, "-p", base, "-m", "Offline format fixture "+t.ID)
	if err != nil || !fullObjectID.MatchString(tip) {
		return errors.New("fixture commit unavailable")
	}
	if err = allowed(); err != nil {
		return err
	}
	if _, err = git.out(ctx, "update-ref", "--no-deref", "refs/heads/"+t.Branch, tip, strings.Repeat("0", len(base))); err != nil {
		return err
	}
	t.Commit, t.BranchMade, t.Imported = tip, true, true
	return nil
}

func (g pairGroup) access(path string, data []byte, common string) (exchangeScope, func() exchangeAccess) {
	scope := exchangeScope{Batch: g.ID, Owner: g.Owner, Repo: digest([]byte(common)), Base: g.Base, Deadline: g.Deadline, Sharing: g.Sharing}
	var grants [2]exchangeGrant
	for i, t := range g.Batch.Tasks {
		scope.Members[i] = exchangeMember{Task: t.ID, Backend: t.Backend, Run: runlog.NewID(), Generation: 1}
		grants[i] = exchangeGrant{Send: t.Send, Receive: t.Receive, Backend: t.Backend == "fixture"}
	}
	return scope, func() exchangeAccess {
		current, err := readPair(path)
		if err != nil || !bytes.Equal(current, data) || owner.Local() != scope.Owner {
			return exchangeAccess{Scope: scope}
		}
		return exchangeAccess{Scope: scope, Grants: grants}
	}
}
