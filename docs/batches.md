# Batches and worktree cleanup

[← README](../README.md)

## Batches

`hrn batch tasks.json` runs every task in the file against one repository, `parallel`
agents at a time, each in its own git worktree on its own branch. After an agent
finishes, the gate commands run in that worktree; a task whose run or gates fail is
retried on the next backend in `retry`. Every attempt is an ordinary recorded run.

```json
{
  "parallel": 3,
  "backend": "claude",
  "mode": "yolo",
  "gate": ["go build ./...", "go test ./..."],
  "retry": ["opencode"],
  "tasks": [
    {"id": "fix-add", "prompt": "add() in math.go subtracts. Fix it and add a test."},
    {"prompt": "Make list_files skip .venv directories.", "backend": "api", "gate": ["go test ./internal/tools"]}
  ]
}
```

`dir` (default: the file's directory) is any path inside the repository. Task fields
override the file's defaults of the same name; `id` defaults to `t1`, `t2`, …. A task's
`"gate": []` is refused: leave `gate` out to use the spec's gates, or move the gates onto
the tasks that need them (an answer-only task then has none), so a record reads as the run ran.

Every shared run option (`agent.Options`) is a spec field under the same name with
underscores (`--max-turns` is `max_turns`, `--max-cost` is `max_cost_usd`), on the spec
or on a task; the MCP `run` tool takes the same names. They are one struct in the code
(`agent.Options`), so the three cannot drift apart. A task's value replaces the spec's;
a switch a task turns on stays on, except `lean` and `skills`: lean is on by default for
tasks on claude and codex and a task can set it to `false` (see
[What a run loads](backends.md#what-a-run-loads)); a task's own `mcp` list replaces the spec's, and an
empty list (`"mcp": []`) means no servers at all, not even `~/.hrn/mcp.json`. Every list
is checked before the first task starts.

`issue` names the GitHub issue a task works on (`owner/name#N`, its URL, or `#N` for the
repository's origin) and `take_over` takes that issue from its holder; a task's `issue` replaces
the spec's, and `take_over` only turns on. Before any task starts the batch refuses two tasks
that name the same issue, naming both, and takes every task's lease (run `<batch id>/<task id>`,
branch `hrn/<task id>`, and the task's or spec's `backend` only when one is set, since routing
picks an unset one later); if one is held, it gives back those it took and starts nothing. Each
task gives its issue back when it ends, is canceled, or the batch cannot save its record; lease
notes print as `[task] …` lines (see
[Issue leases](workspaces.md#issue-leases)).

Each task may also set `purpose`: `review`, `debug`, `implement`, `refactor`,
`test`, `research`, `plan` or `ops`. It is a task field, not a spec-wide default.
An invalid value is refused before any task starts. If omitted or empty, a valid
`Purpose: <category>` header on the first non-blank prompt line supplies it (see
[Declared purpose](commands.md#declared-purpose)). The effective declaration is
saved on the batch task result and each attempt's `agent.Task`, without changing
the prompt.

When writing implementation prompts for this repository, include the comment rule in
one line: "Comments say why, not what: one line, three at most; no issue numbers,
dates or review history in code."

For each task hrn creates branch `hrn/<id>` from the current `HEAD` (uncommitted changes
in the main worktree are not included) and gives it a worktree (see below), runs the
agent there, then the gates in order, stopping at the first non-zero exit or after 15
minutes. Whatever the agent left is committed on the branch as `<id>: <prompt>`, pass or
fail, so the work is on the branch whatever happens to the worktree; if that commit fails
(no git identity, a pre-commit hook) the task ends as `error` and the work stays
uncommitted in the worktree. An agent that commits its own work on the branch and leaves nothing
uncommitted gets no extra commit; the task records the branch's tip, so `diff` and merge see its
work. hrn reads the branch's tip and `HEAD` before and after the agent runs: when the agent
moved either itself (a commit of all or part of its work, a reset, a rename, a commit on another
branch or on none), the attempt records `agent_committed` and `hrn batch show` marks the task
`agent committed`. A tip that no longer contains the base (the agent reset or
rewrote the branch below it) is not recorded, since merging it would revert the base;
the attempt's error says so. Attempt notes appear beneath the task in `hrn batch` and
`hrn batch show`, and in MCP batch summaries as separate text lines and the optional
`notes` list on each task, including notes from earlier attempts and passing tasks.
Work the agent left uncommitted after moving `HEAD` off the task's branch
(detached, or onto another branch) is not committed there. The same rule applies
when the agent leaves a clean tree with `HEAD` off the task's branch at a commit
different from that branch's tip: the task ends as `error` (`canceled` if the batch
was stopped), saying where `HEAD` was and naming the off-branch commit's short SHA.
There is no retry or continuation; the worktree and any slot holding it stay in place,
the recorded commit is unchanged, and merge refuses the task. The failed attempt and
its note also appear in `hrn flow`, including when its flow is rebuilt from the saved
batch record. An agent that returns to its branch, or leaves `HEAD` at the task
branch's tip without uncommitted work, behaves as before. hrn writes `.hrn/.gitignore`
so the worktrees never show up
in the repository's status.

### Slots or fresh worktrees

By default (`"worktrees": "slots"`) a task runs in one of the repository's reusable
[slots](workspaces.md), `<main checkout>/.hrn/slots/<n>`, so a `target/` or
`node_modules/` built by an earlier task is still there and the gates build only what
changed. Each running task leases a slot of its own, holding it with a lease that names
the hrn process. Its slot bound is `max(parallel, 5)`, capped at 10, counting
running tasks' and kept slots (below) together. It tries the slot
numbers from 1 that hold that many slots other than sessions' (`hrn ws take`,
a lease without a pid, held until `hrn ws free`), worked out again at every
try: with a five-slot bound, a session on slot 2 makes it try 1 and 3 to 6,
one on slot 10 changes nothing, and a session that takes a slot in the range
just as a task tries it widens the range at once (up to three times in a row;
a fourth session arriving in that instant fails the task rather than retrying
for ever). The range never passes slot 10; when no slot through 10 can be used,
the task waits or fails with the repository limit named. So a batch never
waits on a session, and its own slots stay bounded whatever the sessions do.

To lower the ceiling, set `{"max_slots": 3}` in `<main checkout>/.hrn/ws.json`.
The same setting in `<hrn home>/ws.json` (`$HRN_HOME`, or `~/.hrn`) supplies a
machine default; the repository file wins. With neither file, the bounds above
stay unchanged. The value must be an integer from 1 to 10. An unreadable file,
invalid JSON or an invalid or missing `max_slots` stops slot acquisition with an
error naming the file, rather than falling back to another limit.

A configured limit caps both the batch's slot bound and the highest slot number
it tries, even when `parallel` is larger or sessions hold the low-numbered slots.
Tasks still wait for process-held slots as above; the waiting text names the limit
and its file. If no slot can come free, they fail as below. The same limit applies
to `hrn ws take`, which refuses a larger `--max`.

The task's branch is
made from the batch's base and checked out in the slot. When the task ends, pass, fail or
error, the slot is detached at the base and given back. Its ignored files stay for the
next task, and the work stays on branch `hrn/<id>`, which `diff`, `merge` and `rm` read.
An agent that ends on an empty orphan branch has no commits to keep; its slot is
detached at the base and given back too.
A failed task's line reads `branch hrn/<id> kept` rather than naming a folder, and the
record names the slot each task ran in (`worktree` and `slot`).

When every slot it tries is taken by another batch, or by this batch's own running
tasks once it holds as many as it may, a task does not fail:
it says it is waiting and which slots are held, looks again every 5 seconds, and is
canceled with the batch. A lease it cannot read keeps it waiting too, since one being
written reads on the next look. When such leases are all it is waiting for and every one has
stayed unreadable for 30 seconds (an empty or broken lease file, or a `<n>.lease.takeover`
file a crash left), no process will free them, so the task fails as `error` naming each file.
Check the slots with `hrn ws list`. A lease that stays unreadable, or a left `.takeover` file,
may be removed only while no hrn command at all runs on this repository, no `hrn ws` and no
`hrn batch`. A live take creates its lease empty and writes it next, before anything works in
the slot, so removing an empty lease lets a second take have the slot while the first goes on.
A live `hrn ws free` or takeover holds the `.takeover` file while the lease it guards may name
a dead process, and removing it lets another take in, whose fresh lease the free then removes.
Check with Task Manager or `tasklist | findstr hrn` on Windows, `pgrep hrn` elsewhere. When none can come free, because the rest are sessions', skipped
for what is in them or kept by this batch's own tasks (below), it fails as `error` instead. A slot that still holds files when its task ends (the commit
failed, or the agent left them off the task's branch), or an agent commit off the task's
branch (detached or on another branch, at a different tip), is not
given back: the task's error says `slot <n> kept` and why. Its lease
goes stale once hrn exits. Later takes still skip uncommitted work or a commit on no
remote, branch or tag; a clean slot whose commit is on the agent's other branch may
then be reused, with the commit still on that branch. To keep its work and free it,
see [A slot a batch kept](workspaces.md#a-slot-a-batch-kept).

`"worktrees": "fresh"` keeps the older behaviour, for a build from nothing: each task gets
a new worktree `.hrn/worktrees/<id>`, kept after the batch until `hrn batch rm`. Any other
value is refused before anything runs. `hrn eval` uses fresh worktrees unless its spec
says otherwise, because its judge reads each cell's worktree after the batch; it refuses
`slots` together with a judge.

A task can also set `expect`, a regular expression (Go RE2) its final answer must match.
It is checked before the gates and reported as one, `expect /pattern/`, so a task whose
answer is the deliverable can fail on what it said: `"expect": "(?i)^no\\b"` for "is
there a race here? answer yes or no". A retry after a miss is shown the answer it gave.

Gates run in the worktree the agent just edited, so an agent can make them pass by
weakening the tests. `protect` names the files the gates rely on, as globs relative to
the repository in which `**` stands for any number of folders:
`"protect": ["**/*_test.go", "scripts/check.sh"]`. After an attempt's run ends `ok`, hrn
compares those files with the batch's base, committed or not; a file the agent added is
not a change, a modified or removed one is. The attempt's record lists them under
`protected` and the batch shows `! protected files changed: ...`. `protect_mode` says what
that means: `report` (the default) keeps the verdict, `fail` fails the attempt before its
gates run, as a gate named `protect ...` whose output lists the files, so a retry is told
which ones to restore. A task's `protect` and `protect_mode` replace the spec's. Evals
default to `fail`.

`protect` catches an agent that changes those files; `hide` keeps it from reading them.
It takes the same globs: `"hide": ["fixtures/*/checks/**", "suites/**"]`. Before an
attempt's agent starts, hrn removes from the worktree every file tracked at the batch's
base that matches, keeping the bytes git checked out, and the batch shows
`hid N files from the agent`. When the run ends, however it ends, hrn writes those bytes
back before the `protect` check and the gates, so a gate sees the files unchanged and
anything the agent put at a hidden path (a file, a folder, a link) is replaced. A retry
or a carry-on hides them again. The attempt's record counts them under `hidden`; a
matching file that is missing or is not a regular file is left alone and not counted.
The hidden files are held in memory, 64 MiB at most per attempt; past that nothing is
removed and the task fails as below.
If the files cannot be removed the agent is not started, and if they cannot be put back
nothing is committed and no gate or retry runs: either way the task fails with an error
that starts `hide:` and its worktree is kept. A task's `hide` replaces the spec's.
While the agent runs, the hidden paths are marked `skip-worktree` in the worktree's index.
`git status`, which some CLIs show their agent at the start, then does not name them, and an
agent that commits everything does not commit them as deleted. hrn clears the marks when it puts
the files back. If hrn itself is killed in between, the files stay missing and the marks stay, so
`git status` does not say so; the slot is not reused and `hrn batch rm` refuses the worktree. There,
`git ls-files -v` shows the marked paths with an `S`; `git update-index --no-skip-worktree PATH`
clears a mark and `git checkout -- PATH` brings the file back. In a sparse checkout
`git sparse-checkout reapply` does both.
Hiding is not a sandbox: the files stay in git's object store, so an agent that may run
git can still read them with `git show`. Tell the agent not to run git, or use a mode
that does not allow it.

### A plan stage

Set `plan` on the batch spec to run a planner before each task's first implementation
attempt. A task's `plan` replaces the spec's entire object. Use `"plan": {"off": true}`
on a task to skip planning. An enabled plan requires a backend. It can also set
`model`, `effort`, and `prompt`, which adds guidance after the planner instructions.
A task with an enabled plan cannot use `retry_k` of 2 or more. With `command_gate`, only the
api backend can plan: the planner runs in `auto`, which the CLI backends do not take with the
gate on, so a spec that names one of them is refused when it loads.

```json
{
  "backend": "api",
  "plan": {"backend": "codex"},
  "gate": ["go test ./..."],
  "tasks": [{"id": "fix-x", "prompt": "Fix the boundary condition."}]
}
```

The planner runs in `auto` mode in the task worktree. It writes the requirements,
function contracts and test outline to the ignored `.hrn/plan.md`, and writes the tests
in the repository's test files. The task's `hide` globs also apply to the planner, and
changes to matching paths fail the plan stage. A failed planner or a missing or empty plan
file ends the task before any implementation attempts. When the planner leaves the task
branch and its tip in place, hrn saves leftover work in an `<id>: plan (failed)` commit
if there are changes. hrn removes the plan file when the task ends.

The `<id>: plan` commit becomes the task base for its attempts and fresh retries. Before
each attempt, hrn restores the plan file and tells the implementer to follow it in order.
The files changed by the planner are locked by exact path against the plan commit, and
changes fail the protect gate. Other protected paths keep their configured
`protect_mode`. The plan record reports planner changes matching the task's `protect` globs
under `protected`. Those changes leave the plan stage's verdict unchanged in every protect
mode. A passing branch includes the plan commit even if implementation leaves
no further changes. The batch record, `hrn batch show` and `hrn flow` include the plan
stage and its run ID.

### Best-of-k retries

Set `"retry_k": 3` on the spec or a task to try different brief additions after a
failed task. Values from 2 to 5 are accepted; a task value overrides the spec.
After the ordinary attempts fail, the last attempt's backend proposes additions, and each
candidate runs from the same base with the same gates and per-attempt budgets.
Candidates run concurrently and wait for available slots in slot mode. Passing
gates choose the winner: among passing candidates the fewest total input and
output tokens wins, with proposal order breaking equal-token ties. The batch
record keeps each addition, run ID, gate results, token total and winner flag.
If none passes the task stays failed; losing candidate branches and worktrees
are removed. Anything that cannot be removed stays claimed in the record (see
[run records](run-records.md)), so `hrn batch rm` and `hrn gc` can finish the
job. Evals refuse `retry_k`.

With `command_gate`, only the api backend can propose additions, since that step runs in
`readonly`. So a spec is refused when it loads if a task that can fail a gate (`gate`,
`expect`, or `protect` with `"protect_mode": "fail"`) ends its `retry` with a CLI backend, or
has no `retry` and runs on one. A task that names no backend is checked once hrn has picked
one, and ends with the same error before its first attempt.

A failed attempt is retried on each backend named in `retry`, in order. The same name
may repeat, and `"retry": ["claude"]` after `"backend": "claude"` is the common case: a
second try with the same model, told what went wrong. A retry on a backend other than
the first attempt's drops the model and effort named or routed for that first backend,
and its record carries no `routed_by`, unless the first attempt was routed and its
purpose has a fallback for the retry's backend (see
[Routing by evidence](evaluations.md#routing-by-evidence)): the retry then runs the
fallback's model and effort. How the retry starts depends on how the attempt failed.

With retrieval enabled, a same-scope retry after a failed gate searches again using
bounded failure evidence and the first attempt's pinned knowledge version. A change
of backend, model or retrieval scope is refused rather than silently repinned: a spec
or task with retrieval on whose `retry` names a backend other than the task's is refused
when the batch starts. When an attempt reaches its usage limit, or the first attempt or a
retry would move to the partner because the backend's limit is remembered, the task ends
there (status `fail`, its error saying the switch to the partner was skipped because
retrieval is bound to the task's backend) and nothing runs on the partner. A retry after required
retrieval failed before anything was pinned (the control service was unreachable, say)
searches afresh; once a pin is recorded, every retry honours it.

| Previous attempt | Next attempt |
|---|---|
| ran to the end, a gate failed | continues in the same worktree, on top of the work already committed, with the failing gate command, its exit code and output appended to the prompt |
| stopped at its plan's usage limit | continues in the same worktree, told that the limit stopped it and shown its last message |
| failed, refused or was cut short | starts afresh from the base commit (a new worktree, or the same slot with its branch reset to the base; the earlier attempt's commit leaves the branch, as a removed worktree's branch did; git's reflog still has it for a while), with one line saying how the previous attempt ended |

Backend preferences apply to both the spec's and each task's `backend` and `retry`.
A disabled primary backend is refused. Retry filtering preserves order and repeated
names, removes disabled entries, and refuses a nonempty list that becomes empty.
An explicit empty task retry list still overrides the spec's retries. See
[Backend preferences](backends.md#choosing-which-backends-hrn-may-use).

An attempt that ends `limited` is carried on by its ready enabled partner first, as
an extra attempt that does not use up a `retry` entry, and an attempt meant for a backend
whose limit is remembered starts on that partner (see [When a plan's usage limit is
reached](backends.md#when-a-plans-usage-limit-is-reached)). When both are limited, the attempt is
skipped, and a task with nothing left to run fails without starting an agent, its error
saying why. `no_switch` turns this off, and a `no_switch` attempt meant for a backend with
less than 10% left in a current window is skipped the same way rather than started on what is
left of the plan; `wait_limit` does not wait for that window. With `wait_limit` set (a duration, on the spec or a
task), the attempt waits instead for the soonest reset `limits.json` remembers for either
backend, when that reset is within the limit, and then starts on that backend. The wait is an
`info` event and a `waiting` decision step in the flow naming the backend and the reset time.
With no remembered reset, or one further off than the limit, the attempt is skipped as before.
An attempt that ends `limited` with no partner ready to carry it on (limited too, not
installed, billing per token, or `no_switch` set) waits the same way, and its work is
carried on on the backend and account that reset; with `no_switch` only its own backend's
and account's reset counts. A task with a retrieval pin waits only for its own backend, since
it cannot move to the partner. A partner kept out by more than its limit is never waited
for. `wait_limit` bounds all of a task's waits together, over every `retry` entry and
carry-on: the bound is a deadline set at the first wait, so the agents' working time between
waits counts against it too, later waits get what is left, and once it is spent the task never
waits again (a 1h wait before the first attempt under a 2h `wait_limit`, then a 1h attempt
that ends `limited`, leaves nothing to wait with). Each wait lasts 30 seconds past the reset, counted against
the bound, and the preferences are read again after it: a backend disabled meanwhile, or one
that would now bill per token, is not started. Eval cells neither wait nor back off: each
stays one attempt.

An attempt that ends `error` before any gate ran (a crash, a network error) on a backend that
is installed, and left nothing behind (no commit, no change in the worktree, nothing untracked
but hidden files), is an infrastructure error: it is retried on the same backend and account,
without routing again, after 5s, then 10s, then 20s, at most three times, before the `retry`
list moves on. An attempt that left work, and a refusal before the agent started (a model
name that is not one, an option the backend does not support, claude refusing to bill per
token), go to the `retry` list at once. Each retry records the delay
it waited as `backoff`, which `hrn batch show` prints; cancelling the batch stops the wait. A
failed gate, a `limited` run, a gated run stopped because a command may have run ungated,
and the other statuses in the table above are never backed off.

A continued attempt commits as `<id>: <prompt> (attempt N)`, so the branch reads as a
sequence of fixes. Each attempt records the prompt it was actually sent, whether it
continued, and `switched_from`, the backend a usage limit moved it from, which `hrn batch
--json` prints.

`hrn batch` refuses to start when tracked files in the repository are modified: every
worktree branches from `HEAD`, so that work would not reach the agents and the batch
would quietly be testing something else. Commit or stash first, or pass `--allow-dirty`
(spec field `allow_dirty`). Untracked files are not counted.

Nothing can answer approval prompts in a batch, so `mode` defaults to `auto` (file edits
allowed, no commands). Use `yolo` when the agent must build or run tests itself; the
gates run either way. Backend names, gate commands, durations and task budgets are all
checked before anything runs.

The [run budgets](commands.md#budgets) are spec fields too (`timeout`, `max_cost_usd`, `task_budget`), and
they apply per attempt rather than per task, so a retry gets its own allowance. A task
may set its own value or change the spec's, but zero means inherit, so it cannot remove
a limit the spec set.

`egress` (a list of host names, spec or task field) gives each attempt's CLI agent its own
allowlisting proxy, as `--egress` does for a run; see
[Egress allowlist](permissions.md#egress-allowlist-advisory). A task's list replaces the
spec's rather than adding to it; an empty list is refused, so a task cannot drop the
spec's proxy. The gate commands do not go through the proxy.

Each attempt gives its agent and gates a temporary folder under `.hrn-gate-tmp` outside
the main checkout and any enclosing Git worktree. This keeps fixture discovery out of
the checkout and avoids cross-volume renames. If that folder cannot be created on the
worktree's volume, it uses the system temporary directory instead. It also falls back
if the parent is a symlink or, on Unix, permits access by other users. The attempt
removes its folder when it ends: `TMP`, `TEMP` and `TMPDIR` point there. `CARGO_INCREMENTAL` is `0` unless the
environment already sets it, or the worktree sets `incremental` under `[profile.dev]`
or `[profile.test]` (or one of their sub-tables) in `Cargo.toml`, `.cargo/config.toml`,
or `.cargo/config`, or under `[build]` in either Cargo config file. Inline tables, dotted
keys and quoted table names are not read. A gate command may set its own values.

Each gate command gets 15 minutes before it is killed with its whole process tree;
`gate_timeout` (e.g. `"90s"`, `"45m"`, at most `24h`) changes that on the spec or on one
task, so a slow integration suite and a quick lint can share a batch. A killed gate fails
with `[timed out after …]` in its output, and its record says why it was killed (`killed`,
`"timeout"` with the `timeout` that applied, or `"canceled"` when the batch was
interrupted, even one that could not start because of it), so every report of it says
`killed after 15m0s (gate_timeout; set "gate_timeout" in the spec to allow more)` or
`canceled` rather than `exited -1`. The watch page's badge keeps that short (`killed ·
gate_timeout 15m0s`, the full text as its tooltip), and a retry is told the gate `was
killed after 15m0s by gate_timeout` without the advice, which is the operator's, so it
does not search the output for a failing test. The time to start the gate's shell counts: a
limit that passes before the shell has started kills the gate the same way, with
`(the command had not started)` in its output.

If the gate shell cannot start, the task fails with an infrastructure reason and
does not use any remaining `retry` backends. This covers a process start error
(including a missing shell interpreter), a shell that started but could not be waited
for (recorded as a wait failure, not a start failure), or a nonzero exit whose output was decoded
from UTF-16 and contains an `HCS_E_*` error code or `The Windows Subsystem for Linux`
launcher diagnostic within the first 1 KiB of decoded output.
The gate records the reason in `infrastructure_error`; the agent's work is still
committed for inspection. Other nonzero exits, including a command not found
inside a running shell, keep the normal retry behavior. Cancellation and
`gate_timeout` keep the behavior described above.

With `command_gate` (`--gate`) on the spec or a task, its gate commands run through the
[adanext-exec](https://github.com/cristiangirlea/adanext-exec) binary in PATH, as the
agent's commands do ([the command gate](permissions.md#batch-gates-through-the-gate)):
`adanext-exec run --shell <shell> --agent hrn --policy <file> --timeout <gate_timeout>
--run-id <attempt's run> -- <command>`, in the same folder, handed the same environment. Gates
are the operator's commands, so that policy refuses nothing; the gate kills the command's whole
tree at `gate_timeout` and adds an audit line under the attempt's run id. Before a
task with gates starts its first attempt, hrn asks the gate for a decision under that policy:
a gate that is missing, is a batch file or does not answer `adanext-exec/1` ends the task with
an error before any agent runs, so no gate runs without it. A command the gate refuses or did
not run, and a gate that cannot start, is an infrastructure failure as above, with the gate's
message as `infrastructure_error`. A timeout, a cancel, the exit code and UTF-16 output read as
they do without the gate, and each such gate's record is marked `gated: true`. The gate's
heavy-command slots are not used yet.

Gate output is decoded from UTF-16 to UTF-8 before it is checked, shortened,
recorded or shown. A little- or big-endian BOM identifies UTF-16; without a BOM,
alternating NUL bytes over the first few code units identify the byte order. One
mixed shape is split, since stdout and stderr can differ in encoding: UTF-16 (with a
BOM or detected as above) ending on a UTF-16 newline, then UTF-8 to the end with no
NUL or other control bytes than tab, newline, carriage return and escape. The split is
made only when the UTF-16 part decodes cleanly and the UTF-8 part does not also read
as clean UTF-16 text in one script, as a short final UTF-16 line in Cyrillic, CJK or
Gurmukhi can; such output is decoded as UTF-16 whole. Output too long to keep whole is
decoded on each side of its `[... N bytes truncated ...]` marker: the head loses a
character the cut ended inside, and the tail is read from the code-unit boundary that
`N` gives (dropping half of a surrogate pair the cut split), or as UTF-8 from its first
whole character, whichever decodes cleanly.

The record goes to `~/.hrn/batches/<id>.json`, written before the first task starts,
again each time a task moves on (an attempt's run starts or ends, a gate finishes, a task
ends) and at the end, so `hrn watch` and `hrn batch show` can follow it; `--json` prints
it, `-v` streams every agent's tool calls. Its `ownership` is 1 in records hrn writes now: a
fresh task owns its worktree and branch only when its `branch_made` says so (older records
lack the field and still load). Ctrl+C
cancels running agents and skips the rest. Exit status is 1 unless every task passed.

### Two-phase offline fixtures

`hrn cooperate` tests whether a suggestion can prevent an incompatible pair of
changes. It accepts exactly two built-in format fixtures. Each worker receives
one input value, without tools, a checkout, native sessions or access to the
other worker's output. No live backend is available. The supervisor reads Git,
imports each result onto its own new `hrn/<id>` branch and runs the checks.
The destination stays put. Use a disposable trusted project and a private
`HRN_HOME` outside it. The external check runs with local privileges.

For example, commit two top-level regular files named `producer` and `consumer`
containing `A` and `AB` respectively, without newlines. Write this envelope
outside the checkout. Supply a unique group ID, the local owner ID, the full
clean HEAD commit, an absolute repository root and a Unix deadline within an hour.
Replace the example deadline before running.

```json
{
  "version": 1,
  "group": {
    "capability": "offline-pair-v1", "id": "delivery1", "owner": "local:tester",
    "base": "FULL_COMMIT", "deadline": 0, "phase_seconds": 30, "sharing": true,
    "batch": {
      "dir": "/absolute/fixture",
      "tasks": [
        {"id":"send","issue":1,"backend":"fixture","send":true,"receive":true,
         "path":"producer","propose":"B","offer":"B"},
        {"id":"read","issue":2,"backend":"fixture","send":true,"receive":true,
         "path":"consumer","propose":"AC","offer":""}
      ]
    }
  }
}
```

All fields are required. The envelope must fit in 16 KiB. Duplicate or extra
fields, retries, planning, switching backends and implicit enrollment are
unsupported. Keep the tasks nested so a plain batch reader rejects this file.
Each positive issue number leases a synthetic task in the common Git directory
through both phases and verification. These local numbers never claim GitHub issues.
Both endpoints must authorize the fixture, sending and receiving even in the
control run. Each worker phase has a shared limit of 1–300 seconds.

Each file and proposal lists distinct uppercase ASCII letters. An offer is
empty or one newly proposed letter. First both workers investigate at the
pinned base with structured answers. Then the supervisor freezes the suggestions.
In the second phase each worker sees its own investigation and only its
addressed snapshot. A suggestion can retain a letter the worker planned to
remove. It cannot introduce a new one. With `sharing: false`, both snapshots
carry zero peer bytes.

Save a trusted check outside the repository, for example in `delivery.sh`.

```sh
case "$(cat consumer)" in *"$(cat producer)"*) exit 0;; *) exit 1;; esac
```

```sh
hrn cooperate --trusted-local --check "$PWD/delivery.sh" pair.json
hrn cooperate show delivery1
```

The same [protected preview](#verify-selected-tasks-together) runs on each
branch and then on both together. The timeout defaults to one minute per check.
Repeat with a fresh ID and branch names at the same base with sharing disabled.
The two individual checks still pass, but the consumer drops B and the combined
check fails. A failed or interrupted group returns nonzero and keeps imported
branches for inspection. Changing or removing the envelope withdraws permission
at the next access. Never resume by replaying the command. Reconcile interrupted
work against the private records and branch tips before starting a new group.

### Verify selected tasks together

Two tasks can pass separately and still break a requirement when combined.
Run a preview before deciding whether to merge. Supply a saved local batch ID,
one or more distinct task IDs, and one trusted check file outside the repository
and task worktrees. For example, save this as `$HOME/checks/delivery.sh` for a
project whose producer writes a format letter and whose consumer lists the
formats it accepts.

```sh
set -eu
format=$(cat producer)
accepted=$(cat consumer)
case "$format" in A|B) ;; *) exit 1 ;; esac
case "$accepted" in *"$format"*) exit 0 ;; *) exit 1 ;; esac
```

```sh
hrn batch verify --trusted-local --check "$HOME/checks/delivery.sh" --timeout 5m \
  20260922-164137-1a216b send read
```

Choose exactly one execution mode. `--trusted-local` authorizes the check to run
as you. Use `--policy /absolute/path/to/policy.json` instead to route it through
[the command gate](permissions.md) with the receipt ID as the audit run ID.
The policy must allow both the script as written and the exact shell invocation
with its absolute executable path. If either is refused, there is no local
fallback. Both modes require a trusted host, toolchain and foreground check.
Neither provides OS isolation. Do not use this command for untrusted execution
or checks that detach processes. Running project code gives it the check's
permissions, including access to the user's files. Keep the verifier and its
dependencies under operator control.

The file is a nonempty UTF-8 shell command of at most 16 KiB, passed as text to
Bash or sh. Use absolute paths for the check and policy. Run from a trusted
environment. Only path, home, system and temporary directory settings are passed
through, with the C locale. The total deadline defaults to 15 minutes and is
limited to 24 hours. Use Git 2.44 or later and a private record home outside
the checkout.

Harness takes a [Git snapshot](run-records.md#run-records) and merges the exact
commits in batch order in a detached worktree with its own local Git metadata.
The source object store supplies objects. No source refs, worktree registration
or destination files are updated. The preview uses ordinary non-squash merges
without custom Git configuration. A conflict names the first step that could
not merge. It does not assign fault.

The check runs in the candidate directory without a `.git` entry. Use a
read-only check of regular files. Symlinks, submodules, checkout conversions
that change blob bytes, and generated files left in the candidate prevent a
pass. Harness compares the files with the candidate tree before and after the
check. It also checks the verifier inputs and takes a fresh snapshot under
the merge lock. Other Git writers can still change a branch afterwards.

The command prints a private [JSON receipt](run-records.md#batch-verification-receipts)
and exits zero only for `passed`. Exit 1 means no pass and exit 2 indicates a
usage error. Add `--recheck RECEIPT_ID` to the same command to require a matching
prior pass, including the tree, checks and timeout. This builds and tests a new
candidate and issues a new receipt. A changed input requires a new explicit
preview without that option. No preview merges, pushes or approves a change.
Check the actual revision again after landing.

### Reading and landing the work

```
hrn batch show 20260922-164137-1a216b     # the same table, during the run or after it
hrn batch diff 20260922-164137-1a216b alpha
hrn batch merge 20260922-164137-1a216b
```

`show` reprints the end-of-run table from the record; a batch still going shows its
tasks as `running` and says how many. The record is written before the first task and
renamed into place, so reading it mid-run gets a whole file, never half of one.

`diff` writes one task's changes to stdout and nothing else, so it pipes into `git
apply` or a pager: the commit against the base the batch branched from, or whatever is
still uncommitted in the worktree when the task never committed. Files git has never
seen cannot appear in a diff, so they are listed on stderr instead. A slot task that
committed nothing has an empty diff, and `diff` says it committed nothing: its slot has
gone back and may hold another task's work by now, or, when the task kept it (`slot <n>
kept`), `diff` says so and the work is still in it (`hrn ws list`).

`merge` merges the branches into whatever the repository has checked out, in spec
order, and never pushes. It takes every task that passed, or the ones you name; a task
that failed its gates is skipped even when named, so nothing unproven arrives by
accident. The tree must be clean first, since the merge would otherwise mix your work
with the agents'. At the first conflict it puts the tree back as it found it, says
which task, and stops — the branches are still there to merge by hand. `--squash`
records one commit per task, `<id>: <prompt>`, instead of a merge commit. Undo a whole
call with the printed `git reset --hard <commit>` command. It names the commit
from before the call and undoes every task merged in it, even if a later task conflicts.

Recorded branches name exact local branches, never tags or revision expressions.
An empty recorded branch or one starting with `-` reports `invalid recorded branch
"<name>"` before a Git command uses it. This also applies to branch cleanup by
`batch rm` and `gc`. Revisions such as the recorded base and commit are passed as
revisions even when files share their names. Merge messages retain Git's branch
names, destination, shortlog and branch-description settings.

Watch, CLI and MCP merges share `<git common dir>/hrn-merge.lock`, a process lease
that refuses concurrent mergers and takes over stale holders. A confirmed watch
merge finishes even if the page disconnects (within a ten-minute limit). If the
merge lands but its receipt cannot be verified, watch reports `merged, commit unknown`;
batch merge records `merged; the commit could not be confirmed` and stops without
resetting the tree. Merge results include an optional `before` commit captured under
the lock for undo guidance. Reload the batch page after a transport error to check the outcome.

`merge --rm` removes the worktree and branch of each task merged in that call,
including tasks merged before a later conflict; skipped and conflicting tasks stay.
It uses the same rules as `batch rm`: dirty worktrees stay and cause an error,
and slot tasks lose only their branch. The printed undo command names the commit
from before the merge; after removal, the task work is only in the reflog. If
removal fails for one task, the output counts only tasks whose worktree or branch
was removed.

`hrn batch rm <id>` removes what a batch made; the record and the run logs stay. For a
slot task that is only its branch `hrn/<id>`: the slot and its lease are not the batch's,
and stay. So is it for a task the record still shows waiting for a slot (hrn stopped
then), whose branch is made before the wait. It refuses while the branch is checked out in a worktree (a task still running).
For a fresh task it removes the worktree and the branch (it refuses a worktree with
uncommitted changes) when the record says the task made them (`branch_made`, set once
git made both, and dropped while a retry makes them again; a task whose record cannot say
so removes them at once, and one whose removal fails claims what is still there): a task that found them there
already, or that hrn left before it had them back, does not own them (they may be another
batch's), and they stay. Records from before the record's `ownership` field never said so:
there every fresh task's worktree goes, except one whose task failed before any attempt
with hrn's own "already exists; remove it or pick another task id" error. A directory git no longer counts as a worktree (on Windows a file
lock can leave one behind) is removed when it is empty and reported when it is not, and
its branch is deleted either way. One task that cannot be cleaned does not stop the
others.

## Clearing merged worktrees

```
hrn gc E:\work            # what would go, and why each worktree stays or goes
hrn gc --apply E:\work    # remove them
```

Worktrees outlive their pull requests: the session that made one rarely comes back, and with
a Rust `target/` or a `node_modules` inside, each can hold gigabytes. `hrn gc` looks at every
linked worktree of the repositories at PATH (a repository, any folder inside one, or a folder
whose repositories are found two levels down; configured roots or the current directory by default) and removes a
worktree only on proof that its work is merged:

When [automatic gc](commands.md#automatic-gc) is enabled, a successful batch merge also
checks the repository's batch-owned worktrees for the same proof of landing. A local merge
alone does not prove that the change reached the remote default branch.
Cleanup errors are warnings and do not change a successful merge's result; inspect the log
before undoing a merge whose worktrees may have been removed. MCP `batch_merge` behaves likewise.

- **On a branch:** GitHub (`gh pr list`) reports no open pull request for the branch, and one
  merged at the worktree's commit, or at a later commit that contains it, more than `--grace`
  ago (default 1h, so a session finishing up after its merge keeps its folder).
- **Made by an hrn batch** (a batch record names the folder): the batch has no task still
  running, and the worktree's commit is on the branch origin names as its default
  (`git ls-remote --symref`), fetched by name just before. A squashed or reworded landing
  is also recognised when the patch id of the task's whole diff, whitespace included but
  line numbers ignored, exactly matches one commit on that branch since their merge base.
  The comparison checks fewer than 2000 non-merge commits. If it reaches that bound or finds
  no exact match, a change that landed split over several commits, or inside a larger one,
  is still recognised when merging the task's commit into that branch is clean and leaves
  the branch's tree exactly as it is (`git merge-tree --write-tree`). A conflict, any
  difference, or a task whose own diff is empty keeps the worktree, so once the branch edits
  those lines again it stays. So does a `merge` attribute on any file the task or the branch
  changed since their merge base (a rename can move the merge to the other side's path), read
  from the branch's `.gitattributes` (and git's own attribute files) for the merge as well:
  a union or a custom merge driver can settle on the branch's side and make a merge look
  clean that dropped the task's change. For the same reason a `merge.default` setting keeps
  it. The branch's patch ids are read once per merge base in a run, streamed from `git log`
  so large binaries are not held in memory. Git older than 2.40 has no
  `patch-id --verbatim`, and the merge check needs Git 2.43 or later; a proof that cannot
  run keeps the worktree. With `--apply`, hrn deletes the task's
  branch with its worktree, including its own commits and messages; the change itself is
  on the default branch.

And only when nothing would be lost with it: the tree is clean (untracked files count), its
ignored files are build output (`target`, `node_modules`, `dist`, `.venv` and the like, or any
folder carrying `CACHEDIR.TAG`, with no repository and no link (symlink or junction) out of the
worktree inside, on every system, since git on Windows deletes through a junction; an ignored `.env` or notes keep it, because `git
worktree remove` deletes ignored files; its `.hrn/` may hold only the worktrees git lists there), it is
not locked (so a slot always stays, even one a batch record names), it holds no worktree that
stays and no separate repository (submodules are checked below), on Windows it has no junction
or directory symlink leading out of it anywhere in it (git deletes through those; on Linux and
macOS it unlinks a link, so a tracked `config -> ../shared/config` does not keep it, and a
tracked folder swapped for a link already shows as a change),
and the current directory is not inside it. Everything else stays and the listing says why: an open or
closed pull request, none at all, commits after the merged one, a detached `HEAD`, uncommitted
files. When `gh` fails (not installed, not logged in) or the fetch does, the worktrees that
needed it stay, and while any batch record cannot be read every worktree stays (it may be the
record of a batch still running). Main checkouts are never touched.

The listing puts the removals first, with the size each one frees and the pull request's URL,
which is the record once the folder is gone. `--apply` checks each one again just before it goes
(its `HEAD`, branch, lock and files, ignored ones included) and leaves one that changed since the
scan, or that holds a worktree that stays, then removes it with `git worktree remove` (never
`--force`) and deletes the branch if it still points at the commit that was checked. git's
removal is not all-or-nothing: one that fails (a file held open on Windows) can leave part of the
folder deleted. Only merged, clean worktrees get that far. If git no longer lists the worktree
and its folder is empty or gone, hrn prunes git's entries, tries to remove the empty folder, and
deletes the branch; a handle that still prevents deleting the empty folder is reported.
Otherwise the branch stays. When git refuses removal because the worktree contains submodules,
hrn checks their trees recursively (including untracked and ignored files). Each submodule's
HEAD must match the commit its parent recorded, it must have no stash, and HEAD and local
branches must have no commits absent from its remote-tracking refs. Deinitialized submodules
keep the worktree because their repositories cannot be checked by this pass, and so does a
submodule repository with linked worktrees of its own (they would lose their repository). If
all checks pass, hrn moves the folder aside (a `.gc-*` sibling), prunes git's entries, deletes
the moved folder and the branch. A failed submodule check, or a folder that cannot be moved
(a file held open on Windows), keeps the worktree and branch whole; so does one git still
lists after the prune (locked meanwhile), which is moved back. A failure partway through
deleting the moved folder is reported with its path, which is left to delete by hand; the
worktree is no longer registered by then, so no later scan sees a half-deleted worktree.
A batch's record stays (`hrn runs prune` can drop
it once its worktrees are gone). Open pull requests are read on their own, so a long history
cannot hide one; with 1000 or more open, no worktree on a branch is removed. Up to 1000 pull
requests of every state are read besides; a branch whose pull request is older stays.

### Build caches

```
hrn gc --free-below 50G E:\work C:\Users\me\cargo-target
```

The same run looks for build caches: folders carrying a `CACHEDIR.TAG` with the convention's
signature, which Cargo writes into every target folder (pytest and ruff tag their caches the same
way), at each PATH and up to two levels down (a `.sec-target` beside its repository, each folder of
a `cargo-target` pool) and inside each worktree that stays, up to two levels down. A cache goes when no build holds it (Cargo keeps
`<profile>/.cargo-lock` locked while it builds: on Windows `LockFileEx` checks it, elsewhere
a non-blocking `flock` does) and nothing has written it for `--idle` (default 24h). Its last write is
the newest time among its profile folders (`debug`, `release`, one under a target triple), their
`deps`, `.fingerprint`, `build` and `incremental` folders, the files directly in a profile, and
anything the walk that sizes it sees inside. With `--free-below SIZE` (`50G`, `500M`), a drive with less
free than SIZE also loses its caches idle past `--min-idle` (default 2h), oldest first, until what
goes would put it above SIZE; free space is asked of the drive (`GetDiskFreeSpaceEx` on Windows,
`statfs` elsewhere), and a drive that cannot answer loses nothing more.
In scan reasons and the free-space report, drives are named by their mount point on Linux and macOS.
After `--apply`, each drive that was below SIZE in the scan reports its actual free space,
whether it reached SIZE or how far it remains below; the listing is still the full set of
removals for that run.

An idle Cargo cache inside a slot is trimmed instead: each profile's `incremental` directory is
removed. GC does not prune deps, fingerprints or build outputs individually because Cargo does not
touch reused artifacts, so their modification times do not identify the latest build's dependencies.
`--slot-cap` is off by default; when set, a cache above the cap is trimmed after `--min-idle` if its
incremental output is at least half the cap. If the cache would still exceed the cap after any
eligible trim, GC removes the whole cache instead; the next build in that slot rebuilds it.
`--free-below` also selects slot trims after `--min-idle` but does not itself remove a whole slot
cache. Dry runs report the removals and the bytes each trim would free. GC holds Cargo locks
while moving incremental folders aside and deleting them; leftovers are retried on the next run
without trimming a newer incremental folder unless it meets an idle, cap or free-space rule.

A cache stays when git tracks a file in it (a tagged test fixture is someone's), when it holds a
repository or a link leading out of it, when the current directory is inside it, or when its lock
cannot be checked. One inside a worktree that goes is not listed: the worktree's removal takes it.
The listing shows each cache's size, last build and verdict; `--apply` checks each one again just
before it goes (still tagged, nothing written since the scan, no lock held, nothing inside that must
stay), moves it aside to a sibling `.gc-<pid>-<unix nanos>-<name>` folder, probes its locks
again (including `flock` on Unix), then deletes its contents with `CACHEDIR.TAG` last. If a
build holds a moved cache's lock, it is moved back and kept. A failed move keeps the original
cache; a failed deletion leaves a tagged `.gc-*` folder for the next run. That leftover is
eligible regardless of `--idle`, after the other safety checks. A cache has no pull request to
stand as its record: the build that needs it again rebuilds it.
