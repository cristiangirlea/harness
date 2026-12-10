package batch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/cristiangirlea/harness/internal/agent"
	"github.com/cristiangirlea/harness/internal/flow"
	"github.com/cristiangirlea/harness/internal/remote"
	"github.com/cristiangirlea/harness/internal/resolve"
	"github.com/cristiangirlea/harness/internal/runlog"
	"github.com/cristiangirlea/harness/internal/tools"
)

type PlanSpec struct {
	Backend string `json:"backend,omitempty"`
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
	Prompt  string `json:"prompt,omitempty"`
	Off     bool   `json:"off,omitempty"`
}

type PlanResult struct {
	Backend string       `json:"backend,omitempty"`
	RunID   string       `json:"run_id,omitempty"`
	Result  agent.Result `json:"result"`
	Commit  string       `json:"commit,omitempty"`
	Files   []string     `json:"files,omitempty"`
	Error   string       `json:"error,omitempty"`
}

const plannerInstructions = "\n\nYou are the planner. Another model will implement this change. Do not implement it.\n" +
	"Write .hrn/plan.md relative to the repository root with these sections:\n" +
	"1. Requirements, including edge cases.\n" +
	"2. Each function to add or change, in order, with its exact signature, contract (inputs, output, errors), edge cases and file.\n" +
	"3. The tests and which function each checks.\n" +
	"Then write those tests in the repository's own test files, one or more per function, testing only what that function provides. " +
	"They may fail or not compile until the code exists. Change no non-test source file and do not commit."

const implementPlanInstructions = "\n\nRead and implement the plan in .hrn/plan.md one function at a time, in its order. " +
	"The tests it names are the specification and must not be changed or deleted. Run them and fix the code until they pass."

func (p *PlanSpec) validate() error {
	if p == nil || p.Off {
		return nil
	}
	if strings.TrimSpace(p.Backend) == "" {
		return errors.New("plan: backend is required")
	}
	var retry []string
	if err := checkBackends(p.Backend, &retry); err != nil {
		return fmt.Errorf("plan: %w", err)
	}
	if err := agent.ValidateOptions(agent.Options{Effort: p.Effort}); err != nil {
		return fmt.Errorf("plan: %w", err)
	}
	return nil
}

func (t Task) planFor(spec *Spec) *PlanSpec {
	p := t.Plan
	if p == nil {
		p = spec.Plan
	}
	if p != nil && p.Off {
		return nil
	}
	return p
}

const hrnIgnoreContents = "*\n"

func openPlanDir(dir string) (*os.Root, error) {
	root, err := openPlainRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := root.Mkdir(".hrn", 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := root.Lstat(".hrn")
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New(".hrn must be a plain directory")
	}
	planDir, err := root.OpenRoot(".hrn")
	if err != nil {
		return nil, err
	}
	if opened, err := planDir.Stat("."); err != nil || !os.SameFile(info, opened) {
		planDir.Close()
		return nil, errors.New(".hrn changed while it was being opened")
	}
	return planDir, nil
}

func writePlanFile(root *os.Root, name string, data []byte) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	return errors.Join(err, file.Close())
}

