# Run records

[← README](../README.md)

## Run records

New `task.json` and `result.json` files start with `"record_version": 1`. A missing
version reads as 0. hrn also loads records with higher versions and ignores unknown fields.
The command output has its own [JSON version](json-outputs.md).

Non-durable results optionally include `tool_stats`, keyed by tool name, for example
`{"tool_stats":{"read_file":{"calls":2,"errors":1,"result_bytes":120}}}`.
Calls exclude partial call events; errors count error results, and result bytes sum
the UTF-8 byte lengths of result event text before masking. Empty tool names use
the `""` key for both calls and results. Zero counters and absent stats are omitted;
older records still load unchanged, and negative counters are rejected.
On the codex backend, `shell` counts commands, `apply_patch` file edits and
`mcp__<server>__<tool>` MCP calls; with `--gate`, the gate's `run_command` is `shell` and its
other tools keep their names. A file edit counts as an error unless codex reports it
`completed`; one a turn cut off (codex completes it with status `in_progress`) has the result
text "codex ended the turn before the change finished". Calls the stream never shows, such as a code-mode `exec` script
that only lists tools, are read from codex's session rollout after the run and counted under
their own name. Each tool item belongs to the call running when it started; nothing is added
unless the rollout's tool items match the stream's and each one started inside a call.

A claude result with a declared metered target records its name in `provider`.
A named-account CLI result records its account name in `account`.

