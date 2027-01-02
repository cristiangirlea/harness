# Command reference

[← README](../README.md)

## Commands

For the shapes and compatibility rules of `--json` output, see [Versioned JSON outputs](json-outputs.md).

| Command | What it does |
|---|---|
| `hrn run [flags] [--purpose CATEGORY] [--account NAME] <prompt>` | Run a task. Prompt from args, or stdin when omitted / `-`; optionally declare its purpose (see [Declared purpose](#declared-purpose)). |
| `hrn feed -b BACKEND --task TEXT [flags]` | Process JSONL text items as parallel read-only runs (see [Text feeds](feed.md)). |
| `hrn exec --protocol v1 [--worker]` | Run one recorded task over the supervisor JSONL protocol; `--worker` applies the [worker restrictions](worker-protocol.md). |
| `hrn a2a` | Answer one authenticated Agent2Agent fixture request on stdin with an Agent Card or the demo task (see [Agent2Agent](#agent2agent-hrn-a2a)). |
| `hrn a2a serve RUN_ID` | Serve one run's state over Agent2Agent HTTP+JSON on IPv4 loopback, behind a bearer token (see [One run's status over loopback](#one-runs-status-over-loopback)). |
| `hrn a2a ask [SSH_ALIAS]` | Send stdin for one read-only text review by Claude, through a local child or over SSH, and print the review (see [A text review](#a-text-review-locally-or-over-ssh)). |
| `hrn a2a review-peer` | Handle one review session as HTTP/1.1 on stdin and stdout; `hrn a2a ask` starts it. |
| `hrn backends` | Show enabled/disabled, default, availability, remembered limits and, under claude and codex when known, the plan's quota left per window (see [Backend preferences](backends.md#choosing-which-backends-hrn-may-use)). |
| `hrn backends set --only NAMES [--default NAME] [--local-api URL] [--billing plan\|metered] [--max-cost USD] [--provider NAME=TARGET] [--account BACKEND=NAME:PATH]... [--account-reserve N]` | Replace the preference with comma-separated registered backend names in preference order. Omit `--only` when the organisation locks the enabled list. The optional default must be in the effective enabled list. `--local-api` opts a loopback or private-network api endpoint in as the last carry-on partner at usage limits and needs `api` in the effective enabled list ([backends](backends.md#a-local-model-as-the-last-partner)). `--billing` defaults to `plan`. `--max-cost` requires `--billing metered` and caps estimated cost per metered api run ([billing policy](backends.md#billing-policy)). `--provider` declares a [claude provider](backends.md#provider-for-the-claude-cli), for example `claude=bedrock`. Omitting it clears the declaration. |
| `hrn backends reset` | Restore unrestricted backend selection, clearing `--local-api`, the billing policy, the ceiling, the provider declaration, named accounts and the account reserve, while keeping the work map keys and plugin settings. |
| `hrn remote submit --tenant ID --project ID --base-ref COMMIT --key KEY --max-cost USD [--max-turns N] <prompt>` | Queue a read-only API job on a registered project (see [Remote development jobs](#remote-development-jobs)). |
| `hrn remote show --tenant ID --project ID JOB_ID` | Show a remote job's state and result. |
| `hrn remote events --tenant ID --project ID [--after EVENT_ID] [--watch] JOB_ID` | Read up to 100 events, or stream until the job ends and resume from the last durable event ID after a disconnect. |
| `hrn remote cancel --tenant ID --project ID JOB_ID` | Request cancellation of a remote job. |
| `hrn knowledge import\|search\|inspect\|active\|activate\|disable\|rollback request.json` | Manage approved project knowledge through the control service (see [Project knowledge](#project-knowledge)). |
| `hrn knowledge markdown -request base.json [-min-words 100] [-max-words 800] [-overlap-words 40] FILE...` | Build a JSON import request from Markdown headings without calling the service. |
| `hrn knowledge propose -request base.json -b claude\|codex [-run ID]... [-repo host/owner/name] [-purpose P] [-since DURATION\|DATE] [-limit N] [-o FILE [-json]]` | Draft knowledge entries from successful runs and carry forward the active entries. With `-json`, print a review summary on stdout. |
| `hrn knowledge admit --version ID --spec FILE -b BACKEND [--held-out SHARE --seed N --source-run ID]` | Compare a candidate with active knowledge and record the gated verdict. |
| [`hrn retrieval pack --adamap ABSOLUTE_PATH --sha256 HEX`](retrieval-pack.md) | Verify bounded Go evidence from a trusted host-supplied snapshot on stdin with a pinned local adamap binary. |
| `hrn retrieval fixture [--json]` | Compare bundled synthetic accounting samples without a model call; the fixture proves no real savings. |
| `hrn retrieval compare --manifest FILE --samples FILE [--baseline-preparation FILE] [--candidate-preparation FILE] [--reuse N] [--runs] [--json]` | Compare saved retrieval evidence and verify measured run references locally, without a model call. Match each run on the requested model in `task.json`; a run without a requested model matches only when its reported result model exactly equals the variant model. With `--runs` or a `measured` manifest, a run that ended `invalid_output` counts as a task that did not pass, and one that ended `limited` stops the comparison: a usage limit does not measure the variant. Text output shows a differing provider-reported model. |
| `hrn retrieval samples --manifest FILE --eval ID[:OFFSET] [--eval ...]` | Read a validated manifest, saved eval results, their original and rerun batch records, and enabled attempts' local `retrieval.json` files, then print indented comparison samples; OFFSET defaults to zero. Refuse unknown, duplicate, missing or out-of-range cells, unfinished task statuses, missing attempts, empty attempt run IDs, missing or inconsistent batch tasks, and unreadable retrieval records. |
| `hrn retrieval corpus-digest FILE` | Read JSON corpus entries from an import request or knowledge inspect response and print the SHA-256 of compact, unescaped UTF-8 JSON rows `[key, source, content_sha256]`, sorted by those three fields, without a newline in the hashed bytes. Refuse a file with no entries or invalid UTF-8 in entry fields. |
| `hrn version` | Print the hrn version, the Go version, and the commit it was built from (a `go install` build shows its module version instead; Go does not stamp builds made inside a `git worktree`). At a terminal it also names [a newer release](#a-newer-release). |
| `hrn update [--main \| --ref REF \| --file PATH] [--restart-mcp [--mcp-wait DURATION]] [--dry-run] [--rollback]` | Replace every hrn copy on this computer with the newest release, a build of a ref or a file, each under a backup, and restart a running `hrn watch`; `--restart-mcp` also restarts a shared MCP server once it runs no call; `--rollback` puts the backups back (see [hrn update](#hrn-update)). |
| `hrn runs [-n N] [--json [--repo OWNER/NAME]]` | List recent runs. `--json` prints `{version: 1, runs: [...]}`, newest first, each with `id`, `backend`, `status` (`running` while a run has no result), `started`, `duration_ms` (0 while running), `repo` and `branch`, never a prompt or an answer. `--repo` keeps the runs whose recorded repository is `github.com/OWNER/NAME` (any case), opens only run folders from the last 14 days, and counts only those runs toward `-n`. |
| `hrn runs prune --older-than 30d [--keep N] [--dry-run]` | Remove old runs, batch records and eval records; first fold what it removes into the experience ledger, removing nothing if that fails (see [Run records](run-records.md#the-experience-ledger)). |
| `hrn show [--json] <id>` | Replay a recorded run. Exits 4 when there is no such run, and 3 when its folder is there but its record cannot be read: it may be half-written, so try again later. Any other failure exits 1, such as an invalid ID, or a runs folder that is missing or unreadable, which says nothing about the run. `-f` and `--usage` use the same codes. |
| `hrn flow <run-or-batch-id> [--level simple\|technical\|debug] [--json]` | Show the recorded execution tree for a run or batch; `technical` is the default and includes tool steps, while `debug` adds info steps and IDs. |
| `hrn show -f <id>` | Follow a run as it happens, until it ends (see [Watching runs live](watch.md#watching-runs-live)). |
| `hrn show --usage [--json] <id>` | A run's model calls, one row each: tokens, the context each carried, the cache reads so far, and compactions recorded or probable (see [Usage per turn](run-records.md#usage-per-turn)). |
| `hrn watch [--addr HOST:PORT] [--lan[=NAME]] [--voice PROGRAM [--voice-arg ARG ...]] [--public https://HOST --access-team TEAM.cloudflareaccess.com --access-aud TAG [--owner-email ADDR ...]]` | Follow runs and batches live and view the [Backends card](watch.md#backends); loopback and verified public viewers can change backend preferences. Public mode keeps the loopback listener and verifies Cloudflare Access on every request; it cannot be combined with `--lan` (see [Behind Cloudflare Access](watch.md#behind-cloudflare-access)). `--owner-email` (repeatable) names the verified emails that see this install's runs and batches; other verified visitors see only records they own. `--voice` (a full path) speaks Ada's sentences through a speech program on this computer, with `--voice-arg` (repeatable) as its arguments: one sentence on standard input, a WAV file on standard output, no shell, 30 seconds a sentence, this computer's browser only; it cannot be combined with `--public` (see [A local voice](watch.md#a-local-voice)). |
| `hrn bot [--addr HOST:PORT] [--voice PROGRAM [--voice-arg ARG ...]]` | Open Ada, hrn watch's bot, in a small window, serving hrn watch on loopback unless one already does; `--voice` and `--voice-arg` as for `hrn watch` (see [Ada, the bot](watch.md#ada-the-bot)). |
| `hrn bot stats [--json [--repo OWNER/NAME]]` | Show your level, this week's experience, practice streak and badges; `--json` folds new records into the ledger and prints a versioned JSON object, and `--repo` adds one repository's delivery and the week's top repositories without reading familiarity (see [Experience](experience.md#json-stats)). |
| `hrn bot practice [swap\|answer [--file PATH]\|mark got_it\|partly\|missed\|read owner/repo#n]` | Show or swap today's exercise, answer from stdin or a file, mark it, or start a read of an open pull request. |
| `hrn mcp [--http HOST:PORT --token-file FILE]` | Serve hrn as an MCP server on stdio, or with `--http` once for every session over Streamable HTTP on loopback (see [MCP](mcp.md#mcp) and [One server for every session](mcp.md#one-server-for-every-session---http)). |
| `hrn batch [flags] <tasks.json>` | Run tasks in parallel git worktrees with gates and retries; each task may declare `purpose` (see [Batches](batches.md#batches)). |
| `hrn batch show [--json] <id>` | Reprint a batch's table and attempt notes, while it runs or long afterwards. |
| `hrn batch diff <id> <task-id>` | What one task changed, as a diff on stdout. |
| `hrn cooperate --trusted-local --check FILE [--timeout D] <pair.json>` | [Run two offline fixtures](batches.md#two-phase-offline-fixtures) and print a JSON report. |
| `hrn cooperate show <id>` | Read the local owner's historical report without starting work. |
| `hrn batch verify --check FILE (--trusted-local \| --policy FILE) [--timeout D] [--recheck ID] <id> <task-id>…` | [Check selected task commits together](batches.md#verify-selected-tasks-together) and print a JSON receipt. |
| `hrn batch merge [--squash] [--rm] <id> [task-id…]` | Merge passed tasks; `--rm` removes each task's worktree and branch only when it merged in this call. |
| `hrn batch rm <id>` | Remove what a batch created: its branches, and its worktrees when they were fresh (a slot stays; see [Batches](batches.md#reading-and-landing-the-work)). |
| `hrn eval [flags] <eval.json>` | Run a task set across a matrix of backends, models and efforts (see [Evals](evaluations.md#evals)). |
| `hrn eval show <id>` | Reprint a saved eval. |
| `hrn eval list [-n N]` | List saved evals, newest first: cells, pass rate, cost with the judge (`-` when none is known; cells without a cost are counted). |
| `hrn eval diff [--json] <a> <b>` | Two evals side by side, variant by variant and task by task. |
| `hrn eval setup [--base REF] [--paths P,P] [--held-out SHARE --seed N] [--keep] [--json] [-v] <eval.json>` | Run the spec's one variant twice on this commit's code, with the base's setup files and with the branch's, and say whether the setup change helped (see [Comparing a setup change](evaluations.md#comparing-a-setup-change)). |
| `hrn route show` | List purpose routing rows, or `(empty)` (see [Routing by evidence](evaluations.md#routing-by-evidence)). |
| `hrn route set <purpose> [-b NAME] [-m MODEL] [--effort LEVEL]` | Replace one routing row by hand; accepts any nonempty subset of the three choices. Warns when the backend is disabled (runs ignore the row until it is enabled). Keeps the row's fallbacks, except one for the new backend. |
| `hrn route set <purpose> --fallback -b NAME [-m MODEL] [--effort LEVEL]` | Set the purpose's fallback for another backend: the model and effort a batch attempt uses when it lands there. With neither model nor effort, removes it. |
| `hrn route from-eval <id> [--margin 0.05]` | Print and save the cheapest qualifying rows from saved eval results, each with a fallback for every other backend that qualified. |
| `hrn report [--since 7d] [--by backend\|model\|dir\|purpose\|routed\|day] [--json]` | Tables over the finished runs, their tokens and context per turn, and the batches; `routed` groups by the source routing row (see [Reports](evaluations.md#reports)). |
| `hrn gc [--apply] [--grace 1h] [--idle 24h] [--min-idle 2h] [--free-below SIZE] [--slot-cap SIZE] [PATH…]` | Remove merged worktrees and idle build caches; trim slot caches instead (see [Clearing merged worktrees](batches.md#clearing-merged-worktrees) and [Build caches](batches.md#build-caches)). |
| `hrn ws take [--repo DIR] [--branch NAME] [--base REF] [--for TEXT] [--max N] [--no-fetch]` | Lease a reusable worktree of the repository and print only its path, on `--branch` or detached at origin's default branch. `--max` defaults to the `ws.json` limit, or 5 without settings; values above the configured limit are refused (see [Reusable workspaces](workspaces.md#take)). |
| `hrn ws free [PATH]` | Give the slot back once its work is pushed: HEAD detached, lease removed (see [Free](workspaces.md#free)). |
| `hrn ws list [--repo DIR] [--json]` | The slots: who holds each, since when, its branch and what is in it. Text output ends with the limit and its source. JSON lists the slot rows in `workspaces` (see [List](workspaces.md#list)). |
| `hrn ws issues [--json] [--free owner/name#N]` | The issue leases: state (`held`, `held by pull request`, `stale`, `released`), holder, run, backend, branch, pull request and since; `--free` removes one no running process holds (see [Issue leases](workspaces.md#issue-leases)). |
| `hrn plugin list [--json]` | List available plugins without starting them (see [Plugins](plugins.md#plugins-in-hrn)). |
| `hrn plugin info <name> [--json]` | Show a plugin's version, protocol, executable hash and capabilities (see [Plugins](plugins.md#plugins-in-hrn)). |
| `hrn plugin install <name\|owner/repo>[@tag] [--name NAME] [--json]` | Download, verify and install a plugin from a release; reads `GITHUB_TOKEN` for the release API (see [Plugins](plugins.md#plugins-in-hrn)). |
| `hrn plugin call <name> <capability> [--input JSON \| --input-file FILE] [--timeout D] [--json]` | Call a capability and record the run (see [Plugins](plugins.md#plugins-in-hrn)). |
| `hrn scripts hint` | A Claude Code PreToolUse hook that reads the payload on stdin and names the kept script whose `matches:` header covers the inline script a command is about to run; advice only, silent otherwise (see [The hint hook](scripts.md#the-hint-hook)). |

For slot cache trimming, cap thresholds and lock safety, see [Build caches](batches.md#build-caches).

## hrn feed

`hrn feed` requires `-b BACKEND` and exactly one of `--task TEXT` or
`--task-file PATH`. Each item receives that instruction. `--model NAME` selects
the model. `--in PATH` selects JSONL input; omitted, empty or `-` reads stdin.
`--out PATH` writes JSONL results; omitted writes stdout. Input and output must
be different files. `--parallel N` defaults to 4 and accepts 1 through 16.
`--timeout D` is a positive per-item deadline, default 2m. `--max-tokens N`
sets an output token ceiling from 1 through 64000 on `api`; other backends
reject it. A response cut at this ceiling returns `status: error` with
`error: "response hit max_tokens"` and no output.

`--thinking off|on` defaults to `off` and affects only `api`; CLI backends
ignore it. Off omits `thinking` and sends llama.cpp's
`chat_template_kwargs: {"enable_thinking": false}` only to loopback HTTP
endpoints; on preserves adaptive thinking. In a local llama.cpp measurement
with Gemma 4 26B-A4B, disabling thinking reduced a one-word answer from 160-200
output tokens and 6.8 s to 2 tokens and 1.1 s, with the same answer.

Input is one JSON object with required string `text` and optional string `id`,
or a bare JSON string, per line. Missing IDs use the one-based line number.
Empty strings are valid. Invalid JSON, missing or non-string text, non-string
IDs and lines over 64 KiB produce `invalid` results and processing continues.
The limit counts bytes before LF, including a CR if present.

Each result contains `id`, `status` (`ok`, `error`, `invalid`, `timeout`),
`output`, `run_id`, `duration_ms`, `input_tokens` and `output_tokens`, plus
`error` on failure. Invalid lines have no run ID and zero counters. Lines are
flushed as items finish, so their order can differ from the input. A final stderr
line reports items, ok, failed, wall time and items per second. Per-item failures
are reported in JSONL; command setup, input/output failures and cancellation
return a nonzero exit code.

Items run in one empty temporary workspace per feed, removed at the end, with
mode `readonly`, `max_turns: 1` and purpose `none`. API runs have no tools or
project instructions. Claude runs are lean with all built-in tools disabled
(`--tools ""`) and strict MCP configuration with no servers. Other CLI backends
are refused because they cannot run without tools yet. No implicit backend,
purpose routing, MCP configuration or usage-limit switching is used.
Ctrl-C stops starting items and lets those running finish up to their deadlines.
For the local API restriction and pipeline design, see [Text feeds](feed.md).

## Automatic gc

Automatic cleanup is off by default. To enable it, create `$HRN_HOME/gc.json` (or
`~/.hrn/gc.json` when `HRN_HOME` is unset), for example:

```json
{"enabled": true, "roots": ["E:\\work"], "interval": "24h", "free_below_bytes": 53687091200}
```

Roots must be existing absolute directories below a filesystem root and are never discovered automatically. With no PATH arguments,
`hrn gc` uses these roots when present; otherwise it uses the current directory. Explicit
PATH arguments override them. Set `enabled` to false or remove the file to turn automatic
cleanup off. `interval` defaults to 24h and accepts a positive Go duration; the free-space
target defaults to 50 GiB and is expressed in bytes. Zero selects the default.

While `hrn watch` runs, it checks once a minute and starts a pass when due, including at
startup. It applies the ordinary worktree and cache rules with a one-hour merge grace,
24-hour idle threshold, two-hour minimum idle and the configured free-space target; slot
caches are trimmed under the usual rules. This does not guarantee a target when eligible
space is insufficient. A successful `hrn batch merge` also checks that repository's
batch-owned worktrees against the same proof of landing, without running the cache pass.

Manual apply and automatic passes share `$HRN_HOME/gc.lock` and never overlap. A dead
holder or lock older than six hours is taken over only after the OS lock is available;
takeovers are logged. A lock held beyond the configured interval appears in watch and on
stderr. `$HRN_HOME/gc.log` holds
JSON lines with timestamps, paths, estimated bytes, reasons and outcomes; older entries are
discarded to keep it under 1 MiB. A started entry records planned actions before removal;
without a completed entry the outcome is uncertain. Errors appear in the log and watch's
local index (and on watch's stderr); refresh the page to see the latest pass.
`$HRN_HOME/gc-last` retains the last scheduled start independently of log rotation.

`hrn run --account NAME` selects a declared account on the selected CLI backend.
`hrn backends set --account BACKEND=NAME:PATH` can be repeated in preference order.
`--account-reserve N` sets the minimum percent left for automatic account selection.
`backends set` without these flags and `backends reset` clear both settings.
`backends set` refuses values that differ from [locked organisation settings](backends.md#organisation-settings).
See [Accounts](backends.md#accounts).

For `--continue ID`, `--fresh` starts a bounded hand-over and `--resume` uses the saved session. A codex run continued on codex defaults to fresh; MCP and exec callers use explicit `fresh: false` to resume. See [Continuing a run](backends.md#continuing-a-run).

Run flags: `-b/--backend` (api, claude, codex, gemini, opencode, agy), `-m/--model`, `-C/--dir`, `--mode`, `--max-turns`,
`--effort` (api, codex, claude and agy: low, medium, high, xhigh, max; unset uses the
backend default; gemini and opencode report it as not enforced),
`--json` (JSONL event stream for scripts), `--thinking`,
`--mcp FILE` (repeatable; codex gets them as `-c mcp_servers` overrides), `--no-instructions`,
`--lean=false` (claude and codex are lean by default: only the run's `--mcp` servers, and on
claude no skills; false loads everything), `--skills` (claude: keep skills and slash commands in
a lean run; see [What a run loads](backends.md#what-a-run-loads);
codex, gemini, opencode and agy report `skills: not enforced`),
`--compact-window N` (claude: compact at N tokens, 100000 to 1000000, or `auto`; see
[Compaction window](backends.md#compaction-window)),
`--append-system-prompt TEXT` (api and claude: added after the backend's own system prompt,
at most 16 KiB), `--no-skills` (claude: skills off; see
[Harness variants](evaluations.md#harness-variants)),
`--allow-dangerous`, `--inherit-env` (CLI backends: your whole environment; see
[A clean environment for CLI workers](backends.md#a-clean-environment-for-cli-workers)),
`--egress HOSTS` (CLI backends: a comma list, repeatable, of exact host names the run's
proxy tunnels HTTPS to, besides the backend's own; advisory, see
[Egress allowlist](permissions.md#egress-allowlist-advisory)),
`--no-switch` and `--wait-limit D` (wait up to D, e.g. `2h`, for the soonest remembered reset
when every eligible backend is at its usage limit, then start on that backend; default 0 ends
the run `limited` as before; see
[When a plan's usage limit is reached](backends.md#when-a-plans-usage-limit-is-reached)),
`--issue REF` (the GitHub issue the run works on: `owner/name#N`, its URL, or `#N` for the
workspace's origin; leased before the agent starts, so a second run for it exits 2 naming the
holder) and `--take-over` (take that lease from its holder; see
[Issue leases](workspaces.md#issue-leases)), and the budgets below.
For claude runs whose resolved purpose is `review` or `test`, an unset `--max-turns`
defaults to 30 and is saved in the run record. An explicit positive value overrides it;
a negative value leaves claude without a turn limit. Zero is treated as unset. The
api default remains 50 turns.
`--shape-tools` opts the api backend into summaries of large terminal, log and
test-runner results from shell and MCP tools, with the full original saved behind
a handle (see [Run records](run-records.md#run-records)). It is off by default
pending the #296 eval; JSON and tabular summaries are deferred. Summaries must
preserve failing tests and error lines and introduce no numbers, negations or
paths absent from the original; a rejected summary uses the existing cut. This
includes generated counts, so a count absent from the original also rejects the
summary. Failing-test diagnostics must stay with their test name, in order;
ambiguous interleaved diagnostics reject the summary and use the existing cut.
Sequential subtests are nested, not interleaved: a diagnostic after `=== RUN TestA/sub`
belongs to that subtest while its parent waits. Go before 1.20 prints no `=== NAME`
marker when the parent logs again after a subtest, so that parent diagnostic is kept with the
subtest; if the subtest passed, the summary drops it and only `read_original` shows it.
`--shape-tools=false` keeps the existing behavior. The additive `shape_tools`
boolean is also available in run options, batch specs/tasks and MCP
run inputs. Eval matrix variants each select `shape_tools` (default false),
overriding task/spec shaping so a suite can compare raw and shaped variants;
give the variants distinct names. On CLI backends it reaches only commands routed through the
gate: codex with `--gate`, whose gate-backed `run_command` shapes its results and offers
`read_original`, and claude with `--gate`, whose Bash and PowerShell calls the gate's hook
shapes into the run's `originals/`; the summary's last line names `adanext-exec original
<handle> --range a-b`, which reads the original back through the gate a part at a time. It does
not change gemini, opencode, agy, or claude and codex without `--gate`.
`--parse-check` opts the api backend's `edit_file` and `write_file` tools into
syntax checks for `.go` and `.json` files (case-insensitive). It is off by default;
`parse_check` is also available in run options, batch specs/tasks and MCP run
inputs. Invalid changes are refused with a line and column, leaving the file
unchanged. Existing unparseable files remain editable so they can be repaired;
new files are checked. Make each edit whole. Shell, MCP and CLI tools are unaffected.
`--gate` runs the api backend's `run_command`, the claude backend's Bash and PowerShell
commands, or codex's commands through a gate-backed tool, through the
[adanext-exec](https://github.com/cristiangirlea/adanext-exec) binary found in PATH. hrn hands
it the guard as a policy for the run (every rule lifted under `--allow-dangerous`, and the
user's own `policy.json` does not apply); the binary judges each command by it, kills the
command's whole tree at the timeout (on claude, a foreground
call's own `timeout`) and writes its audit line ([permissions](permissions.md#the-command-gate)). Before the run starts, hrn asks the
binary for a decision with `adanext-exec check --json` under that policy; a binary that is missing, is a batch
file, cannot use the policy or does not answer protocol `adanext-exec/1` stops the run with an error, so no command
runs ungated. It is off by default and in JSON is `command_gate` (a batch spec's `gate` is its
list of check commands), in run options, batch specs/tasks and MCP run inputs. A run continued
with `--continue` does not inherit it: pass `--gate` again. On claude and codex it needs `--mode yolo`
and is refused otherwise; on claude it is also refused with skills on (`--skills`, or `--lean=false`
without `--no-skills`), since a skill's embedded commands do not reach the gate; gemini, opencode and agy refuse it, since their commands do
not reach the gate yet ([the design](terminal-through-the-gate.md)). In a batch it also runs
the spec's gate commands through the binary, under a policy with no guard rules
([batches](batches.md#batches)).

`--retrieval off|optional|required` opts into project references; enabled modes
require `--retrieval-tenant`, `--retrieval-project`, `--retrieval-revision` and
an explicit `--model`. `--retrieval-version` pins a version; otherwise the
active version is resolved once and saved with the run. A pin stays with its
backend: `--continue` with `--retrieval optional|required` on another backend than
the chain's latest pin is refused with exit 2 before anything runs, naming the
pinned run and its version. Continue on the pin's backend, start a fresh run, or
continue with retrieval off to hand the transcript over (see
[Continuing a run](backends.md#continuing-a-run)).

### Structured answers

Use `hrn run --output-schema verdict.json --json "Review the patch"` to
check the final answer. For example, save this schema as `verdict.json`.

```json
{"type":"object","required":["verdict"],"properties":{"verdict":{"enum":["pass","fail"]}}}
```

A batch task accepts the same object inline as `output_schema`. It applies to
the task's answer before `expect` or gates. A planner still writes its usual plan.
The schema is sent to the backend and saved with the task. Keep secrets out of it.

The schema must be a JSON object of at most 16 KiB. Only these keywords work.

- `type` names one of `object`, `array`, `string`, `number`, `integer`, `boolean` or `null`.
- `properties` maps names to schemas. Extra properties are allowed.
  `required` lists distinct names that must be present. Both apply only to objects.
- `items` gives one schema for every array element.
- `enum` lists one or more JSON values. Numbers compare by value.

Unknown keywords anywhere in a schema stop the run before dispatch.
Both schema and answer allow 32 levels of nesting, unique object names,
valid Unicode and decimal exponents that fit a signed 32-bit integer.

The final text must fit in 1 MiB and contain either a complete JSON value
or one triple-backtick block labelled `json`, with fences on separate lines.
On failure hrn asks the same backend to correct the answer once, within the
run's deadline and remaining enforced budgets. The api loop keeps the conversation
and disables tools for the repair. A CLI reuses or forks its returned session
when possible. Otherwise it receives the schema and up to 16 KiB of the previous
answer. CLI permissions still apply. The correction request asks the CLI to skip
tools, which does not guarantee that it will.

Read `result.answer` from the last JSONL result after checking for status `ok`.
A second invalid answer gives `invalid_output` and exit code 1. A timeout,
exhausted budget or backend failure retains its own status. Each configured
batch retry starts another run with its own validation. Omitting the schema
keeps the usual free-text behavior.

### Declared purpose

`hrn run --purpose CATEGORY` declares what a run is for: `review`, `debug`,
`implement`, `refactor`, `test`, `research`, `plan` or `ops`. An invalid flag value
is refused with exit 2 before the run starts. The MCP `run` tool takes the same
optional `purpose` string, and each task in a CLI or MCP batch spec may set it;
invalid values are refused before any task runs. Flag and MCP/batch field values
are case-sensitive and must use the lowercase spellings above (`Review` is refused).

Without an explicit value, a `Purpose: <category>` header on the prompt's first
non-blank line supplies the declaration. The header label and category are
case-insensitive; a non-category value, including free text or `unknown`, is
ignored as a declaration and is never an error; that header line is also excluded
from keyword classification. The explicit value takes
precedence over the header. The effective declaration is saved in `task.purpose`;
no prompt text is added, removed or changed. Watch and reports use it before
falling back to the keyword classifier. An invalid stored `task.purpose` is ignored,
falling back to a valid header or the classifier.

The classifier reads only the lead of a prompt, because long briefs mention every
keyword ("review the diff", "CI", "deploy") somewhere later: the first non-blank
paragraph, and the second only when no rule matches the first, each lowercased and
capped at 600 bytes. An instruction after leading labels such as `Repository: hrn`
is tried before the paragraph as written, and hand-over headings such as
`## Hand-over` are skipped. Its CI, deploy and compare keywords count only in the
lead's first sentence and never inside a branch, file or path name (`ci/pin`,
`deploy-x`, `ci.yml`).

A continued run (`hrn run --continue`, or the MCP `run` tool with `continue_run_id`)
keeps the earlier run's purpose when neither `--purpose`/`purpose` nor a
header names one, as it keeps the mode: its declared purpose, or else the category
the classifier gave its prompt (nothing when that was `unknown`), saved in
`task.purpose` like a declaration. A short follow-up such as "now fix what you
found" is therefore not re-classified. `hrn exec` takes the same optional `purpose`
on `start` (see [the exec protocol](exec-protocol.md#start-caller-exactly-one-the-first-line)).
A batch task's declared purpose shows in `hrn batch show`'s table, the MCP
`batch_show` text and the task list on the watch batch page.

### hrn exec

`hrn exec --protocol v1` lets a supervising program start, follow, cancel and record
one run per process without parsing terminal output. stdin and stdout carry JSON
lines: hrn sends `hello` first, then accepts one `start`, streams complete events,
and ends with `result`. Closing stdin or interrupting hrn cancels the run. See
[the v1 protocol](exec-protocol.md) for messages, capabilities, limits and exit codes.

### Installing from a release

Run this command on Linux or macOS.

```sh
curl -fsSL https://raw.githubusercontent.com/cristiangirlea/harness/main/scripts/install.sh | sh
```

Run this command in PowerShell on Windows.

```powershell
irm https://raw.githubusercontent.com/cristiangirlea/harness/main/scripts/install.ps1 | iex
```

The installers fetch the newest release and check the download against its
`SHA256SUMS` before installing. Set `HRN_INSTALL_VERSION` to a tag such as
`v0.4.0` to pin a release.

```sh
curl -fsSL https://raw.githubusercontent.com/cristiangirlea/harness/main/scripts/install.sh | HRN_INSTALL_VERSION=v0.4.0 sh
```

```powershell
$env:HRN_INSTALL_VERSION = 'v0.4.0'
irm https://raw.githubusercontent.com/cristiangirlea/harness/main/scripts/install.ps1 | iex
```

The script comes from the default branch and `HRN_INSTALL_VERSION` pins only
the binary, so download and read the script before running it if you want to
inspect what it will execute.
The check catches a corrupted or swapped download; the sums file comes from the same release, so it does not protect against a release that was itself tampered with.
If a release lists multiple assets with the same name, the installers use the
last one, as `hrn update` does. The shell installer requires curl or GNU wget.

Set `HRN_INSTALL_DIR` to choose another directory.
The defaults are `$HOME/.local/bin/hrn` on Linux and macOS and
`$env:LOCALAPPDATA\hrn\hrn.exe` on Windows. If the directory is outside
`PATH`, the installer prints how to add it.

`HRN_INSTALL_API` and `HRN_INSTALL_ARCH` are test overrides.
`HRN_INSTALL_OS` is a test override for the shell installer.
`HRN_INSTALL_API` accepts HTTPS or HTTP on a loopback IP literal.

These need a published release; until one exists, install with `go install`.

### hrn update

`hrn update` moves every hrn on this computer to another build in one step, the routine
that used to be done by hand after a merge.

**Sources.** Without a flag it takes the newest GitHub release of `cristiangirlea/harness`:
the asset for this platform (`hrn_<version>_<os>_<arch>[.exe]`, as `.github/release.sh`
names them) and `SHA256SUMS`, and refuses to go on when the checksum does not match. A
download that is redirected is followed only to the release's own hosts over https, at most
five times. A
`GITHUB_TOKEN` in the environment is sent to the API when present and never printed.
`--ref REF` runs `go install github.com/cristiangirlea/harness/cmd/hrn@REF` into a temporary
`GOBIN` (with `GOFLAGS` unset and `GOPROXY` as configured); `--main` is `--ref main`; both
need Go on `PATH` and say so otherwise. `--file PATH` takes a binary already built, say the
one a session built in a scratch folder. Whatever the source, the candidate is run once with
`version` and nothing else, after the checksum. The command prints `installed:` and
`candidate:` lines and stops with `already current` when every target names the same commit or
module version as the candidate; otherwise a target that already does is listed as `already
current` and left alone (no backup, its watch not restarted), and the others are updated.
The newest release never replaces a newer build, such as one from `--main`: that copy is left
alone and counts as current. A build is newer when its module version or its own number is above
the release's; one whose version does not tell, such as a checkout build without tags, is updated.
To go back on purpose, name the source (`--ref v0.4.0`, `--file`) or use `--rollback`.
Two `modified` builds of one commit count as the same only when their files contain identical bytes.

**Targets.** The running executable (resolved through symlinks) and every `hrn` (`hrn.exe`) on
`PATH`, in `$GOPATH/bin` or `~/go/bin` and, on Windows, in `%LOCALAPPDATA%\hrn`, each listed
once with its version line. A file called hrn that does not answer `version` like hrn is left
alone. One that cannot be started, or has not answered after 20 seconds, is left alone too, but
counts as failed.

**Backups.** Each target is renamed to `hrn-<build>-<yyyymmdd-hhmm>.prev[.exe]` beside it
(`<build>` is its short commit or module version, else `unknown`): Windows refuses to overwrite
a running binary but allows the rename. The candidate is copied in under the original name
with mode 0755 and run with `version`; when that fails or says something else, the backup goes
back and the target is reported as failed. The others are still done, and the exit code is 1
when any failed. `--dry-run` prints the plan and changes nothing.

**Rollback.** `hrn update --rollback` finds the newest `hrn-*.prev` beside each target and swaps
it back the same way, the current binary becoming `hrn-<build>-<stamp>.rolledback[.exe]`. A
target without a backup is reported as failed.

**One at a time.** Only one update or rollback works in a folder at a time. Another waits up to ten
seconds, and stops without changing anything when the first is still busy or has changed the copy
meanwhile. The empty `.hrn-update.lock` beside the binary is for this. It stays there and never has to be
removed: the lock ends with the process that holds it. hrn v0.4.0 and earlier do not look at it.

**The watch.** A running `hrn watch` started from one of the targets is stopped after the swap
and the new binary started detached with the same arguments, so `--lan`, `--addr` and
`--public` settings survive. Its output goes to the files the old one wrote to where the
system can tell (Linux), else to `watch-<port>.log` under `HRN_HOME`. The command prints
`watch restarted on <addr>` with the new pid. A watch whose binary could not be replaced is
left running. So is one that belongs to another user, for example under `sudo hrn update`: where
the system shows it, it is reported without changing the exit code, and that user restarts it. A
watch that ended during the update is not started again. On macOS the watch is found through `ps`, which shows the program as it was typed;
a bare `hrn` is looked up on the `PATH` of `hrn update` itself.

**MCP servers.** Running `hrn mcp` processes are listed under "still on the old build until their
host restarts them", with pid, parent and start time. One on stdio is never stopped: the host
(Claude Code, Codex) that started it owns it and respawns it on its next start.

`--restart-mcp` also restarts the [shared servers](mcp.md#one-server-for-every-session---http)
(`hrn mcp --http`) started from an updated copy:

- hrn asks the server to stop, with the token from its `--token-file`. A server with a call
  running refuses, so no call is cut off; one that agrees takes no new call. Open sessions end,
  and their clients initialize again.
- While the server is busy, hrn asks again every 2 seconds for up to 30 minutes and restarts it
  when the calls have ended. `--mcp-wait DURATION` sets the time, and 0 gives up at once. The new
  build is installed before the wait. Ctrl+C or the time running out leaves the server on the old
  build; the same command later tries again. Run it from a terminal: inside a call of that same
  server it would wait for itself, so it is refused.
- If the process that started the server still runs, it is taken for a supervisor and gets 90
  seconds to start the server again. If that process is gone, or nothing answers by then, hrn
  starts the server itself with the same arguments, detached, its output going to `mcp-<port>.log`
  under `HRN_HOME`. On Linux and macOS a server whose starter has gone belongs to a system process
  that always runs, so it gets the 90 seconds too. The server started here gets the environment of
  `hrn update`, so set `HRN_HOME` and the like as they were. A supervisor that takes longer finds
  the port in use. The server exits with code 0, so a supervisor must restart it after a clean
  exit too (`Restart=always` in systemd, not `on-failure`), and best at once: one that takes the
  exit for a crash backs off first.
- Only servers of the user running the update are restarted. An elevated `hrn update` on Windows
  starts the server elevated when no supervisor does, so run it from a normal shell.
- `--dir`, `--token-file` and `--retrieval-profile` must be full paths; otherwise the server is
  left running, since a relative path would mean another folder from here. On macOS a server with a
  space in one of its paths is always left running, as `ps` does not show where an argument ends.
- When every hrn is `already current`, it restarts only the servers started before the installed
  file was written.
- Servers from v0.4.0 and earlier do not know the request: restart those by hand once.

The exit code is 1 when a server was left running on the old build or did not come back.

#### A newer release

At a terminal, `hrn version` and `hrn backends` add one line on stderr when a newer release exists:

```
hrn v0.5.0 is available (this is 0.4.0): run hrn update
```

For this they ask GitHub's release API at most once a day, without a token and for at most two
seconds, and keep the answer in `update-check.json` under `HRN_HOME`. A failed request says nothing
and is not repeated that day. When stdout or stderr is not a terminal, as in scripts and agent
runs, nothing is asked or printed. `HRN_NO_UPDATE_CHECK=1` turns it off.

### Remote development jobs

Set `HRN_SERVER_URL` to the control service HTTPS origin, `HRN_TENANT_TOKEN` to an
issued tenant token, and optionally `HRN_SERVER_CA_FILE` to a PEM CA file. HTTP
is accepted only for loopback fixtures. The tenant and project IDs are issued
by the server; `--base-ref` is a full Git commit registered for the project.
The origin may have a trailing `/`, but no credentials, other path, query
(including an empty `?`), or fragment, and its hostname may not be empty. The CA
path must name a regular file of at most 1 MiB; symlinks to regular files are
accepted. Devices, FIFOs and pipes are refused before they are opened, and on
Windows so are `\\.\`, `\\?\` and `\??\` paths and reserved device names such as
`NUL` or `COM1`.
Submission requires a stable idempotency key and a positive USD cost ceiling.
When `HRN_REMOTE_MAX_COST_USD` is set, a `--max-cost` above it is refused before
any request. Unset means no client cap. The control service reserves each new
job's ceiling against the tenant's budget when configured. The server's
`HRN_MAX_COST_USD_PER_JOB` can also cap each job's ceiling.
See [server/README.md](../server/README.md).
The prompt can be supplied as arguments or on stdin. Remote jobs currently
support only the read-only `api` backend. See [MCP](mcp.md#hrn-as-an-mcp-server)
for the corresponding tools.
Remote jobs refuse enabled retrieval options until the worker can honor their
version pin; use a local run for opted-in retrieval.
MCP servers and `allow_dangerous` are refused at submission and again by the
durable API run path; a stored job with either option fails with a clear result
error before any model call.

`hrn remote events --watch` prints events until it prints one that ends the job,
then exits with status 0, including when the job failed or was canceled. Terminal
event kinds are `succeeded`, `failed`, and `canceled`; `admission_timeout` and
`recovery_resolved` also end the watch when their `details.state` is terminal.
The watch reconnects from the last printed event ID if a stream ends before a
terminal event. Before streaming it reads the job's state (the request `hrn remote
show` makes): if the job has already ended, it prints the events after `--after`, if
any, and exits with status 0 without waiting. Ctrl-C ends the watch early.
Each event's data must be JSON of at most 1 MiB in total, however many `data:`
lines carry it; the space after a field's colon is optional. C1 control
characters (U+0080 to U+009F) and invalid UTF-8 are printed as `\u` escapes, so
the terminal never reads them as control sequences.

### Project knowledge

`hrn knowledge propose` reviews named runs or searches an exact repository (by default,
the last seven days and up to ten runs, with a maximum `-limit` of 25). It uses a read-only Claude or Codex review for
each completed `ok` run, excluding its own reviews. For a batch run, every task that
records it must have status `pass`, and a retry candidate must be the winner. An attempt error, a failure to start, or a failed
gate for that run also excludes it.
The draft adds distinct entries to the active entries. Each new entry keeps only
identifiers of at least three bytes found verbatim in the task prompt, final answer,
changed files, commits, or gate commands and outputs. The source run ID cannot serve
as an identifier. Entries that cite another run in their content or evidence are dropped.
The draft's review fields are empty, so a maintainer must read and edit it and fill in `origin`,
`reviewed_by`, and `review_evidence`. After import, only a passing `knowledge admit`
verdict activates the candidate in this workflow.

`-json` requires `-o FILE`. It writes one object to stdout and keeps diagnostics on stderr.
`draft` is the path written, or `""` when nothing was kept. `proposed` and `kept` count new
entries before and after filtering. `reviewed` lists source run IDs in review order, including
parsed replies with zero entries. `skipped` lists `{run, reason}` for permanent refusals.
`deferred` lists `{run, reason}` for runs that may be judged later. Its reasons are
`over -limit`, `incomplete`, `batch task running`, and `unreadable run` (a run folder
whose record files are not written yet). A run ID with no folder is skipped as `no such run`.
`failed` lists `{run, review_run, error}` for review calls that failed or
returned an unusable reply. An empty `review_run` means no review run ID was available.
Each considered ID appears in exactly one of these four lists. A repeated `-run` ID keeps
the outcome of its first occurrence. Reasons and errors fit on one line of at most 500 bytes.

In both output modes, exit 0 means no review call failed. Deferred runs do not change the exit code.
Exit 3 means at least one review failed. Any entries kept from other runs still form a draft.
With `-json` and explicit `-run` IDs, a selection containing only skipped or deferred runs
exits 0, with or without `-repo`. Other empty selections remain errors. Errors before review, such as
an unreadable base request or an unreachable control service, exit non-zero with stdout empty.

`hrn knowledge markdown -request base.json FILE...` reads only the named files,
resolved inside the repository root with files under `.git` refused, and writes
JSON only. The base import must
have no entries and a non-empty revision; its other fields are kept. Heading
sections merge below `-min-words` (100), split above `-max-words` (800) or 16384
bytes, and overlap by `-overlap-words` (40) when split. Keys carry the relative
path and heading ancestry, sources carry `path@revision`, and evidence records
the limits. Identifiers come from code spans and paths, and only identifier-shaped
ones are kept (see the ranking below); plain words such as `error`
and a single or repeated character (`-`, `...`) stay text. Identifiers the import's deny list refuses, such as `.env`, are left
out, and stderr names the entry and the pattern. It also names entries whose key,
source or content the import would refuse: edit or drop those. Review the
resulting entries and import as before. Ranking
`simple-rare-floor-v4` keeps keys weighted above content. For versions of 20 or
more entries it ignores words found in more than 25% of entries, scores each other
matching word by its rarity (doubled in the key), and returns no context below a
normalised score of 1.31 (`empty_reason=below_threshold`), about one word unique
to the key or two fairly rare words. Exact identifiers still come first
and skip the floor, but only identifier-shaped ones (a space, `_ . / : \ -`, a digit
or an inner capital); plain words are scored as text. Smaller versions rank as
before. A long entry that does not fit the 8 KiB packet arrives as an excerpt
marked `excerpt=true`; its
`content` contains the excerpt and `excerpt` is omitted for whole entries.
Imports refuse entries marked as excerpts.

`hrn knowledge import|search|inspect|active|activate|disable|rollback request.json`
accepts one JSON request file and prints a JSON response. `import`, `activate`,
`disable`, and `rollback` require `HRN_OPERATOR_TOKEN`; read commands use
`HRN_TENANT_TOKEN` or the exact project's worker credential. Set
`HRN_SERVER_URL` and optionally `HRN_SERVER_CA_FILE` for the control service.
Credentials are never placed in request files.

After a ranking change, active knowledge keeps serving with the current algorithm;
search packets report `version_ranking` and `ranking_mismatch`. Activating an older
or untracked version requires re-admission under the current ranking with
`hrn knowledge admit`. Versions created under the current ranking can be activated
directly. Disable and rollback remain available regardless of ranking. The active
version cannot be re-admitted while it is active: disable it or roll back first, admit it,
then activate it again (re-activating it as it stands is refused with the ranking error).
The latest recorded admission supplies the version ranking regardless of verdict;
operators may still override pending or rejected verdicts with `activate`.

`hrn knowledge admit --version ID --spec FILE -b claude|codex` compares the
active version and candidate on the same held-out tasks, using the spec's repeats
(at least two). `--held-out` defaults to 0.3; `--seed` defaults to zero. The spec
must select required retrieval and one tenant, project, revision and model for
all tasks. Both `HRN_OPERATOR_TOKEN` and `HRN_TENANT_TOKEN` are needed: the
operator records the verdict and the tenant credential retrieves context during
the eval. Source run IDs are extracted from entry evidence or supplied with
repeatable `--source-run`; at least one is required. The command prints one JSON
admission record. Higher pass rate beyond repeat movement, or equal pass rate
with at least 10% fewer passing median tokens and settled variance, admits the
candidate. Inconclusive comparisons stay pending; failed-attempt tokens are
reported separately. The previous active version remains available for rollback.

An operator imports only reviewed sources with `origin: "reviewed_source"`,
`reviewed_by`, and `review_evidence`; model-generated candidates are rejected.
Each request names the exact tenant, project, backend, model, and full Git
revision. Imported content revisions and their version membership are
immutable. `active` returns the active and previous version pointers and their
generation. `activate`, `disable`, and `rollback` use `expected_generation` to
reject concurrent changes. `search` uses `query` and optionally `version_id`;
it returns an audited packet capped at 8192 bytes, including a valid empty or
no-match result. `inspect` reads a `version_id`. The server records each search
and ties its query and packet digests to the exact UTF-8 bytes. See
[the control service guide](../server/README.md#approved-project-knowledge) for
the protocol table and request examples.

### Budgets

Turns are a poor proxy for what a run costs: most of the spend is the context
re-sent every turn. Three ceilings, all optional and all off by default.

| Flag | Spec / MCP field | What it does |
|---|---|---|
| `--timeout 20m` | `timeout` | Ends the run when the deadline passes, on every backend. The result is `timeout`, not `canceled`, so a slow run is distinguishable from an interrupted one. |
| `--max-cost 2.50` | `max_cost_usd` | The api loop stops before a turn that would take its estimated cost past the limit. The result is `budget`, and the cost so far is still recorded. |
| `--task-budget 64000` | `task_budget` | Tells the api backend's model how many tokens it has for the whole task, so it paces itself and finishes rather than being cut off. Minimum 20000, checked before the run starts. |
| `--mask-tool-results N` | `mask_tool_results` | Opt into masking older tool results in outgoing api requests, in steps of N, keeping the newest N to 2N-1 whole once masking starts. Replaces server clearing; stored history stays whole. Default 0 (off); negative values are rejected. See [backends](backends.md#context-management). |

The CLI backends cannot enforce a cost or token ceiling, so they say so once and
carry on; the timeout applies to them all the same. The cost ceiling is checked against
hrn's own estimate, so a model with no price in the table cannot be capped and the run
says so instead of pretending.

Agent CLIs and shell commands start in a Windows Job Object or a Unix process group.
Cancel or timeout kills that tree; CLI cleanup can take up to about 15 seconds while
stdout/stderr reads are bounded and remaining processes are checked (survivors or
unavailable Windows containment are reported). On Windows, a CLI's leftover background
processes end when the run ends, including after a normal exit, because the job is
closed. On Unix, background processes survive a normal exit and are killed only on
cancel or timeout; children can escape the group with setsid.

On Unix, Ctrl+C, SIGTERM and SIGHUP cancel runs. A process in the tree that reads the
terminal (such as a credential or host-key prompt) stops because the tree is not the
terminal's foreground process group.

On Windows, closing the console, logging off or shutting down reaches hrn as
SIGTERM. It has a few seconds to save the cancelled record while the job ends the
process tree. On Linux with procfs mounted with hidepid=2, a tree member owned by
another user (sudo or a setuid helper) is invisible to the check, so "gone" can be
optimistic.

Where a cost comes from depends on the backend. The claude and opencode CLIs report one
themselves; on a subscription that figure is what the run would cost at API list
prices, not a charge. codex, gemini and agy report none. The API returns token counts only,
so the api backend prices them from a table in `internal/agent/api.go`: Anthropic's
first-party list prices per model, including the newer models' own cache-read prices,
with cache writes at 1.25x input. A dated snapshot id such as
`claude-haiku-4-5-20251001` is priced as its model. A model missing from the table has
no estimate, and the run says so at the start rather than showing a cost of zero.

### Practice

`hrn bot practice` shows today's UTC exercise. `swap` selects another before it is
answered; `answer` reads stdin, or `answer --file PATH` reads a file, saves it and
shows the reveal. `mark got_it`, `mark partly`, or `mark missed` records a self-mark.
`read owner/repo#n` starts a read of an open pull request; answer and mark it the
same way. Return to the daily exercise with `hrn bot practice`. Up to three reads
may be started per UTC day, including a daily exercise of that kind. The read earns
experience only if the pull request merges after the answer. GitHub exercises need
`gh`; recall reads the committed `PLAN.md` from repositories in run and batch records.
Material and reveals are masked before storage. Practice remains available when the
game is disabled.

### Agent2Agent (hrn a2a)

`hrn a2a` offers a small, local subset of the
[Agent2Agent 1.0 specification](https://a2a-protocol.org/v1.0.0/specification/): a
fixture for clients, one run's status over loopback HTTP and one text review. It
cannot submit, list, stream or cancel tasks, and it claims no full protocol
conformance.

Every form reads its key from `HRN_A2A_TOKEN`, which must be a private random value
of at least 32 characters. Keep it out of command lines, shell history and agent
prompts; the review child that runs Claude gets it cleared.

#### The local fixture

`hrn a2a` reads one JSON envelope of at most 4096 bytes from stdin, ending at EOF,
and writes an Agent Card or a Task as JSON. Errors go to stderr with a nonzero exit.

```powershell
$env:HRN_A2A_TOKEN = [Guid]::NewGuid().ToString('N')
@{token=$env:HRN_A2A_TOKEN; operation='Card'} | ConvertTo-Json -Compress | hrn a2a
@{token=$env:HRN_A2A_TOKEN; operation='GetTask'; id='demo'} | ConvertTo-Json -Compress | hrn a2a
Remove-Item Env:HRN_A2A_TOKEN
```

The envelope carries the token; `operation` is `Card` or `GetTask`, and the only task
is the fixed completed `demo`. The fixture never reads run records, starts a backend
or opens a listener.

#### One run's status over loopback

`hrn a2a serve RUN_ID` needs `HRN_HOME` set to the run store and `RUN_ID` naming one
existing run that the local viewer may read. It listens on 127.0.0.1 only, on a port
the system picks, and prints its base URL as the first line on stdout. Ctrl+C stops
it. The HTTP is plain, for this machine only.

- `GET /.well-known/agent-card.json` returns the Agent Card without a token.
- `GET /tasks/RUN_ID` with `Authorization: Bearer TOKEN` returns the run's ID, context
  ID and state: a run without a result is working; `ok` maps to completed, `canceled`
  to canceled, `refused` to rejected and every other known result status to failed.
- A request whose `Host` is not the printed address answers 403 and any method but
  GET 405. Without the token every other path answers 401, with it 404, so a caller
  without the token cannot learn which runs exist.

Ownership is checked at startup and again on every read, and a missing record and one
the viewer may not read answer alike. History, logs and output are never returned.

`cmd/hrn/testdata/a2a_sdk_smoke.py` checks discovery and authenticated GetTask with an
independent client, the A2A Python SDK, against a temporary run store. It is a manual
check that downloads the SDK, so CI does not run it:

```powershell
go build -o ./hrn.exe ./cmd/hrn
uv run --isolated --with a2a-sdk==1.0.0 python cmd/hrn/testdata/a2a_sdk_smoke.py ./hrn.exe
```

#### A text review, locally or over SSH

`hrn a2a ask [SSH_ALIAS]` sends the UTF-8 text on stdin, at most 64 KiB, for one
review by Claude and prints the review. Without an alias it starts `hrn a2a review-peer` as a
child process, which inherits `HRN_A2A_TOKEN`. With an alias it runs that fixed
command on the alias's host over `ssh -T -x` with batch mode, strict host key
checking, no forwarding and no local command; `ssh` itself gets the token cleared, as
it travels only in the request's `Authorization` header. That host needs the same
`HRN_A2A_TOKEN` in its non-interactive environment and an `hrn` with this command on
its `PATH`. The peer's stderr, and the `ssh` errors, show on the caller's stderr. The
alias is a `Host` entry from your SSH configuration: a letter or digit first, then
letters, digits, `.`, `_` or `-`. The printed review has control characters replaced,
so it cannot drive the terminal.

```powershell
Get-Content -Raw ./draft.txt | hrn a2a ask
Get-Content -Raw ./draft.txt | hrn a2a ask build-host
```

`hrn a2a review-peer` answers HTTP/1.1 on stdin and stdout; the Agent Card's origin,
`http://hrn.invalid`, names the pipe, so no TCP listener is opened. A session takes
one bounded message and keeps one task: SendMessage returns the finished task,
GetTask reads its review, and an identical retry reuses the result while a different
message is refused. Closing the pipe discards the task.

The review runs on the peer's native Claude plan login: the peer's backend
preferences, the organisation's and the user's together, must enable Claude, declare
no provider for it and name no accounts. It runs in a fresh temporary folder,
read-only, with no tools and no skills, for one turn and at most two minutes, and it
spends that plan's allowance. Only the text from stdin is sent; a failed review
reports a failed task without the backend's error, and a refusal by the preferences
is written to the peer's stderr. Claude Code still loads the peer user's own
configuration (user-level instructions and settings) and keeps the session's
transcript there, the reviewed text included, as it does for any run.