// Remove a stale plan before planning and replace any edits to it before the next attempt.
func putPlan(ctx context.Context, dir string, plan []byte) error {
	root, err := openPlanDir(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if info, err := root.Lstat(".gitignore"); errors.Is(err, os.ErrNotExist) {
		if err := writePlanFile(root, ".gitignore", []byte(hrnIgnoreContents)); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if !info.Mode().IsRegular() {
		return errors.New(".hrn/.gitignore must be a regular file")
	}
	g, err := newAgentGit(ctx, dir)
	if err != nil {
		return err
	}
	defer g.close()
	if _, err := g.out(ctx, "check-ignore", "-q", "--", ".hrn/plan.md"); err != nil {
		return fmt.Errorf(".hrn/plan.md must be ignored by Git: %w", err)
	}
	if err := root.Remove("plan.md"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if plan != nil {
		return writePlanFile(root, "plan.md", plan)
	}
	return nil
}

func (s *taskRun) planStage(task agent.Task, p *PlanSpec) (err error) {
	result := PlanResult{Backend: p.Backend}
	report := func() {
		snapshot := result
		s.tr.Plan = &snapshot
		cur := s.tr
		cur.Status = StatusRunning
		s.progress(cur)
	}
	event := planEvent(s.t.ID, result)
	defer func() {
		if err != nil {
			result.Error = err.Error()
		}
		report()
		end := planEvent(s.t.ID, result)
		if end.Run == "" {
			s.fw.Emit(event)
		}
		s.fw.Emit(end)
		s.notify(Event{Task: s.t.ID, Kind: "info", Text: result.Summary()})
	}()
	s.notify(Event{Task: s.t.ID, Kind: "info", Text: result.Summary()})
	if err := putPlan(s.ctx, task.Dir, nil); err != nil {
		return fmt.Errorf("preparing .hrn/plan.md: %w", err)
	}
	b, err := agent.Get(p.Backend)
	if err != nil {
		return err
	}
	env, cleanup, err := batchEnv(task.Dir)
	if err != nil {
		return err
	}
	defer func() {
		if err := cleanup(); err != nil {
			s.notify(Event{Task: s.t.ID, Kind: "info", Text: "removing temporary folder: " + err.Error()})
		}
	}()
	task.ChildEnv, task.Knowledge = env, remote.SearcherFromEnv
	task.Mode, task.Model, task.Effort = agent.ModeAuto, p.Model, p.Effort
	task.Purpose, task.NoCommit = "plan", true
	task.Prompt = s.t.Prompt + plannerInstructions
	if p.Prompt != "" {
		task.Prompt += "\n\n" + p.Prompt
	}
	if task.Lean == nil && agent.AppliesLean(b) {
		task.Lean = agent.Bool(true)
	}
	turnDefault := !s.spec.NoTurnDefault && resolve.ApplyTurnDefault(&task, b.Name())
	setup := agent.ResolveBackendSetup(b, &task)
	rec, err := runlog.Create(b.Name(), task, setup)
	if err != nil {
		return fmt.Errorf("creating plan run record: %w", err)
	}
	result.RunID, task.RunDir = rec.ID(), rec.Dir()
	event.Run = result.RunID
	s.fw.Emit(event)
	report()
	if turnDefault {
		rec.Event(agent.Event{Time: time.Now(), Kind: agent.EventInfo, Text: resolve.TurnDefaultInfo})
	}
	result.Result = agent.Run(s.ctx, b, task, rec.Event)
	closeErr := rec.Close(result.Result)
	if result.Result.Status != agent.StatusOK {
		return fmt.Errorf("planner ended with %s: %s", result.Result.Status, result.Result.Error)
	}
	if closeErr != nil {
		return errors.New(runlog.CloseMessage(closeErr))
	}

	root, err := openPlanDir(task.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat("plan.md")
	if err != nil {
		return fmt.Errorf("reading .hrn/plan.md: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New(".hrn/plan.md must be a regular file")
	}
	data, err := readWithin(root, "plan.md", 64<<20)
	if err != nil {
		return fmt.Errorf("reading .hrn/plan.md: %w", err)
	}
	if strings.TrimSpace(string(data)) == "" {
		return errors.New(".hrn/plan.md is empty")
	}

	tips, err := gitTips(task.Dir, s.tr.Branch)
	if err != nil {
		return err
	}
	if tips != s.base+" "+s.base {
		return errors.New("planner moved HEAD or the task branch")
	}
	sha, note, err := commitWorktree(task.Dir, s.tr.Branch, s.t.ID+": plan", commitPlanner)
	if err != nil {
		return fmt.Errorf("committing planned files: %w", err)
	}
	if sha == "" {
		return fmt.Errorf("could not create plan commit: %s", firstOf(note, "worktree missing"))
	}
	result.Commit = sha
	g, err := newAgentGit(s.ctx, task.Dir)
	if err != nil {
		return err
	}
	defer g.close()
	names, err := g.stdout(s.ctx, "diff", "--name-status", "-z", "--no-renames", "--no-ext-diff",
		"--ignore-submodules=none", "--end-of-options", s.base, sha, "--")
	if err != nil {
		return fmt.Errorf("listing planned files: %w", err)
	}
	if names != "" {
		fields := strings.Split(strings.TrimSuffix(names, "\x00"), "\x00")
		if len(fields)%2 != 0 {
			return errors.New("invalid Git output while listing planned files")
		}
		for i := 0; i < len(fields); i += 2 {
			result.Files = append(result.Files, fields[i+1])
			if fields[i] == "D" {
				s.planDeleted = append(s.planDeleted, fields[i+1])
			}
		}
	}
	s.taskBase, s.planText = sha, data
	return nil
}

// Summary is shared by live progress and batch show.
func (p PlanResult) Summary() string {
	status := string(p.Result.Status)
	if p.Error != "" {
		status = "error"
	}
	text := fmt.Sprintf("plan: %s · %s · run %s · commit %s · %d files locked",
		p.Backend, firstOf(status, "started"), firstOf(p.RunID, "-"), firstOf(tools.ShortSHA(p.Commit), "-"), len(p.Files))
	if p.Error != "" {
		text += " · " + tools.OneLine(flow.Redact(p.Error), 160)
	}
	return text
}

func planEvent(id string, p PlanResult) flow.Event {
	status := flow.StatusStarted
	switch {
	case p.Result.Status == agent.StatusCanceled:
		status = flow.StatusCanceled
	case p.Error != "":
		status = flow.StatusFailed
	case p.Result.Status == agent.StatusOK:
		status = flow.StatusOK
	}
	return flow.Event{Step: TaskStep(id) + "/plan", Parent: TaskStep(id), Kind: flow.KindRun,
		Task: id, Name: "plan · " + p.Backend, Run: p.RunID, Status: status, Text: p.Summary()}
}