Records hold the original text; human-facing displays mask secret-looking values, while JSON record output remains unchanged.
Only non-durable api runs carry flags, using the api loop's guard/permission texts
and `run_command`/`write_file`/`edit_file` names; other backends and durable runs carry none.
Results optionally include `refusal_flags`, computed from tool
events without additional file reads or model calls. Each flag holds `kind` (`script`,
`written` or `wrapped`), `rule` (the guard rule or `permission`), `refused` and `later`
call summaries (masked, then cut to at most 200 bytes each), and zero-based `refused_call` and `later_call`
ordinals among non-partial tool calls seen by that invocation of `agent.Run`.
Info events and results do not count, and a carry-on invocation starts counting at zero.
The pass considers at most 20 distinct refusals, deduplicated by rule and command,
and emits at most 20 flags per run. They are textual review signals and never change the run status; see
[Permissions](permissions.md#the-command-guard). Eval variant rows optionally include
`refusal_flags` as the count across all attempts, including reruns. Absent fields
preserve older records' behaviour and still load.
`hrn feed` creates an ordinary record for every valid item, with purpose `none`.
The optional task field `max_tokens` records its requested API output ceiling;
when omitted or zero the API keeps its existing default. Older records still load.
The optional task field `no_tools` records feed's tool prohibition; the Claude
adapter disables built-in tools when it is true, and other CLI backends refuse
it. The API offers no tools. Omitted or false preserves ordinary runs.
The optional task field `no_thinking` records feed's default API thinking opt-out.
When true, the API omits `thinking` and sends `chat_template_kwargs` with
`enable_thinking: false` only to loopback HTTP endpoints. CLI backends ignore it.
Omitted or false preserves adaptive API thinking, so older records still load.
Results may include `evidence` records for gate output and retrieved knowledge entries; events may carry one `evidence` record. Each contains `kind`, a masked `source`, a SHA-256 `hash` of the recorded content, and a masked UTF-8 `excerpt` of at most 2 KiB. Gate output is the stored, capped output. Batch gate evidence is stored on the attempt result. Eval tables optionally include `evidence_counts`, mapping cell IDs to counts across attempts and reruns. Older records without these fields still load.
On Unix, newly created record directories use mode 0700 and record files use mode 0600; existing permissions are not changed.

Batch record saves retry permission errors during rename with growing pauses for up to
two seconds. On Windows, sharing and byte-range lock violations are retried too.
Other rename errors return immediately.

Batch gate output is stored as UTF-8 after decoding detected UTF-16 shell output.
A gate whose shell cannot start or be waited for includes an optional `infrastructure_error`
reason; the task fails with that reason without retrying. A limit that passes before the shell has
started is recorded as a timeout instead. Older gate records
without the field still load. See [Batches](batches.md) for the launcher errors
that count as infrastructure failures. A gate run through adanext-exec (`command_gate`) is
marked `gated: true`; a gate run directly, and an older record, omits it.

A batch attempt carries `did_not_start` when a backend or gate could not start
before any turn or tool call. Its value is the first line of the recorded error;
it is omitted otherwise. Older attempts without the field keep their previous
classification. Eval variant and task rows count these cells in the optional
`did_not_start` integer, separately from `did_not_act`.

A batch attempt that retried its backend after an infrastructure error carries `backoff`,
the delay it waited first (`"5s"`); it is omitted otherwise, and in older records. A run's
`task.json` keeps `wait_limit` when it was set.

The internal `batch.SnapshotCombination` helper reads an already authorized batch and
its local Git refs under the batch merge lock. Its version 1 return value looks like this.

```json
{
  "version": 1,
  "batch": "batch-1",
  "owner": "local",
  "root": "/work/app",
  "repository": "/work/app/.git",
  "base": "1111111111111111111111111111111111111111",
  "destination": "refs/heads/main",
  "head": "2222222222222222222222222222222222222222",
  "tasks": [
    {"id":"send","ref":"refs/heads/hrn/send","tip":"3333333333333333333333333333333333333333"},
    {"id":"read","ref":"refs/heads/hrn/read","tip":"1111111111111111111111111111111111111111"}
  ]
}
```

Keep the resolved checkout and common Git directory private. Select at least one
distinct passed task. The result follows batch order. Each ordinary `hrn/<id>` branch
needs a recorded ownership claim and must still point at its recorded commit.
Here `read` made no commit, so its branch must still point at the batch base.
Legacy ownership and alternate candidate branches are unsupported. The destination
must be a clean local branch. Untracked files count unless ignored. The check refuses
`assume-unchanged` and `skip-worktree` entries because they can hide edits.
Ancestry uses the recorded parents without local grafts or replacement refs. As with other
batch Git operations, keep submodule worktrees outside the check.

The lock coordinates batch merges only. External Git writers can change these inputs.
Reload the authorized batch, capture again and use `Equal` against the previous value.
Treat a read failure or mismatch as stale. This helper writes no batch fields and
issues no verdict about a combined tree.

A batch task with a [plan stage](batches.md#a-plan-stage) has an optional `plan` record
with the planner backend, `run_id`, run `result`, plan `commit`, locked `files`, any
changed `protected` paths and any `error`. The plan commit becomes the base for its
attempts. Work saved after a failed plan is recorded in the task's `commit` field.
Older records omit `plan`.

A batch attempt with protected or locked files carries an optional `protected` list
of changed paths, relative to the repository, compared with the task base.
Under `protect_mode: fail` the attempt also has a failed gate named `protect ...`, marked
`guard: true` so a user gate with a similar command is never taken for it.
Records without the field still load. See [Batches](batches.md#batches).

A batch attempt with `hide` globs carries an optional `hidden` count: the files kept out
of the worktree while its agent ran. An attempt whose files could not be removed or put
back has an `error` that starts `hide:`. Records without the field still load.

A batch attempt whose agent moved its branch or `HEAD` with git (a commit, reset or rename) carries
`agent_committed: true`, and an eval's variant row counts those cells in
`agent_committed`. Records without either field still load.

Eval records retain each variant's optional `lean` field in `spec.matrix`: `true`
or `false` when explicitly set, omitted otherwise. Older records without it still load.
Each `table.variants` row also holds `cells_without_cost`, the cells whose cost is
unknown (left out of the total and median), and `cost_counted`, set when the row was
counted that way. Older records have neither and show a zero median cost as `-`.
Rows may also hold `median_cost_usd_passed` (with `passed_cost_known`) and
`median_context_tokens_passed`, the medians over passing cells only, and
`did_not_act` (on variant and task rows), the cells among `attempts` or `total` that
ended `ok` in one turn with no tool call and no change; a
`retrieval_comparison` may hold `passing_pairs`, the passing-pair medians and
reduction, `baseline_median_movement` and `saving_threshold`. All are optional;
older records without them still load.
The candidate's record of `hrn eval setup` also holds `setup_comparison`: the source ref and
`source_commit` (where the branch left it), the branch head, the setup commit and the paths it
changed, the task ids (and the `held_out` share and `seed` that picked them), `unpaired` cells, each
side's eval id, cells that acted and passed, tokens on failures and per success, the
movements and threshold, the verdict and its reason. It is optional; other records lack it.
Variants may hold `prompt_prefix`, `append_system_prompt` and `no_skills`, and a judge
`repeats`. With repeats, `judgements` holds one verdict per passing cell and repeat, each
with its `repeat` number; variant and task rows add `judge_repeats`, `score_min` and
`score_max` (the lowest and highest mean of one repeat, over the cells scored in every
repeat). Older records have one verdict
per cell, no repeat number and no spread, and still load.

A judge may also store `criteria` (`id`, `check`) and `not_flag` exclusions. Each
judgement's optional `criteria` contains `id`, `met`, `evidence` and, when evidence was
invalid or missing for a met verdict, `downgraded: true`. Evidence is clipped to its
first 500 bytes at a UTF-8 boundary, with a truncation notice appended. Its score is
computed from the fraction met after downgrades. Variant rows' optional `criteria` summaries hold `id`, `met`,
`scored` verdict counts and `disagreed` cell counts for repeats that differed. Zero
counts may be omitted. Old judgements and summaries without criteria still load.

Routed runs include `routed_by` (`category`, `declared` when the purpose was declared, `fallback` when a fallback row chose the model, source `eval` when present, and `set` date) in `task.json` and `result.json`; runs without an applied route may include `route_note` explaining the choice, and old records still load.

Every run records `setup`, the agent setup it started with, read when the record is
created (an edit the agent makes later does not change it). It holds hashes and names,
never file contents:

- `backend`: whose files these are.
- `files`: each instruction file the backend loads, mapped to its sha256. Keys are
  workspace-relative, `~/` for a user-level file (`$CLAUDE_CONFIG_DIR/` or `$CODEX_HOME/`
  when that variable names a folder other than the default; a relative one is read from the
  workspace), and `../` per folder for a file above the workspace. api: `HRN.md`, `AGENTS.md`, `CLAUDE.md`. claude: `CLAUDE.md`, `CLAUDE.local.md`,
  `.claude/CLAUDE.md`, `.claude/settings.json` and `settings.local.json`, `.claude/rules/**.md`,
  each skill's `SKILL.md`; `CLAUDE.md` and `CLAUDE.local.md` in every folder above the
  workspace (the main checkout above a batch worktree, for one); `CLAUDE.md`,
  `settings.json`, `rules/**.md` and skills under `~/.claude` (or `$CLAUDE_CONFIG_DIR`); and
  the files those Markdown files import by `@path` inside the same tree or, for `@~/`, a
  Markdown file under the home folder, up to five hops.
  codex: `AGENTS.override.md` and `AGENTS.md`, also under `~/.codex` (or `$CODEX_HOME`).
  gemini: `GEMINI.md` and `~/.gemini/GEMINI.md`. opencode: `AGENTS.md`, `CLAUDE.md` and
  `~/.config/opencode/AGENTS.md`. agy: `AGENTS.md`, `GEMINI.md`, `.agent/rules/**.md` and
  `~/.gemini/GEMINI.md`. A file that cannot be read maps to `unreadable`. Linked rules
  folders and linked folders inside them are followed. A link that leads out of its tree
  is hashed when it reaches a file of the same kind (a `.md` or `.json` from a dotfiles
  checkout); any other maps to `outside` and is not hashed, since the hash of a guessable
  secret would confirm it.
- `mcp`, `plugins`, `skills`: the names of the run's MCP servers (its `mcp` configs, only
  the stdio ones on api, all of them on codex; for claude also the project's `.mcp.json` and the user-wide and
  this project's servers in `~/.claude.json` (or `$CLAUDE_CONFIG_DIR/.claude.json`), of
  which only the names are read, listed whether or not `lean` keeps them from starting), the plugins the claude settings turn on
  (local over project over user), and the claude skills present. claude.ai connectors are
  not visible locally and are not listed.
- `base_digest`: a sha256 over all of the above; `digest`: the same plus the harness
  options the backend applies (`append_system_prompt` on api and claude, `retrieval` with
  its version on every backend, `no_instructions`, `parse_check` and `mask_tool_results N` on api, `shape_tools` on api and on claude and codex with `--gate`, `command_gate` on api and claude, `no_skills` on claude,
  `lean` on claude and codex, and `skills` on a lean claude run without `no_skills`). Options do not remove names or files: they count in `digest` only, so
  runs that differ only by those options share `base_digest`.
- `truncated`: set when the scan stopped at 500 files; files past the cap are not covered.

Two runs with the same files, servers, plugins, skills and options have the same `digest`
wherever their workspaces are, except on claude when the folders above them hold
`CLAUDE.md` files at another depth (their keys count the `../`). Records written before the
field have no `setup` and still load. Eval variant rows copy the `setup` of the first cell of
the spec's first task, named in `setup_task` (none when that run is gone); for a variant
with a `prompt_prefix`, its `digest` covers the prefix too. `setup_mixed: true` says repeats of one task started with different `base_digest`s
(tasks may set their own MCP configs, so different tasks may differ).

A follow-up names the run it continues in `continues`. One started with `--fresh` (MCP
`fresh`, exec `fresh`), or by the codex fresh default, also has
`continue_route: "fresh_handover"`: it started a new
session with a hand-over instead of resuming or forking one. Other new follow-ups record
`continued_session` when reusing a session, or `transcript_transfer` when carrying a
transcript. Old records without the field still load; their route is unknown.
The route note appears beneath the continuation route in `hrn show` and as a fact on the run page.
The route note records a carried retrieval pin or an explicit refresh, including the
old version and retrieval revision and, for refresh, the revision used for the active
version. Refresh is also emitted as an info event. Older records without such a note
still load.

`~/.hrn/runs/<id>/` (or `$HRN_HOME/runs`):

`HRN_HOME` may be relative to the current directory. If it is unset and the user
home cannot be resolved, record operations fail; set `HRN_HOME` to a usable directory.

- `task.json` — prompt, dir, backend, and the run options by their flag names; when retrieval
  rewrote the prompt the run started with, `original_prompt` holds the task as typed, read back
  by a continuation and by `hrn retrieval compare`
  (`timeout` as a duration such as `20m0s`; records written before 0.3 hold it as
  `timeout_ns` and still load; `lean` is `true`, `false` when a spec or task turned it
  off, or absent when the run left it to the default, which is lean; `skills` is `true` when a
  lean claude run kept its skills, `false` when the caller set it off, and absent
  when nothing set it; `compact_window` is a number or `"auto"`;
  `append_system_prompt` and `no_skills` are omitted when unset; `inherit_env` is `true` when
  the CLI got the operator's whole environment, absent otherwise; `egress` lists the hosts
  given with `--egress`, omitted when unset, see
  [Egress allowlist](permissions.md#egress-allowlist-advisory); `issue` and `take_over` are
  the leased GitHub issue and whether the run took it over, omitted when unset, see
  [Issue leases](workspaces.md#issue-leases))
  and, for exec runs, the supervisor's `attempt_id`. Optional `task.purpose` stores
  the declared category from `--purpose`, MCP `purpose`, a batch task's `purpose`,
  or a valid leading `Purpose: <category>` header; a continuation without one stores
  the purpose it inherits from the earlier run (see
  [Declared purpose](commands.md#declared-purpose)). It is omitted when undeclared;
  old records without it still load and use the header or classifier for display
- `events.jsonl` — text, thinking, tool calls, tool results, info, errors and session ids (timestamped),
  one per line, appended while the run goes (`hrn show -f` and `hrn watch` follow it)
  and, where the backend reports them, each model call's `usage` and each `compaction`
  (see [Usage per turn](#usage-per-turn)) and each plan `quota` report (see [Quota](#quota)).
  On claude, codex and api a tool call and its result carry the same `call_id`
  (see [the exec protocol](exec-protocol.md#event-hrn)).
  Codex's `Reconnecting... n/5` line is an `info` event: the CLI retries its dropped model
  stream itself, and the run's status is what the turn's end says. It is the run's error
  only when the stream ends on it (an `error` event with the notice is then written at the end, since the CLI exits clean, and the
  usage is `missing` as after `turn.failed`), or the turn then fails with no word of its
  own; an error before it stays the run's error (a usage limit then ends the run `limited`).
  When a CLI exits non-zero with the same text as the stream's last `error` event, that
  event is not written a second time
- `messages.json` — the api backend's message history, for `hrn run --continue`. It
  repeats the tool results the transcript already holds, so an api run costs roughly
  twice the disk of its transcript. Request-only compaction and masking leave it whole;
  a finished run's continuation starts from this full history and compacts again when needed.
  Durable API checkpoints also keep full history in `request`, plus optional `compaction_k`
  and `compaction_summary` fields to restore the outgoing view on recovery. Optional
  `compaction_failed_context` saves the context token count at the last failed summary, so
  another attempt waits for at least 4096 more tokens even after recovery. Summary calls
  save `compaction_intent` with a pending model operation, then `compaction_complete` with
  the outcome and usage; a returned summary error clears the intent and keeps the prior view
- `originals/<handle>.txt` — with `--shape-tools`, the full text of a shell or MCP
  result over 30,000 bytes. The handle is the first 16 lowercase hex characters of
  its SHA-256; files are created on demand with mode `0600`.
  Originals are written and closed in temporary files inside `originals/` before
  being renamed to the handle; failed writes remove the temporary file. On claude with
  `--gate` the gate writes them instead, under the same name, caps and threshold.
  A checked summary or a cut after failed checks ends with
  `original: <handle> (<n> bytes); read_original reads it` whenever the original was saved; on claude
  the gate's summary ends `original: <handle> (<n> bytes); adanext-exec original <handle> --range 0-<k>
  reads it, at most <m> bytes a read` instead, since claude has no `read_original`. The `read_original`
  tool returns the whole original or one part of it: a byte range (`range: "a-b"`,
  zero-based, end exclusive), a line range (`lines: "a-b"`, 1-based, inclusive; a
  last line without a newline still counts), or, for an original that is one JSON
  value, an RFC 6901 pointer (`pointer: "/items/3/name"`, `~1` for `/` and `~0` for
  `~` in a key), which returns that value's own bytes with the whitespace removed,
  numbers spelt as they were. An empty `pointer` means the whole original, as the
  empty pointer does in RFC 6901. At most one of the three; a range or line range
  outside the original, or a pointer that does not resolve, is an error naming
  what was asked. Tool-result events and messages contain the summary the model
  saw. If checks fail or the original cannot be saved, the existing head-and-tail
  cut is used; without a run record directory, nothing is saved. File reads are
  not shaped. Old records without this directory or `shape_tools` still load.
  The store is bounded and refuses rather than evicts: a new original that would
  take one run's originals past `HRN_ORIGINALS_RUN_MAX` bytes (default 64 MiB), or
  all of `$HRN_HOME/runs/*/originals/` past `HRN_ORIGINALS_MAX` bytes (default
  1 GiB), is not saved, and that result gets the head-and-tail cut without a
  handle. An info event names the cap, or reports that the machine total could not
  be measured. An invalid value (not a whole number of bytes, or negative) leaves the
  default. Saved originals are never removed while their run exists, so a handle
  the model was given always reads; `hrn runs prune` removes them with their run.
  The machine total is measured once per run, at its first save, and then kept
  up to date in memory, so runs going at the same time do not see each other's
  saves and together may pass the cap a little. When the runs directory or any run's
  originals folder cannot be read, nothing new is saved until it can. Linked originals
  count once toward the machine total; an `originals` directory link is not followed.
  A continuation that resumes an api conversation or forks a session first links that run's
  originals into its own `originals/`, so the handles in the conversation still
  read. hrn picks that run from the record, never from a path the model gives;
  only regular files named for their content's SHA-256 prefix are carried, never
  links. When hard links are unavailable, it copies the files instead. The run's
  events say how many were carried and, when applicable, skipped (a
  link or other non-regular file, bytes that do not match the name, or a file
  larger than the run cap, or than 64 MiB when the cap is set lower). The resumed
  run holds its own predecessor's originals, so one hop covers the chain. Carried
  files count toward the new run's cap but are never refused.
  Shell capture keeps the whole output up to 8 MiB, including on nonzero exit
  and timeout. Above that ceiling it uses the existing head-and-tail cut, says
  the original is unavailable, and saves no incomplete original.
  Capturing and shaping one output just under that ceiling peaks at about 75–90 MiB of
  heap beyond the input itself, with 270 MB allocated in total (`go test -bench
  NearCeiling ./internal/tools`, which reports `peak-heap-MiB`; Go 1.26, a 16-core desktop).
- `retrieval.json` — the opt-in packet, scope and version pin, saved before a backend
  starts. An unfinished run keeps this pin; a continuation checks it against the
  conversation before reuse.
- `handoff.md` — for a follow-up, the transcript of earlier turns its backend was
  given before the prompt (see [Continuing a run](backends.md#continuing-a-run)), or for
  a fresh hand-over the brief built from the earlier run's record
  ([A fresh hand-over](backends.md#a-fresh-hand-over))
- `result.json` — status (`ok|error|refused|max_turns|timeout|budget|canceled|limited|invalid_output`), final answer, turns,
  tokens, cache, cost (`cost_is_estimate` for the api backend), duration, the
  claude, codex or agy `session` id, and for a `limited` run `limit_resets` when the limit
  lifts and `limit_model` when the message names a model

For [structured answers](commands.md#structured-answers), `task.json` includes the
inline `output_schema`. The result keeps the last answer text in `final`.
Once checked, `validation.valid` says whether it passed and `validation.errors`
lists the first error from each failed answer, including a failure corrected
on the second try. A passing result includes the JSON value in `answer`, even
when that value is `null`. Two failures give `invalid_output` without `answer`.
The repair shares the run ID, event stream, turn count and usage totals.
These fields are optional on older runs and runs without a schema.

`result.json` includes `recovery_required: true` when a durable api operation needs
reconciliation before it can resume; the field is omitted otherwise.

When a run starts in a Git work tree with a HEAD, its record includes `start_head`. In any
Git work tree, even before its first commit, it includes `repo` and `branch` when there is
one to name. `repo` is the repository of the `origin`
remote (or of the only remote, when there is no `origin`) as `host/path`, such as
`github.com/acme/tool`: only the host and the path are kept, never the URL, so a user name,
password, token or port in the remote never reaches the record, and a remote that is a local
path or a `file://` URL records no `repo`. `branch` is the checked-out branch, absent on a
detached HEAD. Both are read once, at the start. `hrn runs --json --repo OWNER/NAME` reads
`repo` to list one repository's recent runs, with `branch` beside each.
At close, `result.changed_files` lists up to 500 repository-relative paths that differ
from that HEAD, including committed, staged, unstaged and untracked non-ignored files.
`changed_files_truncated` is true if more paths exist, and `end_head` records the
closing HEAD. `result.commits` records up to 500 commits reachable from the closing
HEAD but not the starting HEAD. Git failures and non-repositories leave these fields absent; older records
without them still load. The comparison includes changes already present at the start.

For opted-in retrieval, `result.json` includes `retrieval` with its packet or
failure, and `messages.json` includes the conversation's retrieval pin. Older
records without these fields still load.

`result.json` includes `usage_metadata` when the adapter supplies it. Its
`input_semantics` is `inclusive_cache` (Codex and gemini input already includes cached
input) or `exclusive_cache` (api, Claude, opencode and agy cache counters are separate). The api,
gemini and opencode adapters write it only to mark usage `missing`, when a turn's counter is
negative or would overflow the run's total; that turn is not added. Codex writes it on every
turn; usage and cost are `missing` from a turn that completes without usage, a `turn.failed`,
a stream that ends while reconnecting, or a negative or overflowing counter, even when no
earlier turn completed. Agy writes it from its final result, and marks usage `missing` when the run
ended without one. The sum of a run and its answer repair is `missing` when the repair was cut off and
nothing says that its counters are whole. `status` is `reported`, `estimated`, or `missing`; `cost_status` distinguishes a reported
zero from missing cost and may also be `estimated` or `missing`. Older results
without metadata still load; known backends infer token semantics from their
existing counters.

`result.json` also includes `context_tokens` when known: the last model call's input
tokens, including cache reads and writes, rather than the sum across the run. The
api backend records its last message's usage; claude records its main loop's last assistant
message's usage; opencode records the last step's usage. Codex's `turn.completed`
usage totals the model calls in its agent turn, and gemini's final stats total the
run, so neither supplies a last model call's context size. A backend with no usage
leaves it unset too. The field is omitted when zero; older records still load.

When a continuation carries a saved session or conversation with more than 150,000 tokens
of context, the new run records the fresh-run warning once as an `info` event on every
entry path (CLI, MCP and exec). It appears in `hrn show` and the run page like other info
events. Passing earlier turns only as a transcript does not produce this warning.

Beside `runs/`, `limits.json` holds the reset time of each backend whose usage limit is in
force. `hrn run`, the MCP `run` tool and batch attempts consult it before starting when
switching is enabled. `hrn exec` neither reads nor writes it. Deleting it forgets the
remembered limits.

`result.json` includes `model_reported: true` only when the backend reports its
model: api responses, claude init lines, gemini model stats and codex's session
file. A requested/default model alone does not set it; opencode does not report one.
The field is omitted when false, and older records without it still load. Exec uses
it to send an empty `resolved_model` when the backend did not report its model.

`codex exec --json` names neither the model nor the CLI version, so after the run hrn
reads the session's rollout file, `$CODEX_HOME/sessions/YYYY/MM/DD/rollout-*-<session>.jsonl`
(default `~/.codex`): the last `turn_context` model becomes `model` with
`model_reported: true` (and prices the cost estimate), and `session_meta.cli_version`
becomes `result.cli_version`. Without that file, or when its `session_meta` names
another session, the result keeps the requested model, unreported, and no
`cli_version`. hrn never reads `config.toml` for this: it says what codex would use,
not what it ran.

When complete events fail to write or `events.jsonl` fails to close, `result.json`
includes `record_error` with the number of events not recorded, the first event error
and any close error; `hrn show` and MCP `show` report it and recover intact events
after broken lines. The result is still saved to mark the run finished, the field is
omitted on success, and older records still load.

`hrn runs prune --older-than 30d` removes runs, batch records and eval records that
started before the cutoff, and prints what it freed; `--dry-run` lists them instead and
removes nothing, and `--keep N` spares the newest N runs whatever their age. It refuses to
run without `--older-than`. Records cite each other, so it works from the top down and
never breaks a reference: an eval it keeps keeps its batch and its judge's runs, a batch it keeps keeps every
run it made, a run it keeps keeps the run it `--continue`d from, and a batch whose
worktrees are still on disk (for a fresh task, one its record's `branch_made` says it made, or in a record without `ownership` one it did not fail on, before any attempt, because it was there already; for a task that ran in a slot, which outlives the batch, or
that was waiting for one: whose branch is still there and, its record's `branch_made` says, the task's own) stays with its runs, because `hrn batch rm` needs that record
to remove them (it says so, and names the command). A run with no result that wrote in
the last hour is taken to be still running and stays; a directory in `runs/` that is not
a run id is never touched. If any batch or eval record cannot be read, prune refuses:
that record may cite anything. Records go before the runs they cite, so a failure partway
never leaves a record pointing at nothing.

The freed size counts a linked original in full even when a kept run still holds it.

The one-hour activity rule lives in `internal/runlog/activity.go` and is shared by
prune and watch. It uses `events.jsonl`'s modification time, falling back to the run
directory when the transcript is absent. Watch displays an unfinished quiet run as
`stopped`; this adds no stored status or fields and leaves older records unchanged.
For an unfinished batch, watch considers the newest write to its record or any of
its referenced runs, including a run's result: an active first attempt keeps the
batch running even when the batch record itself is over an hour old, and a running
gate has the batch save its record again every ten minutes. See
[watch states](watch.md) for the display and Ada behaviour.

## Batch verification receipts

Each authorized [batch preview](batches.md#verify-selected-tasks-together) writes
a new private `$HRN_HOME/verifications/<id>.json` file. Keep this directory on a
filesystem with hard links. A complete file is linked once without replacing an
existing receipt. Keep the record home private. Anyone with write access could
alter the evidence. Receipts are independent of batch pruning and can be removed
by their owner when no longer needed.

Version 1 includes the receipt ID, optional previous ID (`recheck`), Git snapshot
(`inputs`), and `recipe` with merge strategy, deadline in nanoseconds and SHA-256
digests of the check text, shell, Git, environment and optional policy and gate.
`tree` identifies the candidate when available. `stage` identifies where the
preview stopped. `conflict` names a task when Git reported unmerged entries.
`check_exit` is absent without a confirmed exit. `check_duration_ns` measures
execution and `output_sha256` hashes the bounded output captured by the runner.
The receipt omits command text, environment values and raw output.

The verdict is `passed`, `failed` for an ordinary failing check, `conflict`,
`canceled` or `inconclusive`. A timeout, missing evidence, policy denial, reserved
exit code (121 or higher), changed input or uncertain cleanup cannot pass.
Gate exits 2 and 120 can indicate a crash or a failure to stop children. Harness
records an inconclusive result and preserves the preview in either case.
`cleanup` is `not_started`, `removed` or `preserved`. Inspect the private
`preserved` path if the original lease or directory identity could not be
confirmed. A later preview never takes over a leftover directory. A receipt is
historical evidence, valid only for its recorded inputs and tree.

## Offline exchange records

[Two-phase offline fixtures](batches.md#two-phase-offline-fixtures) use the
same journal as the internal tests. Ordinary
batches never create an exchange, launch a peer or pass findings to a model.
A trusted supervisor supplies the batch owner ID, batch ID, repository ID, full
base commit, deadline and two distinct task and run identities. Each attempt
has a generation, backend and explicit grants for sending, receiving and using
that backend. The supervisor must approve both routes and the exact synthetic
inputs, including evidence references at that revision.

For example, the producer can submit this investigation finding.

```json
{"version":1,"id":"suggest","kind":"suggestion","summary":"Keep format B","anchor":"src/consumer.go","evidence":["event-b"]}
```

Only the consumer can answer suggestion 1 once it appears in its delivered
snapshot. The supervisor binds the response to that snapshot and attempt.

```json
{"version":1,"id":"answer","suggestion":1,"decision":"adopted","reason":"Consumer accepts both formats","evidence":["test-b"]}
```

Each task can submit four findings per phase. A submission is at most 4 KiB
and its summary or reason at most 512 UTF-8 bytes. Only `observation` may omit
evidence. A `failed_approach`, `patch_summary` or `suggestion` requires one or
two opaque references. Responses can include up to two references. All findings
are advisory. Text never establishes who sent it or whether a check passed.

Freezing fixes the investigation notes for each recipient in sequence order.
A delivery includes whole entries that fit within 4 KiB including metadata,
a separate omitted count and a digest bound to the scope and recipient.
Disabling sharing delivers zero bytes, including on retries. Implementation
findings are visible only to the batch owner. A suggestion stays `unresolved` after delivery until
one `adopted` or `declined` response. Neither decision changes ownership.

The supervisor stores a version 1 journal under
`$HRN_HOME/exchanges/<sha256-of-batch-id>.json` in a private record home.
A per-batch lease protects atomic replacement, and the rename that replaces the
journal is retried as a batch record save is. The supervisor syncs the file
before publication and the directory after publication on Unix. On Windows,
directory sync is unavailable. Recovery there covers process interruption
and assumes the filesystem retained the published name after power loss.
Sequence numbers, routing,
decisions and digests survive restart. The journal omits submission text,
anchors, evidence references and serialized peer input. Replay requires the
same approved fixtures and current grants. An exact retry returns the earlier
acknowledgement marked as repeated. Replay starts no work. Ignore uncommitted
partial files. A missing or unreadable journal requires reconciliation.

At each access the supervisor checks for expiry, replacement of either attempt
and revoked grants. These conditions, cancellation, closure or unavailable
committed fixtures stop the group. No further payloads can be read from a
stopped group. A recipient may still have a copy of earlier input. The digest
detects accidental corruption. The store assumes a trusted supervisor and
private storage. These offline tests establish no isolation between live workers.

For `hrn cooperate`, the ordinary batch record tracks branch ownership and
stays running until the group finishes. The `imported` task flag records a
branch without a worktree. Cleanup retains checked-out and moved tips.
Only a successful group marks its
tasks passing. Its private journal has two siblings, `.json.flow` for phase and
check events and `.json.result` for the terminal report with a digest prefix.
Keep these with the journal and the referenced verification receipts.
`hrn cooperate show <id>` prints a private JSON report for its local owner. The report
includes the batch, snapshot digests, peer byte and omission counts in task
order, decisions by suggestion sequence, and check receipts in execution order.
An older batch has no such report. A historical pass needs all three original
receipts. Use `hrn batch verify` for a fresh verdict. A report never authorizes
a merge or restores access to the transient inputs.

## Plugin calls

`hrn plugin call` records `backend: plugin` in `task.json` and `result.json` after a successful
handshake. The result records a known zero for model usage and cost. Both files include
the `plugin` object. Calls cannot be continued. See [Plugins](plugins.md#plugins-in-hrn).

| Field | Meaning |
|---|---|
| `name` | Plugin name. |
| `version` | Version announced by the plugin. |
| `protocol` | Protocol selected in the handshake. |
| `capability` | Capability requested by the call. |
| `sha256` | SHA-256 of the executable before it started. |
| `path` | Absolute path of the executable. |
| `installed` | True when found under `$HRN_HOME/plugins`. Omitted for executables on `PATH`. |
| `input` | Input JSON object, omitted when absent or larger than 256 KiB. |
| `input_truncated` | True when the input exceeded the record limit and was omitted. |
| `reported_evidence` | Evidence supplied by the plugin, written to `result.json` when present. |

`reported_evidence` entries may include `kind`, `source`, `hash` and `excerpt`.
`result.evidence` holds evidence verified by hrn.

## Ownership and execution flow

Run records (`task.json`, `result.json`) and batch records carry an optional `owner`: who the
record belongs to, as `kind:value`. A local install writes `local:<OS user name>`, or
`$HRN_OWNER` when it holds a valid `local:`, `email:` or `user:` principal. Records written
before the field have none and belong to the local user, so nothing on disk is rewritten. Every
read that crosses an access boundary (the watch server, `hrn flow`) goes through one decision,
`owner.Viewer.CanReadRecord` (or `CanRead` without a directory): a record's owner reads
it, an admin grant reads all, and a project grant permits the named viewer to read
the named owner's records in that project. Anyone else is told the record does not
exist, so ids cannot be probed.

Project grants are a JSON list in `$HRN_HOME/grants.json` (default
`~/.hrn/grants.json`), for example:

```json
[{"viewer":"email:reader@example.com","owner":"local:me","project":"/absolute/path/to/repo"}]
```

`viewer` is an `email:` principal with a lowercase address or a `user:` principal.
`owner` is optional and defaults to the local owner; this also covers records written
before ownership. `project` is an absolute repository directory. A run's task
directory is resolved to its repository root by looking for `.git` in its parents
when available, falling back to the task directory. A batch uses `Result.Dir`.
The directory must equal the granted project or be below it after path cleaning,
with case ignored on Windows and a directory boundary required (`/repo2` is outside
`/repo`). Batch timelines check child runs independently; worktrees inside the
granted repository qualify, while runs outside it require their own access. The batch
record's own attempt summaries and gate output stay visible to anyone who may read
the batch.

hrn never writes the grants file. Public watch loads it at startup; absent means no
project grants, and malformed means no project grants plus one stderr error. Restart
watch after editing it. Local offline and LAN ownership behavior is unchanged.
Public record requests audit the requested id, decision and access basis in
`watch-access.log`; see [public watch](watch.md#behind-cloudflare-access).

A batch also appends its execution events to `batch-flows/<id>.jsonl`, one JSON object per
line. Each event has a version `v` (1), a sequence `seq` that continues when the file is reopened,
a time `t`, the `owner`, `batch`, `task`, `attempt` and `run` it concerns, a `step` id and its
`parent`, a `kind` (`batch`, `task`, `slot`, `attempt`, `route`, `decision`, `run`, `tool`, `gate`,
`commit`, `info`, `error`) and optionally a `status` (`started`, `waiting`, `ok`, `failed`,
`canceled`, `skipped`), `name`, `text`, `reason` and `next`. Later events for a step update it.
`reason` is only ever a recorded cause, such as a route row or a gate's exit; hrn never writes
model reasoning there. Text is masked for secrets and capped before it is written.

Step ids are fixed: `batch`, `task:<id>`, `task:<id>/slot`, `task:<id>/a<n>` for attempt n,
`task:<id>/a<n>/gate<k>`, and `<attempt>/run` for the attempt's run, whose tool calls are
`<attempt>/run/tool<n>`. A run outside a batch is `run:<id>`. Runs keep no flow file: their steps
are rebuilt from `events.jsonl` and the record (marked `derived`), and so is the flow of a batch
written before the file existed. A step whose parent is missing, such as a pruned run, is shown
as a gap rather than dropped. Readers skip a torn last line, duplicate sequence numbers and
versions newer than they know. Pruning a batch record removes its flow file too.
Prune also removes orphan `batch-flows/<id>.jsonl` files whose batch records are already
gone, regardless of age, and reports their count as `orphan_flows` (omitted when zero)
in `PruneResult` and in the command's text; `--dry-run` counts them without removing them.

## Usage per turn

A `usage` event in `events.jsonl` is one model call's tokens, written when the backend
reports it, so a run's context can be followed turn by turn:

```json
{"t":"...","kind":"usage","usage":{"model":"claude-opus-5","input_tokens":5,"output_tokens":40,
 "cache_read_tokens":12000,"cache_write_tokens":30000,"context_tokens":42005}}
```

`context_tokens` is what that call carried: its input plus cache reads and writes. Zero
fields are left out. Which backends write them:

- **api**: one per main-loop request and summary call, including reported usage from failed
  summaries. Summary usage counts toward the per-call tables and the result totals.
- **claude**: one per main-loop assistant message. stream-json writes each content block of a
  message as a line of its own and repeats the message's usage on each, so hrn writes the
  event once per message id, after the message's last line, with the first line's figures
  and the largest output count of its lines (the count grows as the message is written).
  A sub-agent's messages fill its own context and are left out; they still count in the
  run's totals.
- **opencode**: one per step (`step_finish`).
- **codex** and **gemini**: none. Codex's `turn.completed` totals every model call of an
  agent turn and gemini reports the run's totals, so neither says what one call carried.

A `compaction` event records Claude Code's `compact_boundary` line (from `compact_window`,
or its own threshold), or a successful api summary. `text` says what set it off: `auto` or
`manual` for claude, `compact_window` for api. `usage.context_tokens` holds the context just
before compaction. Api emits the summary call's `usage` event first, then the `compaction`
event with only the trigger and prior context, then an `info` event whose text is prefixed
`compaction summary: ` and contains the summary. The summary's usage and cost are included
in the result totals, while `messages.json` and transcripts keep the full conversation.
`hrn watch` and `hrn show --usage` also mark a turn whose context fell by more
than half from the turn before as a *probable* compaction; that is a reading of the
numbers, never written to the record.

Runs recorded before these events existed have none; the result's totals still hold.
`hrn show --usage --json` puts the per-turn rows in `turns`. A run with no rows
prints `{"version":1,"turns":[]}`.

## Quota

A `quota` event in `events.jsonl` is how much of the plan's quota the backend reported
used, numbers only:

```json
{"t":"...","kind":"quota","quota":{"five_hour":{"used_percent":38,"resets_at":1792600000},
 "week":{"used_percent":20,"resets_at":1793000000}}}
```

`used_percent` is 0 to 100 and `resets_at` is in Unix seconds; a window the report did not
carry is left out. Claude Code's `rate_limit_event` writes one: its
`rate_limit_info.unifiedWindows` (`five_hour`, `seven_day`, `utilization` 0 to 1), or, when
those are missing, the one window its `rateLimitType` names. No other backend writes one;
the watch Backends card and `hrn backends` read codex's quota from codex's own session files.

## The experience ledger

`$HRN_HOME/game/` (default `~/.hrn/game/`) holds:

- `events.jsonl`: one event per line, appended, never edited. A fold appends only
  keys the ledger lacks. If a key already appears twice, the first line wins on read.
  Fields are `key` (source identity), `kind`, `track` (`delivery`, `practice`, `ada` or
  `badge`), `xp`, `at` and `repo` (GitHub owner/name, a folder name when no remote is
  set, or empty). Optional `cancels` names the key a correction takes back.
- `events.jsonl.lock`: folds take this lock before checking keys and hold it through
  the append. A fold can wait up to 250 ms total for the event and badge appends.
  If the badge append times out, the fold returns an error. A retry adds the
  missing badges without repeating the events.
- `reps/<UTC date>.json`: daily exercise and named reads, including masked material,
  reveal and answer, answer time, attempt and self-mark.
- `settings.json`: optional `enabled` boolean. The game is on when the file or field
  is missing. `false` hides the scores; the ledger keeps recording.

This version writes these kinds:

| Kind | Key | XP | When |
|---|---|---|---|
| `practice_rep` | `rep:<date>` | 30 | The daily exercise was answered. |
| `practice_read` | `read:<owner>/<repo>#<number>` | 20 | An answered read was merged afterwards. |
| `review_clean` | `review:<run id>` | 20 | A finished review ends `ok` with a non-empty final answer and no standalone word `blocking`. |
| `inside_ceiling` | `ceiling:<run id>` | 5 | A run ends `ok` with a timeout, or an api run has a cost ceiling and a known positive cost. |
| `routed_passed` | `routed:<run id>` | 10 | A routed run ends `ok` and, for a settled batch attempt, all its gates pass. |
| `routed_failed` | `routed:<run id>` | 0 | A routed batch attempt ends `ok` but its settled gates failed; it holds the key so the run never counts later. |
| `script_reused` | `script:<run id>/<name>` | 5 | A finished run calls a kept script, once per run and script. |
| `bug_squashed` | `batch:<batch id>/<task id>` | 15 | A task is no longer running, and a failed gate, apart from guards and infrastructure errors, is followed by an attempt with gates that all pass. |
| `first_use` | `first:batch`, `first:slot`, `first:eval`, `first:routed` | 25 | The earliest record of each feature, including a batch using a reusable slot. |
| `badge` | `badge:budget-keeper`, `badge:cheap-and-right`, `badge:veteran` | 0 | The twentieth run inside its ceiling, tenth routed pass, or delivery and practice experience reaching 5,000. |

An attempt is settled when its task is no longer running or a later attempt exists.
A routed run not yet recorded as an attempt waits while its worktree's task runs.
A syntax check (`bash -n`) is not a script reuse.

`at` is the run's end, the batch's start or the eval's start, in UTC. First-use
events use their source record's time; badges use the event that earned them.
Cancelled events are dropped before daily caps are applied, in order of `at`, then
`key`. Caps per kind and UTC date are four reviews, three bugs,
ten runs inside their ceiling, three routed passes and five script reuses.
Practice has a daily cap of one exercise and three reads. First uses and routed failures have no daily cap; badges remain once earned.

`hrn bot stats` folds every record on disk before it prints. `hrn runs prune` folds
every record on disk first and removes nothing if that or reading a run it would
remove fails; missing or malformed JSON run records have nothing to fold and may
be removed. When prune removes a batch whose task is still marked running, its
unfinished attempts are decided as failed first, even if all recorded gates passed.
`--dry-run` writes no ledger. Events whose records were pruned live
only in the ledger. See [Experience](experience.md) for the remaining design.

Batch task records can include `candidates` for best-of-k retries. Each entry
keeps the `brief_addition`, `run_id`, `gates`, total `tokens`, and `winner` flag
when present. The `branch`, `worktree`, `slot`, and `branch_made` fields record candidate ownership for cleanup. Entries are in proposal order. When a
winner is chosen but removing the original task's branch or worktree fails, a
last entry with no `brief_addition` or `run_id` keeps the original's claim so
`hrn batch rm` and `hrn gc` can still remove it.
