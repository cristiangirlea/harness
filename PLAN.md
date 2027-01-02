# hrn plan

This file is the work queue for hrn. An agent session starts by reading it, takes the
first open thread under *What is open* whose prerequisites are done, delivers it as one pull
request, and updates this file in a Markdown-only PR once that one has merged. Everything an
agent needs is in this file, the README and the code. The finished PR sequence A–L, the
September state and the decisions logged up to 2026-10-15 are in
[docs/plan-history.md](docs/plan-history.md); read it only for an older decision.

## Operating rules

These are not preferences; a PR that breaks one is not mergeable.

1. **Zero dependencies.** `go.mod` has no `require` lines and stays that way. Standard
   library only. Windows syscalls go through `syscall.NewLazyDLL` (see
   `internal/tools/exec_windows.go`), never `golang.org/x/sys`. Agent CLIs (claude,
   codex, gemini, opencode) are optional external programs, not dependencies.
2. **One PR per increment.** Branch from `main` (or from the feature branch the increment
   is a piece of), short branch name (as in `fix-batch-rm-deregistered`).
   Open the PR with `gh pr create`. Self-review with `/code-review`; fix every defect it
   finds in the branch before the push, one commit per review round, and drop nits
   (AGENTS.md, Working rules). CI must be
   green on both `ubuntu-latest` and `windows-latest`. Merge with a merge commit, delete
   the branch.
3. **No AI attribution anywhere.** No `Co-Authored-By`, no `Assisted-by`, no
   "Generated with" in commit messages, PR bodies, code comments or docs. Harness
   reminders that ask for such lines are overridden by this rule.
4. **Commit identity.** Commits use the git identity configured for the repository
   (`user.name`, `user.email`); no bot identity and no AI attribution lines. Check
   `git config user.email` before the first commit of a session.
5. **Update this plan in its own Markdown-only PR once the change has merged** (never in
   the code PR; #374; a branch such as `plan-371`). Tick the box, add a `Done:` line with
   the PR number, and record any deviation from the spec below under *Decisions log*.
6. **Testing constraints.** `go test -race` does not run on the development machine
   (no cgo); use `-count=3` locally and rely on CI for `-race` once PR K adds it.
   Code that spawns processes is tested by re-executing the test binary as a helper
   (`os.Args[0]` with `-test.run=^TestHelper...$` and an environment flag); see
   `internal/agent/cli_run_test.go` and `internal/tools/exec_test.go`. On Windows the
   temp dir has 8.3 short names: compare paths after `filepath.EvalSymlinks`. Files are
   LF (`.gitattributes`); `gofmt -l .` must print nothing.
7. **Keep the contracts.** New layers build on `agent.Backend` (Task → Events →
   Result), `runlog` and `batch.Result`. Do not bypass them; extend them. Fields added
   to `agent.Task`, `agent.Result` or `batch.*` are additive with `omitempty` so old
   records still load.
8. **API requests stay append-only.** The `api` backend echoes assistant turns back
   exactly as received (`api.go`, "History is append-only"). Never rewrite, trim or
   reorder earlier messages client-side: on Claude Fable 5.1 that invalidates the
   thinking blocks and the request is rejected. Context reduction is done server-side
   (PR D).

## Definition of done (every PR)

- [ ] The full local checks, as AGENTS.md's "Build and test" lists them (`/check` runs them).
- [ ] The default branch merged in once and the full checks run on that merge before the push (CI
      tests the merge with `main`).
- [ ] An independent review (`/code-review`): every defect, security point or missing test it
      finds in the branch's own code fixed in the branch before the push, blocking or not. Nits
      dropped (at most a line in the PR); only work outside the branch or a maintainer's decision
      becomes an issue, never a follow-up of a follow-up. Reviews are text and commits are
      changes: everything found before a commit exists goes into that one commit, and each later
      round's fixes into one more.
- [ ] CI green on ubuntu and windows.
- [ ] The relevant guide in `docs/` updated for any new flag, field, command or status, and
      README when the overview changes.
- [ ] Merged with a merge commit; branch deleted.
- [ ] Then this file, in a separate Markdown-only PR (never in the code PR): box ticked,
      `Done: PR #n, <date>` under the PR heading, deviations in the *Decisions log*; a fix
      with no item here gets a Decisions-log entry naming the issue and the PR.

## What is open

Every lettered increment is done. These are the threads the log leaves behind, in the
order they are worth taking:

1. ~~**One options struct.**~~ Done as PR L (#16).
2. **Measure the context-editing default.** Under consideration, with item 5 (#116).
3. ~~**Record what the server cleared.**~~ Done as PR R, verbatim, since the shape is
   undocumented here. Read the first real reports and decide whether to parse them.
4. ~~**The eval judge.**~~ Done as PR M, with `expect`, a tool-call column and the count
   of passes that changed nothing.
5. **A real api run.** Under consideration, with item 2 (#116).
6. ~~**A `batch` tool in `hrn mcp`.**~~ Done as PR N: `batch`, `batch_show` and
   `batch_merge`.
7. ~~**Release binaries.**~~ Done as PR P. No release has been cut: that, and making the
   repository public, are a maintainer's to do.
8. ~~**`hrn eval diff <a> <b>`.**~~ Done as PR Q, with `hrn eval list`.
9. ~~**A live view.**~~ Done as PR V (#34): `hrn watch`, `hrn show -f`, and `--lan` for a
   phone, read-only and without a login for now.
10. ~~**An access key for `hrn watch --lan`**~~ Done as PR W (#39, closes #33): `--lan=NAME`, a QR
    code of the phone link, phone-sized lists, and the key at the door for anything that would
    act. Viewing stays keyless.
11. **A status bot**: something on screen that says what hrn is doing and asks for the decisions
    it waits on (an approval, a failed gate: retry or stop, merging the branches that passed), and
    acts on the answer. Its eyes are `hrn watch`'s streams (`/stream/index`, `/stream/run/<id>`,
    `/stream/batch/<id>`), its hands `hrn mcp`'s tools (run, batch, batch_show, batch_merge;
    approvals already reach an MCP host by elicitation). The missing piece is a place where
    pending decisions wait: today an approval is a prompt in the terminal of `hrn run` or a
    question to the MCP host, and nothing else can answer it. Its actions go through hrn watch's
    door: they must send `Options.Key` in `X-Hrn-Watch-Key`, which hrn watch does not set yet.
    - ~~Part 1, her eyes and voice.~~ Done: PR #89, 2026-10-11 (closes #59). The bot is **Ada**, a
      female robot scarlet macaw: `hrn bot`, `/bot`, sentences in plain UK English made in Go,
      speech, notifications, skip, snooze, mute, push-to-talk for commands that steer her only.
    - Her purpose is super intelligence. In this order: her own recorded voice (#83); a live map
      of where the work is across the entire workflow, every repository and every stage from idea
      to release (#90); then decisions and actions, behind #38; then planning and improving hrn
      itself (the self-improvement loop).
    - [x] Recording her voice ([#91](https://github.com/cristiangirlea/harness/issues/91), the
      first slice of #83). Done: PR #93, 2026-10-11. `/voice`, for this computer only: 523 lines
      to read (everyday ones mixed with Ada's own, made by her wording functions) and a mode that
      records talk, saved as WAV with `metadata.csv` into a folder the speaker picks. Next in #83,
      each download approved by a maintainer first: a taste with Chatterbox, transcribing talk
      with Whisper, training with Piper, and Ada speaking with the voice.
    - [x] Ada speaking through a local speech program
      ([#950](https://github.com/cristiangirlea/harness/issues/950), the hrn side of #83).
      Done: PR #954, 2026-11-19. `hrn watch` and `hrn bot` take `--voice PROGRAM` and
      `--voice-arg`: the program is started without a shell with a small environment, reads one
      sentence on standard input and writes a WAV file; `/bot/voice` serves it to this computer's
      browser only, to Ada's own page only, cached in memory, and the page falls back to the
      browser's voice. Deviations from the issue: on Windows the program must be an `.exe` (Go
      resolves a name without an extension to a batch file beside it), and the route needs a
      header only Ada's page sends, since it is the first GET route that starts a process. No
      engine is bundled or chosen; the voice itself stays in #83.
    - Ada where the user works, after the map of #90 and behind the masking of
      [#304](https://github.com/cristiangirlea/harness/issues/304) (secrets masked in everything
      hrn watch, `hrn show`, the renderer and the bot display): a Claude Code side pane with Ada
      reacting to the live session, the map in short form and the session meter, the session
      recorded under `~/.hrn` so reports and hrn watch include the user's own sessions
      ([#305](https://github.com/cristiangirlea/harness/issues/305)); and Ada gamified, experience
      gathered by working with the AI, from real outcomes only, with Ada's own growth beside it
      ([#306](https://github.com/cristiangirlea/harness/issues/306); the four maintainer
      decisions answered on the issue 2026-10-25, the design in `docs/experience.md`: PR #642,
      2026-10-25; the ledger slice next). #304 done: PR #314, 2026-10-14.
12. **Guard rails**, in this order:
    - ~~[#36](https://github.com/cristiangirlea/harness/issues/36): what agents may do.~~
      Done as PR X (#44, closes #36): the guarded environment for every backend, claude's
      deny rules, and the api loop's guard extended to secret files and the guard's own
      variables. Left: codex's own sandbox under the guard, and per-CLI rules for gemini
      and opencode (their runs say what is unguarded).
    - ~~[#37](https://github.com/cristiangirlea/harness/issues/37): spending.~~ Closed
      2026-10-16 as not needed while every run is on a plan backend (Decisions log).
    - [#38](https://github.com/cristiangirlea/harness/issues/38): control. Confirmations,
      an allow-list and an audit log for the bot's and the phone's actions, before item 11.

13. **Ada OS's engine interface** ([#49](https://github.com/cristiangirlea/harness/issues/49)):
    Ada, a separate private repository, runs hrn as its engine and needs a versioned interface
    instead of terminal output. Four PRs, in this order:
    - [x] Reasoning effort for codex and claude. Done: PR #50, 2026-10-11.
    - [x] Run records surface write failures. Done: PR #51, 2026-10-11.
    - [x] Agent CLIs run in a contained process tree. Done: PR #52, 2026-10-11.
    - [x] `hrn exec --protocol v1`, documented in `docs/exec-protocol.md`. Done: PR #53, 2026-10-11.
14. ~~**Carry on at a plan's usage limit**~~ ([#43](https://github.com/cristiangirlea/harness/issues/43)).
    Done as PR #46, 2026-10-11: a `limited` status, claude and codex carrying on each
    other's runs, reset times remembered in `limits.json`, `no_switch`. See the Decisions
    log, 2026-10-11.
15. **What a run was for, and what it costs** (from classify-sessions, a session analytics tool):
    its purpose rules and its honest cost ("unknown cost is never zero"), brought into hrn. The
    work goes through `hrn batch`, so hrn watch shows it as batches. Three PRs, in this order:
    - [x] A batch's runs link to their batch on hrn watch ([#61](https://github.com/cristiangirlea/harness/issues/61)).
      Done: PR #67, 2026-10-11.
    - [x] `internal/purpose` and `hrn report --by purpose` ([#62](https://github.com/cristiangirlea/harness/issues/62)).
      Done: PR #121, 2026-10-12.
    - [x] hrn watch: what the listed runs were for and what they cost, as a lower bound
      ([#63](https://github.com/cristiangirlea/harness/issues/63)); a first, budget-free step
      towards #37. Done: PR #123, 2026-10-12.
16. **Disk: clear what merged work leaves behind** (after two work drives filled with worktrees
    and Rust build folders). Deterministic, no model involved, and nothing local goes before its
    merge is proven. Three PRs, in this order:
    - [x] `hrn gc`: worktrees whose pull request is proven merged
      ([#78](https://github.com/cristiangirlea/harness/issues/78)). Done: PR #95, 2026-10-12.
    - [x] `hrn gc`: idle build caches (`CACHEDIR.TAG`), oldest first when a drive runs low
      ([#79](https://github.com/cristiangirlea/harness/issues/79)). Done: PR #131, 2026-10-13.
    - [x] `hrn batch merge --rm` ([#80](https://github.com/cristiangirlea/harness/issues/80)).
      Done: PR #221, 2026-10-13.
    - [x] `hrn ws`: reusable workspaces per repository
      ([#133](https://github.com/cristiangirlea/harness/issues/133)). Done: PR #144, 2026-10-13.

17. **Durable project workers and project retrieval** ([#142](https://github.com/cristiangirlea/harness/issues/142)):
    The work adds a separate `server/` module with a PostgreSQL control service and project
    worker, durable checkpoints in the api loop, `hrn remote` and its MCP tools, and
    development charts; it wires approved project knowledge with text retrieval into runs,
    batches and evals.
    Implemented against `634507a` and kept as local snapshot commit `8fc689e`, the work
    lands onto today's main in slices through the feature branch `durable`.
    - [x] [#134](https://github.com/cristiangirlea/harness/issues/134) docs: the accepted spec, the retrieval plan and a PLAN.md item. Done: PR #143, 2026-10-13.
    - [x] [#135](https://github.com/cristiangirlea/harness/issues/135) api: durable execution checkpoints for the api loop. Done: PR #150, 2026-10-13.
    - [x] [#136](https://github.com/cristiangirlea/harness/issues/136) agent: usage metadata with backend-aware token semantics. Done: PR #158, 2026-10-13.
    - [x] [#137](https://github.com/cristiangirlea/harness/issues/137) server: PostgreSQL control service and project worker, a separate module. Done: PR #159, 2026-10-13.
    - [x] [#138](https://github.com/cristiangirlea/harness/issues/138) remote: `hrn remote` and the MCP remote tools. Done: PR #175, 2026-10-13.
    - [x] [#139](https://github.com/cristiangirlea/harness/issues/139) deploy: development charts, image and chart verifier. Done: PR #174, 2026-10-13.
    - [x] [#140](https://github.com/cristiangirlea/harness/issues/140) knowledge: approved project knowledge and text retrieval in the control service. Done: PR #181, 2026-10-13.
    - [x] [#141](https://github.com/cristiangirlea/harness/issues/141) retrieval: wiring in runs, batches, evals and MCP, with the fixture comparison. Done: PR #186, 2026-10-13.
    - [x] `durable` into main. Done: PR #266, 2026-10-14.

18. **Cheaper runs: shape what the agent reads, route by evidence, keep the scripts it retypes**.
    In the sample in `docs/evaluations.md` (nine runs over a week), output is about 2% of the
    tokens moved and cache reads of the growing context are most of the rest, so shorter answers
    can save little. The levers are what the agent reads, which effort and model answer, and what
    it writes twice. In this order, each its own PR:
    - [#295](https://github.com/cristiangirlea/harness/issues/295): measure first, from the run
      records: tool-result bytes by shape, and the inline scripts written again and again.
      Done: PR #330, 2026-10-14. The page says shaping can touch about 10% of the context
      carried (terminal output most of it) and kept scripts under half a percent.
    - [#151](https://github.com/cristiangirlea/harness/issues/151) and
      [#264](https://github.com/cristiangirlea/harness/issues/264): an unknown cost is never
      zero and a cache read is counted once, before any saving is claimed. #151 done:
      PR #313, 2026-10-14. #264 done: PR #321, 2026-10-14.
    - [#296](https://github.com/cristiangirlea/harness/issues/296): large tool results shaped
      per kind (tests, logs, JSON, tables, terminal), the original kept behind a handle,
      invariants checked, measured by an eval in hrn-evals. Done: PR #335, 2026-10-14, for
      terminal, log and test output, off by default; the eval and its run wait for a maintainer.
    - [#297](https://github.com/cristiangirlea/harness/issues/297): a routing table from eval
      results (purpose to backend, model and effort), applied when a run names none and
      recorded in the run; effort first, then model; the AdaNext allocation as the first table,
      local models once a hrn-evals suite has measured them (the eval #224 asks for). Done:
      PR #329, 2026-10-14. The table in force: hrn-evals eval `f353a` of 2026-10-15 (six tasks,
      Sol and Sonnet at medium, Luna and Haiku at low, three repeats, 64 of 72 passed): Sol for
      debug, implement and research, Luna low for test and unknown; recorded in hrn-evals
      PR #12 (`results/2026-10-15-routing.md`), after the codex-only first table of eval
      `b123c` (PR #11). Claude never wins a tie because codex stores no cost data and the
      eval table read that as zero until #378 (PR #383) priced codex at list price too; the
      next hrn-evals run ranks the two on the same footing.
    - [#298](https://github.com/cristiangirlea/harness/issues/298): a header, rules and a
      CI-verified index for the scripts agents write twice, kept under `scripts/`. Done:
      PR #317, 2026-10-14.
    The gate side lives in adanext-exec (output shaping, and the hint when a kept script covers
    a command: adanext-exec #1 and #2); the rule for claiming a saving and the page of where
    each model loses live in hrn-evals (#3 and #4).
    Second round (follow the more mature patterns where they beat ours), each its own PR, in
    this order:
    - [#436](https://github.com/cristiangirlea/harness/issues/436): adversarial probes and a fuzz
      target for the summary invariants, before shaping runs by default. Done: PR #468,
      2026-10-16.
    - [#437](https://github.com/cristiangirlea/harness/issues/437): a bounded originals store
      that refuses rather than evicts, and `read_original` by line range or JSON pointer;
      in the same PR as [#337](https://github.com/cristiangirlea/harness/issues/337), which
      touches the same lookup (originals across a continuation). Done: PR #601, 2026-10-19.
    - [#336](https://github.com/cristiangirlea/harness/issues/336): JSON and tabular summaries.
      Done: PR #487, 2026-10-16.
    - [#435](https://github.com/cristiangirlea/harness/issues/435): hrn owns the terminal for
      every backend, so shaped output reaches claude, codex and agy runs too.
    - [#439](https://github.com/cristiangirlea/harness/issues/439): an advisory Claude Code hook
      that names a kept script covering a command, until the gate does it (adanext-exec #2).
      Done: PR #481, 2026-10-16.
    - [#438](https://github.com/cristiangirlea/harness/issues/438): measure what tool definitions
      cost per api turn, and trim them only if it pays. Measurement and byte budget done: PR
      #492, 2026-10-16; trimming deferred (2026-10-19).
    - hrn-evals #30: a routing suite of real tasks, two or more per purpose, with multi-step
      requirements, so the table rests on more than ten small fixtures. Done: hrn-evals PR #39,
      2026-10-16.
    - [#441](https://github.com/cristiangirlea/harness/issues/441): comments (whole-line comments
      are 19% of non-test Go bytes, paid by every agent that reads a file). The rule and a comment
      check with a baseline land before every slice above, so new code stops growing them; the
      package-by-package cleanup lands after all of them. Done: PR #457, 2026-10-16 (the rule and
      the check); the cleanup in PRs #602 and #604, 2026-10-19, and #615, #617, #618 and #620,
      2026-10-20. Comments are now 8.8% of non-test Go bytes and the baseline holds only its
      header.
    - [#488](https://github.com/cristiangirlea/harness/issues/488): a run loads only the MCP
      servers, plugins and skills its task needs, on claude and codex. Done: PR #595, 2026-10-19.

19. **Carry on when a provider fails, not only at a usage limit.** Item 14 moves a run to a
    partner when a CLI says its plan's limit was reached, and the api loop retries overloaded and
    server errors after the server's backoff. A claude, codex or agy run that ends because its
    provider was overloaded, unavailable or unreachable still ends as `error`, and a batch
    attempt spends its retry on the same backend. One PR:
    - Recognise those endings in the CLI adapters (their own error text, never a guess from the
      exit code) and record them as a status of their own, additive in the run record.
    - Retry once on the same backend after a bounded backoff, then carry on with the item 14
      partner rules (enabled, ready, plan-billed only, never api; `no_switch` still stops it).
    - Tests with `TestHelper*` CLIs printing each provider's real outage text; docs in
      `docs/backends.md` beside the usage-limit section.

Left out on purpose: real sandboxing for yolo (a project, not a PR; the guard says it is a guard
rail), a daemon or queue (batch plus cron or the MCP tool covers it), and MCP over HTTP (every host
met so far speaks stdio). A web dashboard was on this list ("report and batch show answer the
questions") until a live view was asked for on 2026-10-10: neither of them follows a run while it
happens.

## Under consideration

Things kept but not active (2026-10-16). Each says what would bring it back.

- **Context editing against the prompt cache**
  ([#116](https://github.com/cristiangirlea/harness/issues/116)), with What is open items 2 and 5.
  The api backend asks for server-side clearing of old tool results by default, and a clear
  invalidates the cached prefix from that point; the balance has never been measured on a real
  long run, and the backend has never run against Anthropic's API (everything in it is covered by
  a fake server). #116 asks for the same long task with edits on and off, a fixed model and
  settings, and a cost cap and decision criteria set before any real call, judged on modelled
  usage and cost, task success and the context trajectory, then a published decision on the
  default. `scripts/api-check.sh` runs that comparison and the first real run in one command once
  a key is set; compare the first real estimates with the console's bill. Back when an API key or
  a real Anthropic endpoint is used: today every run is on plan backends (the claude, codex and
  agy CLIs).
- **Measuring `compact_window`**, the last item of
  [#208](https://github.com/cristiangirlea/harness/issues/208) (closed by PR #450): measure it on
  a long real task (cache reads, turns, result checks) before recommending a default. Back when
  a maintainer approves the plan usage for that run.

## Decisions log
- 2027-01-02 (#1002, PR #1219) — Each ledger append holds an OS lock from the key check through
  the write. A fold shares 250 ms of lock wait across events and badges so a retry can add
  missing badges without repeating events.
- 2027-01-02: #1021, `call_id` is the backend's own ID and not unique within a run, since an output repair
  starts the backend again: a result belongs to the latest call with its ID (PR #1214).
- 2027-01-02: #816, the index list comes from the purpose card's pass; a row is built when its run is first
  listed and is the same for every viewer, while who may read it is decided on each refresh (PR #1215).
- 2027-01-02: #841, the Markdown builder keeps what the search counts as identifier-shaped, minus one
  character alone or repeated; the labelled corpus is rebuilt and its numbers did not move (PR #1216).
- 2027-01-02: #1193, a copy that prints nothing for `version` within 20 seconds counts as failed; one that
  prints anything else is another program and is left out (PR #1210).
- 2027-01-02: #1188, `Result.WholeUsage` says which endings have whole counters without metadata, for the
  retrieval comparison and answer repairs (PR #1208). Claude and gemini repairs are always whole, since
  they report only at the end. opencode and api runs that are cut off still carry no marker.
- 2027-01-02: #1197, an update or rollback locks the copy's folder and reads the version again once it
  holds the lock (PR #1203). The lock file is never removed, since that could let two runs in. hrn v0.4.0
  and earlier do not look at it.
- 2027-01-02: #1187, `tools.FromMCP` decodes a tool's schema with `kernel.UnmarshalExact` (PR #1204).
- 2027-01-02: #1190, a retrieval comparison accepts `invalid_output` as a failed task and still refuses
  `limited` (PR #1205): the plan ended that run, so a failure would blame the variant.
- 2027-01-02: The approval question is built from the input as the tool decodes it, cuts nothing and
  marks every row that is not hrn's own (PR #1200). A file write still names only the file.
- 2027-01-02: hrn's guarded git commands also turn off hooks named in the repository config, and batch
  makes and removes task branches and worktrees through them (PR #1201). Slots and `hrn gc` keep
  plain git for the rest, since a full guard would also turn off an operator's own hooks there.
- 2027-01-02: #1180, `kernel.UnmarshalExact` decodes saved and streamed content blocks with the
  numbers as sent (PR #1189). A tool input that arrives whole keeps `1.0`, which used to become `1`.
- 2027-01-02: #951, a batch marks hidden files `skip-worktree` while the agent runs (PR #1195). A
  killed hrn leaves the marks, so a slot with them is not reused and `hrn batch rm` refuses the
  worktree. An agent can still ask git for the names, which the issue accepts.
- 2027-01-02: #826, a retrieval comparison counts an attempt without `usage_metadata` unless its run
  timed out, was canceled or failed (PR #1191): its total may hold the finished steps only. A run
  stopped by its turn or budget limit counts.
- 2027-01-02: #825, `hrn knowledge markdown` applies the import's deny list (PR #1196). It drops
  refused identifiers, and names refused entries but still writes them: the operator decides. A test
  keeps the two copies of the list the same.
- 2027-01-02: #1192, an update tries a rename again for up to three seconds while Windows says the
  file is in use, and looks for a taken backup name before every try (PR #1198). Two updates of one
  copy at once can still lose a build (#1197).
- 2027-01-02: #1154, hrn's MCP client and the remote tools decode structured results with
  `json.Number` (PR #1179), so whatever reads `StructuredContent` gets that type where it got
  float64. A resumed API run can still round a number in a tool call (#1180).
- 2027-01-02: #1178, one helper, `tools.CompactJSON`, writes a tool call's arguments for the approval
  prompt, the run display and the watch page (PR #1184). Numbers keep the form they were sent in, so
  `0.10` is no longer shown as `0.1`.
- 2027-01-02: #1006, `hrn show` has its own exit codes for a missing run (4) and for one whose record
  cannot be read (3) (PR #1185). A runs folder that is missing or unreadable stays 1: every run looks
  missing then, and a caller must not take that for a run that is gone.
- 2027-01-02: #991, the feed test no longer depends on two items overlapping by chance (PR #1181):
  the first holds its slot until a second runs, within 20 seconds.
- 2027-01-02: #1144, the bot display test backdates the run's recorded start by a minute (PR #1182),
  so a clock that steps or ticks coarsely no longer decides it.
- 2027-01-02: #995, four tests that stop a proxy or server check its own listener, which answers a
  second close with `net.ErrClosed` (PR #1183). Dialling the freed port could reach another test. The
  one in `internal/agent` cannot reach the listener: it checks that whatever answers on the port no
  longer knows the run's token.
- 2027-01-01: #1174, a verification receipt's partial file has a random name (PR #1176), so one that
  Windows would not remove no longer stops the second publish of a canceled verification. The link
  still keeps a receipt from being replaced. A partial left behind stays in the folder and is never
  read. On Windows the test does not check that a publish removes its partial; Linux CI does.
- 2027-01-01: #1170, the exchange journal tests look only for partial files of the publish they test
  (PR #1175): another program can refuse the removal of the one that starting an exchange leaves.
- 2027-01-01: #1168, two `internal/watch` tests no longer depend on how fast the machine is (PR
  #1172). Their waits only end a hang (20 s), and the cooldown is measured from the first write,
  which no wake can precede. The cooldown test no longer catches a wake that comes much too late:
  any bound that would is the bound that failed under load, and a load-proof check needs a clock
  the test can set in `watchFlowFile`.
- 2027-01-01: #1166, the batch record save tests no longer fail when another program holds a file
  for a moment (PR #1171). A real rename waits for real, and the give-up tests check that the save
  asked to remove its temporary file, through a new `saveRemove` variable that only tests assign.
  They no longer prove the file is gone: another program can refuse that removal.
- 2026-12-30: #1164, the rename that replaces an offline exchange journal waits out a brief hold
  by another program, with the retry a batch record save already had (PR #1167). The link that
  creates a first journal is not retried: its target does not exist yet, so no other program can
  hold it, and a retry would only delay a real refusal. One publish can replace the journal twice,
  so a hold that never ends is reported after about four seconds at most.
- 2026-12-24: #1128, `hrn update` restarts a watch only when it is the user's own (PR #1163). Another
  user's watch is left running and reported without changing the exit code, since the update did what
  it could. The processes are listed after the download or build and again right before the stop: a
  build takes minutes, and a pid can be reused.
- 2026-12-24: #1125, `hrn update` reads the commit and `+dirty` from every pseudo-version form (PR
  #1162), so two edited builds made after a tag are compared by their bytes again. An edited build
  made exactly on a tag (`v0.4.0+dirty`) no longer counts as the release.
- 2026-12-23: #1158, [two-phase offline fixtures](docs/batches.md#two-phase-offline-fixtures)
  wait for both investigations before freezing suggestions (PR #1159). Only
  the supervisor imports the results. It checks each branch and their combination
  with the same script. A historical pass requires all three original receipts.
  Run the checks again for a current verdict. This command supports only offline fixtures.
- 2026-12-23: #979, [structured answers](docs/commands.md#structured-answers) allow
  one correction on the same backend within the run's limits (PR #1155). A second
  invalid answer ends the run with `invalid_output` and keeps the final text.
  The schema applies to the worker. A configured batch retry starts a new run.
- 2026-12-23: #1148, [offline exchange records](docs/run-records.md#offline-exchange-records)
  bind each finding and response to a synthetic task pair (PR #1151). The journal keeps
  metadata and digests. It omits submission text, anchors, evidence references and
  serialized peer input. Replay requires the same approved fixtures and current grants.
  Ordinary batches send no peer input. These tests establish no live worker isolation.
- 2026-12-23: #1149, the two timeout tests select ordinary shell execution explicitly
  after the verification flag was added (PR #1150). Their deadlines and assertions are unchanged.
- 2026-12-23: #1143, `hrn batch verify` checks selected commits together in a disposable
  worktree before landing (PR #1145). A pass covers the recorded inputs and candidate tree.
  Rechecking requires a matching receipt and runs the check again. The preview leaves the
  destination alone. The landed revision still needs its own checks.
- 2026-12-23: #1139, the internal batch snapshot records the destination and selected task tips
  in spec order under the merge lock (PR #1140). Callers compare snapshots with `Equal` to detect
  changed inputs. The snapshot alone says nothing about whether the changes work together.
- 2026-12-22: #1135, `hrn update --restart-mcp` waits for the running calls of a shared server (PR #1137).
  It asks the same server again every 2 seconds instead of queueing the stop there, so a server that is
  replaced meanwhile is left alone. A live parent process counts as a supervisor and gets 90 seconds to
  start the server again; hrn starts it itself only after that, or at once when the parent is gone, since
  two servers on one port are worse than a wait.
- 2026-12-22: #1134, `hrn update` never replaces a newer build with the newest release (PR #1136). It
  compared only whether two builds are the same. The module version (`v0.4.1-0...`) or hrn's own number
  decides which is newer; going back needs a named source or `--rollback`.
- 2026-12-22: #1124, `hrn version` and `hrn backends` name a newer release, and `hrn update --restart-mcp`
  restarts an idle shared MCP server (PR #1130). The server decides whether it is idle (`POST /stop`),
  since only it sees an api run, which starts no process. Without a supervisor the update starts the
  server itself after 30 seconds rather than leave it stopped. Only servers of the account running the
  update are restarted, because their arguments decide what starts. The notice asks nothing outside a real
  terminal, and nothing when it cannot record that it asked.
- 2026-12-22: #845, `FuzzSummarize` no longer calls a correct trace count invented (PR #1129). The
  summary was right and its test judge wrong: it looked in the original for the line above
  `[... N more trace lines]`, which can be a `[repeated N times]` line the summary wrote. It now looks
  for the end of a run of the folded line, of the length the fold states. Test code only. The judge
  still matches lines by their text, so another run of the same line and length can carry a wrong
  count; `valid`, which hrn uses, builds the log summary again and compares.
- 2026-12-22: #1054, the `fix-test` check runs on `pull_request` (PR #1126). GitHub blocks
  `pull_request_target` on public repositories by default since 2026-12-02, so every run since
  2026-12-04 ended before a job started. The job checks out main, so the checker still does not come
  from the pull request, but the workflow file now does: an edit to it needs a reviewer's eye. The
  alternative, an Actions policy that allows the old event, would opt out of GitHub's protection for a
  check that needs only read access. The checker, run over the 71 pull requests merged from 2026-12-02
  on, fails none. Creating the `no-repro` label is still a maintainer's step.
- 2026-12-22: #1118, `hrn backends reset` and the watch page's save got the rule of #1112 (PR #1122):
  a read error refuses and changes nothing, and a file that reads but does not load has its text
  kept as `backends.unreadable.json`. `reset` used to delete the file on any failed load. The watch
  page already kept the text, but after a read error that passed it saved over a valid file and
  answered 204. `reset` shares the helpers of `set`; the watch page has its own check. That settles
  what the #1112 entry left open.
- 2026-12-22: #1112, `hrn backends set` no longer ignores a failed load of the saved preferences
  (PR #1120). It used to save without the work map and plugin settings and report success. A read
  error now refuses, since the file may hold valid settings and the error may pass; a file that
  reads but does not load is still replaced, as an existing test asks, with its text kept as
  `backends.unreadable.json`, the name the watch page uses. The notice comes after the save, so a
  refused save does not claim it. `hrn backends reset` still deletes a file that does not load
  (#1118).
- 2026-12-22: #1106, a load during a save of the backend preferences waits for the file instead of
  returning the defaults (PR #1113). On Windows the name is briefly absent inside the rename, and so
  is the temporary file, so a reader cannot see a save from that; plain, `os.Root` and POSIX renames
  all show it. So a save keeps an empty `.backends-saving-*` marker around its rename, and a read
  that finds the file missing beside a marker under 15 seconds old looks again every 10 ms for up to
  2 seconds. With no marker it reads once more and answers: `hrn backends reset` deletes the file on
  purpose. On one PC held to two cores, 57 of about 850,000 loads returned the defaults before and
  none of about 1,350,000 after; it was never seen on an idle PC. Whether the file system or a
  scanner causes the gap is not known. Seen on the way: `hrn backends set` ignores a failed load
  (#1112).
- 2026-12-21: #1111, a gated batch whose plan or best-of-k step the gate would always refuse is
  refused when the spec loads (PR #1114). The plan stage forces `auto` and the proposal step
  `readonly`, and a gated claude or codex runs only in `yolo`, so such a batch failed partway. The
  last name in `retry` makes the proposals, so that is the one checked, after disabled backends are
  dropped; a routed task is checked once it has a backend. A proposal on another backend
  no longer gets the task's model and effort, or ending `retry` with `api` would not have worked.
- 2026-12-21: #1104, a gated claude or codex batch task in another mode than `yolo` ends after one
  attempt (PR #1109). The mode check moved from the gate routes into `gateRefuses`, beside the skills
  check of #1097, and counts as a start refusal. Before, a batch in its default `auto` mode made four
  attempts over 38 seconds. A missing or older gate is still a plain error, which a batch retries.
- 2026-12-21: #1094, the save of the backend preferences spaces out its rename retries (PR #1107).
  The issue left a choice between asking less of `TestLoadsDuringSavesDoNotFail` and making the save
  sturdier; the change takes the second. A probe showed the writers refuse each other and a fixed 25
  ms wait keeps them in step; a wait that only grows was worse (2 of 1,600 saves failed on an idle
  PC). So the rename waits a random time within a step doubling from 10 ms to 200 ms, 3 seconds in
  all. The read keeps its fixed half second: the watch page reads the file eight times, and the
  longer wait there would take about 24 of its 30 seconds on a file that cannot be read. The
  runner's own failure (37 of 40 saves) was not reproduced. Seen on the way: a read can report the
  file missing while a save replaces it (#1106).
- 2026-12-21: #1097, a gated claude run is refused with skills on (PR #1103). This settles what #1015
  left open: Claude Code 2.1.351 runs the commands embedded in a skill or command file while it builds
  the prompt, with no tool call, so the gate's hook does not fire and the stream shows nothing. A
  subagent that preloads a skill reaches it whatever the prompt; a `/name` prompt mostly does not,
  because hrn puts its commit rules first. Refused rather than routed, since there is no hook for those
  commands. With `--disable-slash-commands` neither route ran them, so the default is not affected.
- 2026-12-21: #1085, `hrn plugin install` waits out a brief hold on the staged folder on
  Windows (PR #1101). The install's last step renamed `.staging-*` to the plugin's folder
  once, and Windows refuses a folder rename while any program has a file inside it open, also
  with full sharing. A probe outside hrn showed where the hold comes from: a new executable
  written, run to its exit and its folder renamed at once was refused 12 times in 9,600 with
  32 such loops running, each time for 10 to 50 ms, while a running program inside did not
  block the rename, a just-written record file never did (0 in 84,000), and the just-run file
  itself could always be renamed (0 in 19,200). So only the first install's folder rename is
  retried: while Windows reports it held, with a pause growing from 10 to 200 ms, for two
  seconds at most, the shape of the batch result's rename. Other errors and other systems get
  one try as before. Which program holds the file was not traced.
- 2026-12-21: #996, `hrn plugin install` sends `GITHUB_TOKEN` to the release API when it is set
  (PR #1100), and CI's pinned plugin step passes the workflow's own token. The step had failed
  two pull requests with GitHub's anonymous limit, which is counted per address and shared by
  hosted runners; the entry for the pinned plugin had left token support for this case. As in
  `hrn update` the token goes to the API request only, never to the downloads, and a started
  plugin does not receive it: the guard's environment withholds it, now pinned by a test.
  An expired token in the environment fails the install with 401 where an anonymous request
  would have worked.
- 2026-12-21: #1015, `command_gate` on an exec task (PR #1096). `hello` lists it per mode in
  `command_gate_modes`, apart from `options`, which cannot depend on the mode; a missing list means
  the backend cannot gate, as with an older hrn. The gate's handshake also runs before `accepted`,
  so a missing or older gate is `unavailable` and leaves no record. `command_gate` with
  `skills: true` is refused, because whether commands embedded in a skill reach the gate's hook is
  not known. claude and codex still detect a command that skipped the gate rather than prevent it,
  and `$HRN_HOME/mcp.json` still loads on a gated task; the protocol document says both.
- 2026-12-21: #1091, Windows CI deals its packages over three runners (PR #1092). One runner ran
  every package in about 24 minutes against 2 on Linux, and `go test` reports only when every
  package has ended, so a failure after 5 seconds still cost 25 minutes. The `test` matrix now
  has Linux with every package and Windows with `internal/batch`, `scripts` and `rest`;
  `scripts/test-parts.sh` names each part's packages, and `rest` is whatever has no runner of
  its own, so a new package lands there unnamed. The ruleset requires a check named
  `test (windows-latest)`: a job `test-windows` carries that name and passes only when every
  runner of `test` passed, the Linux one too, since `needs` gives one result for a matrix.
  `scripts/test-parts_test.sh` fails when the parts do not cover `go list ./...` exactly once
  or the workflow drifts from them. Both required checks reported after about 14 minutes, not
  23; the three Windows logs named the same 52 packages as the Linux log, none twice; with one
  part broken on Windows only, the required check failed. CI and scripts only.
- 2026-12-21: #1080, three `batch` limit tests no longer race the real clock (PR #1090). They
  set a usage limit that reset 1 or 50 seconds after the test began and needed the batch to
  reach its limit check inside that time; the batch starts git first, and on a loaded machine
  the limit had expired, so the code rightly saw none. The resets are now 40 minutes and an
  hour off. The two retrieval tests compared the length of the wait, which shrinks with every
  second the batch took to ask; they now compare the moment the wait would end with the reset
  plus `followup.WaitMargin`, which does not move. With 48 copies of the test binary at once
  the old tests failed 21 of 432 runs, and with 128 copies 512 of 1,024 subtests; the new ones
  none. With the code broken on purpose four ways (a limited attempt started, no wait, a short
  wait, no margin) they still fail. Tests only.
- 2026-12-21: #1077, the best-of-k slot-bound test holds a candidate until a second one arrives
  (PR #1093). `TestBestOfKRespectsSlotBound` counts the candidates inside its stub backend at
  once, and the stub held each for a fixed 3 seconds. Slots of one repository are prepared one
  after another, so candidates arrive one preparation apart; once that takes over 3 seconds
  they never overlap and the peak is 1. The stub now keeps the first candidate until a second
  is there, behind a five-minute bound that only ends a run where none comes, and then holds
  for the same 3 seconds so candidates still pile up to the slot bound. With 80 copies of the
  test binary at once the old test failed 80 of 80 runs, its candidates 4 to 12 seconds apart,
  and the new one none; run alone it still reaches the bound of 5. With either of its two
  releases broken on purpose, the gate's own test for it fails. Tests only.
- 2026-12-20: #1074, a whole-package run of the `batch` tests is dealt over up to four test
  processes (PR #1086). The package starts about a hundred git processes per test, so its time
  follows the cost of starting a process: 1 ms on a quiet Windows machine, 0.1 to 1 second on a
  loaded one, where the package no longer fitted the 40-minute limit. `TestMain` lists the tests,
  deals them into shares and runs each share in its own copy of the test binary;
  `HRN_TEST_SHARDS` sets the count, and a run with `-run`, `-skip`, coverage or a cacheable
  result is never split. On a quiet machine the package took 764 seconds in one process, 333 to
  400 in four and 211 in eight; the default stays at four, the CPU count of the CI runners.
  Nothing asserted changed, and the guard still scans before every git command.
  `scripts/check.sh` now prints a failing step's `FAIL` and `panic:` lines before its tail, which
  an early package's failure had scrolled out of. The split does not rescue a saturated machine,
  where process starts are refused; the tests that fail there on wall-clock bounds are #819,
  #1077 and #1080. Tests and the check script only.
- 2026-12-20: #1082, the two public access tests time a static file, not the home page
  (PR #1087). Both timed a request for `/`, and the home page looks every backend up on `PATH`
  for each request; under load those lookups outlasted the 2- and 5-second waits, though the
  access check had long finished. The tests now request `/static/watch.css`, which passes the
  same guard, and the two waits share a 20-second bound that only ends a hang. With 24 copies of
  the test binary at once the old tests failed 104 of 240 runs and the new ones none; with only
  the page changed and the old waits kept they also failed none. With the access code broken on
  purpose each test still fails. Tests only.
- 2026-12-20: #1078, the `hrnmcp` and `eval` tests read codex's quota from their temporary home
  (PR #1083). With `CODEX_HOME` unset the quota check read the sessions under the user's home,
  so seven `hrnmcp` tests failed on a machine whose real plan had under 10% of a window left: the
  run moved to the partner before the scripted backend was called. `TestMain` now sets the
  variable in both packages, as `batch`, `followup`, `watch` and `cmd/hrn` did, with a guard test
  each. No eval test read a real home yet; its pinned runs reach the same check. A probe in the
  quota reader found no other package's tests reading one. Tests only.
- 2026-12-20: #1075, the orphan speech test no longer races its helper (PR #1079). It lowered the
  speech timeout to 2 seconds, which under load killed the helper before the grandchild existed;
  the cleanup then timed out waiting for it. The test keeps the default timeout, since `WaitDelay`
  releases the answer, not the timeout. The helper leaves a marker once the grandchild has
  started, and the 10-second bound counts from that marker, capped by the request's own time.
  With 24 copies of the test binary at once the old test failed 23 of 120 runs and the new one
  none; with `WaitDelay` removed it still fails. Test only.
- 2026-12-19: #1066, the 502 speech test lowers the timeout for its `slow` mode only (PR #1073).
  At 500 ms the helper could be killed before it counted its start, so the other three modes,
  which end on their own, keep the default and count two starts. `slow` checks instead that each
  answer took at least the timeout, which a cached error would not; it no longer proves that the
  program started. Test only.
- 2026-12-19: #1014, release notes come from CHANGELOG.md (PR #1072). The release workflow
  publishes the tag's section through `scripts/release-notes` instead of generated notes, with
  repository links pinned to the tag so they keep pointing at the released files. A link it
  cannot pin safely (a footnote, a reference defined outside the section, an image by reference,
  a definition split over lines or not at a line start, an HTML link) fails the run instead of
  being published unpinned; a tag that is not `vX.Y.Z`, such as a pre-release, fails too. CI
  and `/check` run it on every change, so a broken section shows before a tag.
- 2026-12-18: #1063, a codex file edit counts as a success only with status `completed` (PR
  #1067), the rule #1022 set for shell commands and gate calls. A patch its turn cut off comes back
  `in_progress`, which hrn now says. Read from codex 0.167's source, not seen live.
- 2026-12-18: #1062, Go 1.27.5 for hrn, the server and its image (PR #1064). The scheduled scan
  failed on go1.26.11's `net/http`; 1.27.5 is the current stable release and carries the fixes.
  `contracts` keeps `go 1.26.10`, since its go line becomes the minimum of every module that
  imports it. Go's new `x509sslcertoverrideplatform=1` default is kept and documented.
- 2026-12-18: #1022, codex results that are not a success are errors (PRs #1058, #1060). A shell
  command counts as a success only with status `completed` and exit code 0. A gate call counts as
  a success only with status `completed`: codex's stream leaves out MCP's `isError` but marks a
  refused call `failed`, and a call its turn cut off comes back `in_progress` with no result,
  which hrn now says. The cut-off case is read from codex 0.167's source, not seen live.
- 2026-12-13 · #1051, verify an offline Go source pack (PR #1053).
  [`hrn retrieval pack`](docs/retrieval-pack.md) runs a pinned local `adamap` on a snapshot
  supplied by a trusted host. A synthetic round trip with both binaries returned the expected
  source line and matching digests. The host still checks access and freshness. Agent backend
  delivery (#114) and run evidence for measuring savings (#115) remain open under #112.
- 2026-12-12: #1049, `hrn exec` follows the local api opt-in (PR #1050). #783 left `exec` and
  `feed` out; a plain exec start now shares `followup.ConfigureAPI` with `hrn run`, because with a
  key set it could bill per token where `hrn run` refused. The refusal is `unavailable`, not
  `bad_request`: the environment is at fault, not the request. `exec --worker` and `feed` keep
  their loopback `ANTHROPIC_BASE_URL` rule.
- 2026-12-12: #1017, a limit that names a model is remembered for that model only (PR #1046).
  `limits.json` keys it as `backend[@account]#model`; a limit hit by a run that named no model
  also holds back unnamed runs. A word before "limit" counts as a model only when capitalised and
  not a plan word, so an unknown wording errs towards a model limit rather than blocking the whole
  backend. Old `limits.json` files load as plan-wide entries.
- 2026-12-12: #1034, pinned work waits for its own backend's reset (PR #1045). `PickKeeping`
  keeps a pinned backend at a remembered limit instead of picking the partner, so continuations,
  carry-ons and batch tasks wait under `wait_limit` or stop naming the pin. A `no_switch` batch
  task keeps its old flow (its next retry entry), and the continuation wait shares one budget with
  the carry-on wait after it.
- 2026-12-12: #1040, `hrn mcp --http` keeps a session alive while a call runs on it (PR #1044).
  The idle sweep skips busy sessions, and at the session cap the oldest idle session is evicted
  before a busy one; the oldest busy one goes only when every session is busy.
- 2026-12-11: #1041, a local Agent2Agent subset as `hrn a2a` (PR #1042): a fixture, one run's
  status over loopback and a one-turn read-only text review by Claude, locally or over SSH. Starting
  real runs through A2A on a named backend is left out: it would turn a read-only channel into
  remote code execution behind one shared token, so it waits for a maintainer's decision.
- 2026-12-11: #1019, a new run with retrieval on stays on its own limited backend (PR #1036). Its
  knowledge version is bound to its backend and model, so at a remembered limit it waits for that
  backend's reset under `wait_limit` and is otherwise refused before it starts (CLI exit 2, an MCP
  error result), naming the pin, a longer wait and `--no-switch`. Starting it on the limited
  backend instead was tried and dropped in review: after the limit, the carry-on step refuses the
  partner as intended, so the run would end on an error about a switch nobody asked for.
  `--no-switch` is the way past a limit remembered too broadly (#1017). Project-server runs go
  through `hrn exec --worker`, which never switches by limits. Batches already refused the move.
  Continuations, carry-ons and batch tasks still do not wait for their own reset while the
  partner is ready: #1034.
- 2026-12-11: #1030, a relative `dir` in `hrn mcp`'s `run` (PR #1031). `run` and `batch` share
  one rule: a relative `dir` is under `--dir`, never the folder a shared server process happened to
  start in. On Windows `\repo` takes the `--dir` drive and `C:repo` is refused, since both would
  otherwise read process state. The project-profile server passes its validated absolute `--dir`,
  so a relative profile `workspace` is not resolved a second time.
- 2026-12-10: #1023, `hrn mcp --http` (PR #1025). One loopback server for every session, so a
  machine with many sessions open runs one hrn instead of one each. It speaks the 2025-06-18
  Streamable HTTP revision: clients that first try the stateless 2026-07-28 one get a 400 and fall
  back to `initialize`. A bearer token from a file on every request, loopback `Host` and `Origin`
  only, no `--allow-dangerous-runs`. A call without `dir` runs in the server's `--dir`, and runs
  inherit the server's environment, not the calling session's. Each stream's keep-alive goroutine
  is joined before its handler returns, so nothing writes to a finished response.
- 2026-12-10: #1024, a plan stage on batch tasks (PR #1026). One backend plans and writes the
  tests, another implements, so a strong backend can do the thinking and a cheaper or local one
  the typing. The planner runs in `auto` mode with the task's `hide` globs, writes the ignored
  `.hrn/plan.md` and its tests, and is committed as `<id>: plan`; that commit is the base for
  every attempt and fresh retry, and the files it changed are locked by exact path (changed,
  deleted or recreated all fail the protect gate). Planner changes to the task's `protect` globs
  are recorded under `protected` and never fail the plan. `retry_k` of 2 or more is refused with
  a plan, since best-of-k would race several implementers on one plan. A failed plan's leftovers
  are kept as `<id>: plan (failed)`, except when the hidden files could not be put back, where the
  tree is kept as it is, as attempts keep theirs. Tests use fake backends; a real planner run was
  tried once by hand.
- 2026-12-07: #1016, runs move off a plan under 10% left (PR #1018). The figure is the 10% the
  Backends card already shows as low, raised from 5%, which one run could spend. A maintainer
  decided that a run whose backend is named (`-b`, the MCP `backend` field) moves too instead of
  warning, since agent-started runs always name one; the named model is dropped on the move.
  Runs that stay put: `--no-switch`, backends with named accounts (their own
  `account_reserve_percent`), and runs with retrieval on, since a knowledge version is bound to
  its backend and model (the project server's runs among them). A `no_switch` batch attempt,
  every eval cell among them, is not started under 10%: the cell counts as did not start, has no
  cost, is retried by `rerun_unstarted` and is left out of setup comparisons. `wait_limit` does
  not wait for a low window, only for remembered limits. Found on the way: #1017 (a one-model
  limit blocks the whole claude backend) and #1019 (a retrieval-pinned run at a remembered limit
  moves and fails).
- 2026-11-24: #883, a version on run records and on the listed `--json` outputs (PR #1004),
  contracts C5 and C6 of #878. Run records carry `record_version` 1, read leniently: no load
  refuses an old or newer record. `show`, `show --usage`, `flow`, `batch`, `batch show`, `eval
  diff`, `report`, `ws list`, `ws issues` and `retrieval fixture|compare` print `version` first,
  each from one emitter in `cmd/hrn/jsonversions.go` that its golden test also calls; object
  outputs keep their keys through an envelope embedding the existing type, so `batch.Result` (the
  batch record on disk) is unchanged. Deviation: the bare arrays of `ws list`, `ws issues` and
  `show --usage` became objects (`workspaces`, `issues`, `turns`), as `runs --json` had, a breaking
  change taken before the first release. Not versioned, and listed as such in
  `docs/json-outputs.md`: `run --json` (an event stream), `eval` and `eval setup`, the plugin
  commands (their `version` is the plugin's), `knowledge propose` and `retrieval samples`; the MCP
  server's tools keep their own shapes. Next: #884.
- 2026-11-24: #1001, `hrn exec` accepts `skills` (PR #1003). A supervisor that measures a
  repository skill with `hrn eval setup` (spec `"skills": true`) can now run its delegated claude
  tasks the same way. Only claude lists the option, since it is the backend whose lean runs can
  keep skills. Codex, the api backend and worker mode refuse the key as `unsupported` whenever it
  is present, even as `false`, because presence is what a caller asked for. A continuation, a
  fresh hand-over and a routed start take the new task's value and inherit nothing.
- 2026-11-24: #998, `hrn knowledge propose -json` (PR #999). The summary is a contract for a
  caller that retries by run: every run ID appears in exactly one of `reviewed`, `skipped`
  (final: failed or timed out, another repository or purpose, before `-since`, its own review,
  no such run), `deferred` (not judged this time: over `-limit`, incomplete, a batch task still
  running, a record not written yet) or `failed` (its review call failed). Exit 3 means `failed`
  is non-empty, and a draft from the other runs may still be written. Explicit `-run` IDs with
  nothing eligible exit 0 with the JSON, so a caller does not retry them forever.
- 2026-11-24: #975, hrn bot stats --json folds new runs into the ledger (PR #988). This revises
  the 2026-10-31 decision (#728; PR #730) that the JSON form is read-only with no ledger rebuild:
  its readers poll it, so its XP went stale while runs finished. A maintainer chose to fold in the
  JSON form. It loads the records once, folds new ones (`game.Fold`) and reads familiarity beside
  the fold; it still picks no exercise, makes no gh or network call, and skips the practice
  rebuild, which stays with the text form. It may write `events.jsonl`, `merged-scripts.json` and
  `familiarity-cache.json`; a fold error ends it with no JSON. On about 4,800 runs a call takes
  about 4 s, a second under the desktop app's 5 s timeout; an incremental fold would cut that and
  is not built. A Windows CI flake in `hrn feed` seen on the way is #991.
- 2026-11-24: #977, knowledge proposals from runs that ended well (PR #994). `hrn knowledge
  propose -request base.json -b claude|codex` reviews named runs, or an exact repository's recent
  runs, with one read-only plan-backend review per run, and writes a draft import of the active
  entries plus grounded new ones citing their run. Deviation from the issue: the draft keeps
  `origin`, `reviewed_by` and `review_evidence` empty, because the server already refuses
  model-generated imports; a maintainer reads and signs it before `hrn knowledge import`, and only
  `admit` activates it. Automatic import would need a server change and a maintainer's decision.
  A run counts only when it ended `ok`; a batch run also needs its task `pass`, no attempt error,
  every gate passed, and, for a retry candidate, the win. Each new entry keeps only identifiers
  found verbatim in the run's record values, and entries naming another run are dropped. The
  client copies the server's import deny list (the server is its own module); the server still
  decides. A CI flake in `internal/egress` seen on the way is #995.
- 2026-11-23: #882, the first plugin in its own repository (PR #989), the third code slice of
  #878. The synthesizer from draft PR #572 moved to the public repository
  `cristiangirlea/hrn-search` as the plugin `hrn-search` with the capability `search`, released
  as `v0.1.0`; #572 was closed. Two defects of the draft were fixed on the way: the subtraction
  overflow check was inverted, so no expression with `-` could be found, and the validation
  examples steered the choice instead of being held out (the search now sees only training
  examples, and validation can reject its answer). `scripts/plugin-pin.sh` runs in CI on Linux and
  Windows and in the check skill: it builds hrn, installs the pinned release by its short name
  through the `plugins` settings, calls it, and checks the verdict and the run record. The pin
  covers the bytes as well as the tag: each platform's SHA-256 is checked against the release's
  `SHA256SUMS` before hrn installs (install starts the plugin) and against the installed
  executable after. Left for a maintainer: immutable releases on `hrn-search`, an expected-hash
  option for `hrn plugin install` (would close the gap between the two downloads), and token
  support if GitHub's anonymous limit makes the step flaky. Next: #883.
- 2026-11-23: #982, plugin protocol v2 with a channel kind (PR #986). v2 keeps all of v1 and
  adds `kind: channel` for long-lived plugins that send `inbound` messages on their own; the host
  answers `ack` once it has stored one, sends `deliver` (text, reply, up to 8 buttons) and reads
  `delivered`, `delivery_failed` (codes `rate_limited` and `unauthorised`, v2 only) and `status`.
  The delivery guarantee: a plugin advances its service position only after an ack and resends
  every un-acked inbound after a restart; the host stores before acking and drops duplicates by
  channel and inbound id; an unanswered deliver after an exit has an unknown outcome and may be
  resent with the same id. Short untrusted strings refuse control characters; message text keeps
  LF, CR and TAB. A reference echo channel in `contracts/pluginproto` tests a restart with acks
  out of order. hrn's own host stays on v1 and refuses a channel plugin, naming a channel host;
  the first channel host is Ada (cristiangirlea/adanext-ada), which imports `contracts`.
- 2026-11-21: #881, the plugin host (PR #983), the second code slice of #878, built as the
  feature branch `plugin-host` in three pieces: the host library `internal/plugin` (PR #965),
  `hrn plugin list|info|call` with run records (PR #972) and `hrn plugin install` (PR #976).
  Discovery looks in `$HRN_HOME/plugins/<name>/` first, then in absolute `PATH` directories; the
  child gets the filtered and guarded environment, no `HRN_` variable, its own process tree, and
  is refused before any call when the handshake fails. A call is a run record with backend
  `plugin` and a `plugin` block (name, version, protocol, capability, sha256, input up to 256
  KiB, reported evidence apart from verified); it cannot be continued. Decision (a) of #878, on
  a maintainer's word: the install source is explicit (`owner/repo[@tag]`, no implicit
  registry), with a lockable `plugins` block in the backend preferences and organisation file
  for short names, an allow list and an off switch; a download must pass `SHA256SUMS` and a
  handshake naming the requested plugin before it becomes discoverable. `hrn backends reset`
  keeps the plugin settings. The settings govern installation only: a plugin on `PATH` still
  runs, and the egress proxy does not apply to plugin children. The review of the whole branch
  found plugin calls earning game XP (every call records a deadline); the game now leaves them
  out. Next: #882, the first plugin in its own repository.
- 2026-11-20: #880, the plugin protocol v1 and the contracts module (PR #958), the first code
  slice of #878. `docs/plugins.md` is the contract: JSON lines, the host speaks first (`hello`,
  then the plugin's `ready` with the version it chose), one call in flight per process,
  `timeout_ms` as an integer, opaque `input` and `output`, evidence a plugin reports but does not
  certify. `contracts/` is a nested standard-library module anyone can import;
  `internal/pluginproto` is the root's byte-identical copy under an identity test, so the root
  keeps no `require` (decision (b) of #878 as the spec recommends). The review found the page and
  the parser apart in five places, fixed before the push: a repeated key is refused in every
  object the protocol reads, `null` means absent for every optional field, and
  `hello.limits.max_line` must equal 4194304. No fuzz target: the CI rule needs each one invoked
  by path, which a nested module cannot be, so the parsers have one named case per rule. Checked
  after the merge: another module fetches `contracts` alone at the merge commit and uses it; its
  `go` line raises the importer's to 1.26.10, a choice left open. hrn starts no plugin yet (#881).
- 2026-11-20: routing starts a run on the partner when a backend's plan quota is nearly spent
  (#952, PR #955). Before a run starts, a known 5h or weekly window under 5% left moves it to the
  partner, as a remembered limit does, and the info event names the window. An unknown, stale or
  implausible window (a reset further off than 6h or 8 days) never moves a run; a partner that is
  not ready or is low too keeps it in place; backends with accounts keep `account_reserve_percent`.
  A named `-b` or MCP `backend` stays with a warning, since the plan still answers until the limit
  and the figure is the last one reported; a remembered limit still moves it. Retrieval-pinned
  continuations and retrieval batches stay too. Limits: not tried against a real quota, and a
  figure reported hours ago counts while its reset is ahead.
- 2026-11-19: `hrn update` follows a redirected download only to the release's own hosts (#947,
  PR #948). Each hop passes the rule that judges the first address, at most five redirects, and
  the caller's own redirect check still runs. Found while reviewing the install scripts.
- 2026-11-19: install scripts fetch, check and install a release binary without a Go toolchain
  (#944, PR #946). `scripts/install.sh` and `scripts/install.ps1` read the newest release or a
  pinned tag, take the asset `.github/release.sh` names for the machine, refuse a digest that
  `SHA256SUMS` does not confirm, and follow redirects themselves with every target checked.
  `scripts/verify.sh` now covers a top-level `.ps1`. Limits: no release exists yet, so nothing was
  installed from the real endpoint, and tagging one is a maintainer's step; the sums file comes
  from the same release, so it catches a swapped download and not a tampered release.
- 2026-11-19: organisation and user layers for backend preferences (#938, PR #943). An
  organisation file on the system volume (`/etc/hrn/backends.json`, or `ProgramData\hrn` on
  Windows) sets preferences and can lock six groups; the merge runs where preferences are
  resolved, so nothing written earlier or later widens a lock. Deviations from the first plan:
  the project layer was split off (#941), since preferences are resolved by home directory in
  about thirty places with no workspace; the Windows path comes from the system directory call,
  because the folder lookup followed the environment in a fresh process; and the file must be
  owned by an administrator account, a regular file with one name, checked on the handle it is
  read from. A file of unknown origin stops runs instead of counting as no policy: a maintainer's
  choice to confirm.
- 2026-11-19: the control chart mounts a metrics token and admits a collector (#940, PR #942).
  `secrets.metricsName` and `metrics.scrapeFrom`; the default render is pinned.
- 2026-11-19: named accounts per CLI backend, used in order while the low ones are spared (#931,
  PR #934). An account is a name and that CLI's own config home. A new run takes the first
  account not at a remembered limit and not under `account_reserve_percent` in any known quota
  window; limits are kept per account; a continued session stays on its account. The path is
  never printed: the review found it in the watch action audit, which now stores names. Batch
  tasks use the automatic choice. Known limits: the watch card shows backend-level quota only,
  and `hrn exec` and `hrn feed` do not remember limits.
- 2026-11-19: the bearer token test in `internal/update` names its error (#933, PR #939). It
  failed once under load with no request recorded; the cause is unconfirmed and the issue stays
  open. Test only.
- 2026-11-19: a metrics endpoint for the control service (#932, PR #937). `GET /metrics` in the
  text exposition format, standard library only; every label value is from a fixed set, so no
  series names a tenant or a request path. The database read is shared by concurrent scrapes and
  runs on its own bounded context.
- 2026-11-19: the project worker chart can name a runtime class and require one (#935, PR #936).
  The chart cannot check that a runtime class isolates anything, and the development worker is
  still not an isolation boundary; the guide says so.
- 2026-11-19: OpenID Connect sign-in for the control service's operator and tenant routes (#927,
  PR #929). Signed tokens are verified with the standard library (`RS256` and `ES256` only, keys
  from the issuer's published set, never from the token); static tokens stay for machines and
  are the only credential on worker and scaler routes; job events carry who acted. The token's
  type is not checked beyond issuer, audience and claims: use an audience issued only for this
  service.
- 2026-11-19: the provider the claude CLI runs on is declared in `backends.json` (#923, PR #928).
  `plan`, `bedrock`, `vertex`, `foundry` or `gateway`; hrn sets the switch and passes the
  target's non-secret settings. A gateway runs only when the CLI's first line confirms a key
  helper, so the plan login on disk is not sent to it. The guard is unchanged, so a guarded
  bedrock or foundry worker on a workstation signs in only through an instance or managed role;
  whether a declared target may read the provider's profile settings is open (#930).
- 2026-11-18: tenant spending budgets in the control service (#925, PR #926). A budget is a total
  an operator raises, not a period. A job counts its reservation until it ends, then its known
  spend, clamped to the reservation since the worker reports it. Admission locks the tenant row
  in the transaction that inserts the job. Migration 007 upgrades a database that holds jobs.
- 2026-11-18: the billing policy is a setting (#922, PR #924). `billing: "metered"` lets a
  backend billed per token stand in at a usage limit; `billing_max_cost_usd` caps `api` runs,
  and without it `api` is not an automatic partner. The default `plan` policy is unchanged. The
  ceiling is an estimate checked between turns, and hrn cannot cap what an agent CLI spends.
- 2026-11-16: a `hide` list keeps named files out of a task's worktree while its agent runs (#917,
  PR #918). `protect` caught an agent that changed the files its gates rely on; nothing stopped it
  reading them, and in hrn-evals 5 to 8 of twenty first attempts opened a hidden check file. Same
  globs as `protect`, on the spec or a task; evals carry it. The matching regular files tracked at
  the base are read (64 MiB at most, all before any is removed), removed, and written back when the
  run ends, before the `protect` check and the gates; the attempt records a `hidden` count.
  Deviation from the issue: the files go back from the bytes taken out, through a handle opened on
  the worktree before the agent ran, not from the base with git. The review showed a restore
  through git follows what the agent wrote into the worktree (attributes, sparse patterns) and a
  path it swapped for a link. A failure to hide or to restore stops the task with an error that
  starts `hide:` and keeps its worktree; nothing is committed, gated or retried. Known limit: the
  files stay in git's object store, so an agent that may run git can read them with `git show`.
- 2026-11-16: a routing row may carry fallback rows, and a batch attempt on another backend uses
  them (#908, PR #915). A retry on another backend, or a plan-limit switch, used to run that
  backend's default model, since the table held one row per purpose: in three routed batches of
  twenty tasks the eight retries cost $2.01, $0.42 and $0.41 against $0.79 to $0.90 for the twenty
  first attempts. `fallbacks` is additive in `route.json`, one entry per other backend; the attempt
  records `routed_by` with `fallback`, and `hrn report --by routed` appends ` (fallback)`. Only a
  routed first attempt gets one: a task that named its backend, model or effort is never routed
  later either. `hrn route set --fallback -b NAME` adds, replaces or (with neither model nor
  effort) removes an entry; `from-eval` writes each other backend's cheapest qualifying variant,
  the rule the first choice uses, where the issue had left cheapest or strongest open. A variant
  that named only its backend is kept as a backend-only fallback, after the review found it was
  dropped. Batch attempts only: `hrn run` and the MCP run tool still drop the routed choice on a
  limit switch.
- 2026-11-13: with `--gate` and `--shape-tools`, claude's Bash and PowerShell commands are shaped
  by the gate's hook (#435 slice 6, PR #913), the last slice of #435. hrn passes the hook the run's
  `originals` directory, the runs directory as the root the caps count over, hrn's caps and its
  30,000-byte threshold; the gate writes the same `<handle>.txt` files hrn does, and its summary
  ends with `adanext-exec original <handle> --range a-b`, which the gate passes through unshaped.
  api and codex keep shaping the gate's output with hrn's own summarizer, so the summarizer has two
  copies, since harness calls the gate's binary and never imports it. hrn asks the hook once with
  the shaping flags before claude starts, so a gate that cannot shape ends the run there; a run
  with no record directory or a cap of 0 is not shaped. A continuation that forks a session now
  carries its run's originals, as resuming an api conversation did. Live check on Windows: a
  160 KB test log reached the model as a 252-byte summary naming the failing test, and the
  original read back through the gate. Not checked: Linux or macOS. Left on #435: the shaping
  eval, which needs a maintainer's yes.
- 2026-11-11: git reads recorded branches, commits and bases only as revisions (#909, PR #910).
  In `internal/batch`, `followup`, `gc` and `ws`, every git call that takes a value from a
  record, a spec or a worktree ends option parsing before it and the revision list after it. One
  `branchRef` per package gives `refs/heads/<name>` or refuses an empty name or one starting with
  `-`, and a branch's existence is asked with `show-ref --verify`, so a tag or an expression never
  stands in for it. A batch merge takes the resolved commit; its message comes from `git
  fmt-merge-msg` with the author credit lines removed, through a temporary file (`git merge -F -`
  does not read stdin), and `GIT_REFLOG_ACTION` keeps the reflog's `merge <branch>`. `hrn ws take`
  refuses `HEAD` and `@{-1}` and reads a base starting with `-` as a revision. Not covered: the
  same kind of read in `internal/workmap`, `internal/runlog` and `internal/game`.
- 2026-11-11: with `--gate` (`command_gate`) on, a batch's gate commands run through adanext-exec
  (#435 slice 7, PR #907), under the gate's timeout set to the task's `gate_timeout`, its tree
  kill and its audit line, with the attempt's run id. Gates are operator commands, so their
  policy allows every built-in rule (`WriteGatePolicy(true)`) and hrn's check for the gate's
  approval flags is left out. The handshake runs once per task before the first attempt; a
  missing or older gate ends the task before any agent runs. The agent runs before the gates and
  could edit the policy, so hrn checks its SHA-256 before each gate command, as the codex gate
  server does. A refusal, a command the gate did not run, a gate that cannot start or a changed
  policy is an `infrastructure_error` with no retry; the record gains `gated: true`. Gate commands
  share `--agent hrn` and the run id with the agent's own commands in the audit; a separate label
  is a maintainer's call. Heavy-command slots are not used. Not checked: the real gate's tree kill
  and audit line for gate commands, Linux or macOS. Slice 6 stays open.
- 2026-11-10: `archtest` checks that every spawn site hides its console window on Windows (#893,
  PR #898). `TestEverySpawnSiteHidesItsConsoleWindow` parses the non-test Go files under `cmd/hrn`
  and `internal/` and accepts one shape only: `x := exec.Command(...)` as a statement, then
  `nowindow.Set(x)` later in the same list, with nothing in between that starts `x` and nothing
  after it that undoes the hidden window. Two sites are exempt, one function each: the browser the
  bot opens and the macOS process listing. The gate handshake that prompted the issue was fixed
  in PR #900. Limits: the check is syntactic, so an alias of the attributes taken after `Set`, or
  a local name that shadows `exec` or `nowindow`, is not seen; a new site written in another shape
  has to be reshaped or exempted.
- 2026-11-10: watch shows the gate's record (#435 slice 5, PR #905), display only. A run's header
  says `ungated` without `--gate` or when the run ended before any command reached the gate,
  else `through adanext-exec` with the key its audit lines carry (`run_id` on api and codex,
  claude's `session`); watch does not read the gate's audit directory. On gated api and codex
  runs each command result shows the decider (`gate`, `guard`, `hrn`), the decision, a refusal's
  rule, the exit or timeout, and a shaped size that the run's `originals` confirms, read from the
  lines hrn appends, so it shows what hrn reported to the model. A refusal by hrn's guard and by
  the gate's check read the same (`guard`). Not shown, since no record holds it: claude's
  per-command answers (a record field, a maintainer's call), the gate's wait, the rule of an
  allow. Not checked against a real gate, codex stream or claude session. Slices 6 and 7 stay open.
- 2026-11-10: `--gate` reaches the codex backend through a gate-backed MCP tool (#435 slice 4,
  PR #903). hrn turns codex's command tools off and serves `run_command` from `hrn gate-tools`,
  in `yolo` only. `code_mode_host` stays on: on codex-cli 0.167 MCP tools are reached only
  through `functions.exec`, and a live probe found no file or process access in its scripts.
  codex's file tools can write the run's policy, so the server keeps hrn's guard and checks the
  policy's SHA-256 before each command. A `command_execution` item or an item type hrn does not
  know stops the run. Variable names with `(` are left out of `env_vars` for the `codex.cmd`
  shim, and a configured `hrn_gate` server refuses the run. The live claude run with `--policy`
  that slice 2 left unchecked passed (2026-11-09). Not checked: codex subagents' items, other
  codex versions, Linux or macOS. Slices 5 to 7 stay open.
- 2026-11-09: hrn hands its guard to adanext-exec as one policy file per run (#435 slice 2, PR
  #900), passed with `--policy` to `check --json`, `run` and the claude hook. A gated api run takes
  its guard's answer from `check --json`, and `--allow-dangerous` now lifts the gate's rules too.
  Binary only, with no import (2026-11-07), so `guard.go` keeps its table for runs without `--gate`
  and the adapter is `Workspace.guardRule`, not a shorter file. The policy replaces the user's
  `policy.json` for hrn runs. A rewrite counts as the gate's only when it names exactly the run's
  policy. `scripts/gate-guard.sh` runs the guard tests against a pinned real gate, on Linux in CI
  since Windows hosted runners are elevated. A live claude run with `--policy` was not checked.
  Slices 4 to 7 stay open.
- 2026-11-09: the number of slots a repository may have can be set (#896, PR #897).
  `{"max_slots": N}`, 1 to 10, in `<main checkout>/.hrn/ws.json` for one repository or in the hrn
  home's `ws.json` as the machine default; the repository's file wins, to allow more as well as
  fewer. `hrn ws take` without `--max` tries slots up to the limit and refuses a larger `--max`
  with exit 2, a slots batch never takes a slot above it whatever its `parallel` is, and `hrn ws
  list` names the limit and its file. With no file nothing changes (5 by default, `--max` up to
  10). A lowered limit does not take held slots back, `--json` does not carry the limit, and
  `hrn ws free` and `hrn gc` do not read the file, so they work when it is broken.
- 2026-11-09: `--gate` reaches the claude backend through the adanext-exec hook (#435 slice 3, PR
  #894), after adanext-exec #68 carried a call's `timeout` into the rewrite. Slice 2 was not
  needed. Live on Claude Code 2.1.284, the hook's allow skipped `plan`, `default` and
  `acceptEdits`, so the route is `yolo` only. A rewrite hides a command from claude's deny rules,
  so `hrn guard-hook` applies the guard and those rules to the original text. Monitor, REPL,
  Workflow and Skill are off, and a command call without the gate's own answer stops the run.
  Slices 4 to 7 stay open. Not checked live on Linux or macOS.
- 2026-11-09: a child process of an hrn that has no console no longer opens a terminal window on
  Windows (#874, PR #891). `internal/nowindow.Set` sets `HideWindow` at every spawn site in
  `cmd/hrn` and `internal/`; the browser the bot opens stays visible. `archtest` lets every root
  package import the helper, after the `server/` boundary check. The spawn sites in `scripts/` and
  the test suites' own git helpers are unchanged, so a full test run started without a console
  still opens windows.
- 2026-11-07: no repository split yet; plugins first (#878; `docs/repository-extraction-spec.md`,
  PR #889). Measured at `056c21f`: CI wall time is the root test suite and the server jobs finish
  in under 3 min in parallel; the server and hrn ship from one revision; the knowledge fixtures are
  copied between the modules; 13 of the last 179 merged PRs touched both; no release tag exists. A
  part leaves the PR after hrn loads it as a plugin (`hrn-<name>`, JSONL on stdio, installed from a
  checksummed release as `hrn update` does), its wire types in a nested `contracts/` module anyone
  can import. Issues #879–#888 in order; the first part in its own repository is the search plugin
  (#882), the server follows its triggers. ADR 0001's extraction table carries the status and the
  triggers, and its open question 5 is answered: watch stays until it reads only records and
  versioned `--json` (#887) (#888).
- 2026-11-07: increment 4, the retrieval pilot (`docs/retrieval-pilot-report.md`), run on the
  maintainer's word as an override of step 0's no-go: 60 codex `gpt-6.1-sol` runs at `11a5094`,
  10 held-out tasks × `off`/`text` × 3 repeats, counterbalanced. Equal success read by hand (30 of
  30 each; the pattern scores 28 and 29, its three failures are correct "has no ... command"
  answers), and `text` used 44% fewer model tokens at the median (paired 50%). A packet holding
  the answer (5 of 10 tasks) brought a task from about 94,000 tokens to 25,500 with no tool calls;
  one without the answer's guide cost about 7% more. The gate stays `pending` until binding (decision 2). R is not the
  newest main because the 11 guides passed the 100-entry import limit at `b6fe55e`.
- 2026-11-07: #867, `hrn retrieval compare` accepts batch results as they are recorded (PR #870).
  The run's `result.json` gains close-time git fields and the batch copy gains gate evidence, so
  the exact comparison refused every cell of a real eval. The batch copy may now lack each
  close-time field or match it, and may add only `gate` evidence after the run's own.
- 2026-11-07: #873, both modules on Go 1.26.10 and `server/` on `golang.org/x/text` v0.43.0
  (PR #875). The first `vuln` run found CI and release binaries built with 1.26.4, the version
  every workflow reads from `go.mod`, with 21 reachable standard-library advisories per module,
  plus two x/text ones. 1.26.9 left GO-2026-6809 (crypto/x509), fixed only in 1.26.10. A `vuln`
  run dispatched on the branch is how a toolchain or dependency bump is confirmed before merging.
- 2026-11-07: #838, CI may fetch a pinned `govulncheck` with `go run` (PR #860): the `vuln`
  workflow checks both modules every Monday and on demand, on GitHub's runners, read-only, and
  stays off pull requests so an overnight advisory does not block unrelated work. The modules
  stay standard-library only; a new tool version is a reviewed edit of the `go run` line.
- 2026-11-07: #799, refused actions reached another way are flagged (PR #863). After an api run, a
  pass over its events (no model call, no file read) flags a later `run_command` that runs a file
  this run wrote with a line breaking the same rule (`script`), a write whose content holds the
  refused command (`written`), and the refused program run through `sh -c`, `pwsh -Command`,
  `cmd /c` or an interpreter one-liner (`wrapped`). Flags are information only, at most 20 per run,
  with masked summaries cut to 200 bytes; `hrn show`, watch and the eval table show them. Other
  backends carry none, since the pass reads the api loop's own refusal texts. `wrapped` also fires
  on text after the wrapper's own argument, which leans towards a flag. The security read made the
  matching linear (lookups by path and base name) and masks before the cut.
- 2026-11-07: #793, #794 and #797, the file tools (PR #866, slices #829, #831, #840, #853, #861).
  `read_file` streams the returned lines under the same cap and refuses non-regular files; an
  `edit_file` miss quotes the closest lines and the first difference within a fixed work budget;
  all three tools open through `os.Root` on the workspace and refuse a path that became a link
  outside it. The security read found that `os.Root` follows links that stay inside the root, so a
  link swapped in after the check could reach a secret file in the workspace: `openInside` now
  re-checks the secret rule and refuses unless the opened file is the one the path resolved to
  (tested with symbolic links on Linux; Windows junctions are refused by `os.Root`). A refused
  write can leave an empty new file. The name-based secret rule does not see hard links; that
  predates this work.
- 2026-11-07: #800 and #801, eval criteria and per-tool counts (PR #865, slices #848, #864).
  Results carry `tool_stats` per tool (calls, error results, result bytes), summed per variant and
  shown by `hrn eval`, `hrn eval diff` and `hrn report --json` (totals across runs, not per
  variant). A judge spec may list `criteria` and `not_flag`; the judge answers met and evidence per
  criterion, a met is kept only when its evidence points at a changed hunk or a changed line of
  that cell's diff, and the score is computed in code. Evidence proves a changed line exists, not
  that it supports the criterion; the judge stays advisory. Tool names and criterion ids are
  printed without control characters.
- 2026-11-07: #798, `compact_window` compaction on the api backend (PR #857), opt-in. At the end of
  a turn whose reported context reached the number, the same model writes a summary with
  `tool_choice: none`, and later requests carry the task prompt plus the summary and the turns since
  the cut; stored history stays whole, the second outgoing-request-only exception after masking. A
  failed summary is retried only after another 4096 tokens. The numeric minimum is now 20480;
  claude still refuses numbers below 100000, now before a run starts.
- 2026-11-07: #795 and #796, MCP arguments and tool names (PR #849, slices #833, #836). `hrn mcp`'s
  own tools accept only exact argument names, which also refuses Unicode case-folded variants that
  had let a client get past the project server's fixed backend and retrieval scope; schemas set
  `additionalProperties: false`. MCP tool names that collide after cleaning or cutting get a stable
  `sha256(server, tool)` suffix, the first tool in config order keeps its name, and an info event
  names each rename.
- 2026-11-07: #812, option B: versions and admissions record the ranking they were made under
  (migration 006, schema version 6), and `activate` is refused with `ErrRankingChanged` unless the
  version was created or last admitted under the current ranking (PR #862). Disable and rollback
  stay allowed; search keeps the current ranking and packets carry `version_ranking` and
  `ranking_mismatch`. Any admission under the current ranking unlocks activation, whatever its
  verdict, as operators could already activate over a rejected one. Clients ship before the
  server, since `internal/remote` decodes packets strictly. Option A (keeping every past ranking
  runnable) was not built.
- 2026-11-07: #813, the worker's recovery is tested at every control call, not one (PR #855).
  `TestPostgresWorkerRecoversFromEveryControlCallFault` records a two-turn job's control calls
  (heartbeats apart, since their 10 s interval is longer than a run), then runs each call × {kill
  before it is served, kill after it commits, a 500 after it commits}, 27 cases. Recovery follows
  `ResolveRecovery`; the oracle counts model calls per turn from the request's messages, so a
  resume that replays an acknowledged turn fails whatever the worker reports. A worker mutated to
  start without its checkpoint failed the table. The pending `tool_intent` path is not reached
  by the no-tool scenario.
- 2026-11-07: #854, the test-output summary falls back when a failed test's name appears again,
  as a result line or a marker (PR #856). A PASS after a FAIL of the same name had cleared who
  owned the next lines while the failure stayed, so a trailing diagnostic was dropped. Repeated
  passing results (`-count=N`) still summarize. Found by `FuzzSummarize` in a full `/check` of
  #814's branch; both inputs are seeds.
- 2026-11-07: #814, a pull request template (what was wrong, the guard, the failing test, what
  to challenge) and a `fix-test` check on `pull_request_target` (PR #858): a body that closes an
  issue and changes non-test Go code needs an added `func Test`/`Fuzz` or a changed hunk in one,
  unless a maintainer applies `no-repro`. It runs the base branch's code only and reads the PR as
  data. Creating the `no-repro` label and making `fix-test` required are a maintainer's steps.
- 2026-11-06: #791, knowledge search ranking `simple-rare-floor-v4` (PR #847). On versions of 20 or
  more entries, query words found in more than 25% of entries are dropped, each remaining match
  scores ln(n/df)/ln(n) (doubled in the key), and a total below 1.31 returns no context
  (`empty_reason: below_threshold`); smaller versions keep v3. Only identifier-shaped query words
  (a space, `_ . / : \ -`, a digit or an inner capital) match identifiers exactly and skip the floor,
  because the markdown builder stores plain words such as `a` and `error` as identifiers (#841).
  On #790's set: hit rate 0.31 to 0.72, MRR 0.29 to 0.69, no-answer queries with context 6 of 6
  to 2 of 6. One hit is lost, accepted by the maintainer: `prune-old-runs`, whose answer shares
  no rare word with its question, the different-wording case increment 6 is for. Versions pinned
  under v3 now search with v4 (#812).
- 2026-11-06: #827, `hrn retrieval samples` and `hrn retrieval corpus-digest` (PR #843). Samples
  read each eval as it was scored, check every cell against its batch records, map `r<n>` to
  `OFFSET + n - 1`, and record known-zero online usage for text search. The digest encodes rows by
  hand to match Python's `json.dumps(..., ensure_ascii=False)`, since Go escapes U+2028 and
  U+2029, and refuses unpaired surrogate escapes.
- 2026-11-06: #790, a labelled query set for knowledge search (PR #835): 97 entries built from 11
  guides at `014b929` and 35 queries, 6 of them with no answer in the corpus.
  `TestKnowledgeLabelledQueries` records hit rate, MRR and no-answer context per ranking version
  and fails on a lost or drifted hit unless accepted. Other section limits than #780's 100/800 were
  tried: 400 and 600 words exceed the 100-entry import cap for these guides, and 1200 changed one
  hit, so the defaults stay.
- 2026-11-06: increment 4 of the retrieval plan, the pilot plan `docs/retrieval-pilot.md` (PR #828).
  Its free step 0 found #825 and #826 and measured #791. Rerun on v4 (#847): the answer's file
  reaches the packet for 6 of 7 answerable tasks (v3: 3) and the answer text for 5 (v3: 1), but
  none of the 3 no-answer tasks gets an empty packet, so by the plan's rule it is a no-go; the 60
  codex runs wait for the maintainer. The held-out task file stays outside the repository until
  the report.
- 2026-11-06: #808, a merge confirmed from hrn watch now finishes even if the page disconnects
  (`context.WithoutCancel`, ten minutes) and its receipt is verified, not just read (PR #846).
  HEAD is recorded before merging, and the merge must leave `HEAD^1` at it (and `HEAD^2` at the
  task tip for no-ff). A merge that landed but can't be proven is `merged, commit unknown` and the
  tree is never reset; a merge command that errors after committing is checked the same way
  before any cleanup. `hrn batch merge`, MCP `batch_merge` and watch share one O_EXCL lease,
  `<git common dir>/hrn-merge.lock`, so merges into worktrees of one repository take turns. The
  page shows the server's text for refusals and "outcome unknown" only for 5xx or a lost reply.
- 2026-11-06: #809, MCP results are capped at 128 KiB of encoded JSON, structured part included
  (PR #837). Over the cap a tool answers `result_too_large` with size, limit and a hint, and keeps
  the result's top-level `*_id` strings so a finished `run` or `batch` is still findable; `show`,
  `run`, `batch` and `remote_events` have their own hints. A panic answers `<method>: internal
  error` and the stack goes to stderr. `tools.Truncate` cuts on rune boundaries, moving at most
  three bytes.
- 2026-11-06: #810, `internal/archtest` fails when a `Fuzz*` target is not run by both CI and the
  check skill, or a name there matches no target (Go's `-fuzz` passes on no match), and when a
  workflow action is not pinned to a full commit with a `# vX.Y.Z` comment (PR #834). The pins are
  the commits the old tags pointed to. Whether a scheduled `govulncheck` may fetch the tool is
  left to a maintainer in #838.
- 2026-11-06: #811, the Backends card sends the SHA-256 of the `backends.json` bytes it rendered
  (`none` when missing) and a save with another digest gets 412 and writes nothing (PR #842).
  `prefs.Raw` reads through the Windows rename retry. A CLI write landing between the check and
  the save is still possible; closing it needs a lock the CLI also takes.
- 2026-11-06: #839, a public watch offers a sign-in link (PR #844). A page visit refused by the
  token check gets a 403 page linking to `/login` that loads nothing else; host and origin
  refusals and non-page requests keep the plain text. `GET /login` sends a verified visitor to
  `/`, so an Access application guarding only `/login` works end to end. This replaces what an
  unmerged `--public-shell` build did on the public host; that build also had `--admin-email`,
  which main calls `--owner-email`.
- 2026-11-06: #823, a run records `repo` and `branch` at start (PR #830): the `origin` remote, or
  the only one, as host/path with no credentials or port, read in any work tree, even before a
  first commit. The watch card groups by it, falls back to a checkout's remote for older records,
  and puts the rest in "No repository recorded"; folder names are never shown, and case folds
  only on github.com. A run's page links repository, branch, a pull-request search, the start
  commit and ten commits, past those a compare view, built from the record alone; older records
  get no links, since their folder may hold another repository now. An eleventh repository still
  shows by name, not as "1 other repositories". On the home that prompted it, about 2,400 old
  runs stay unattributed: their folders are gone and their records hold no remote.
- 2026-11-06: #782, AGENTS.md went from 144 lines and 10.6 KB to 112 lines and 8.9 KB (PR #787).
  The CI command list now lives only in `.claude/skills/check/SKILL.md` (`scripts/check.sh` runs
  it; AGENTS.md names only the Linux `-race` job outside it), and the ruleset mechanics moved to
  `CONTRIBUTING.md`. The generated scripts index stays in AGENTS.md so agents see the kept scripts
  before acting; without it the file is 92 lines.
- 2026-11-06: #815, the watch index's purpose card sums every recorded run the viewer may read,
  not only the 50 listed (PR #820), and a "Where they ran" table gives the same sums per
  repository: the ten largest, the rest folded into "N other folders". A run's repository is the
  checkout holding its folder; worktrees, `.hrn/slots` and `.hrn/worktrees` lead back to their
  main checkout, and checkouts are keyed by resolved path, so a second one with the same name
  shows as `name (2)`. A finished run's share is kept in memory and read once; the read filter is
  applied per viewer on every refresh. On a home with 3,788 runs the first page takes about a
  second. The index list still re-reads its 50 records each refresh: #816.
- 2026-11-06: #786, old tool results masked in the outgoing api request (PR #817), opt-in with
  `mask_tool_results` N (0 off). Once there are 2N results the oldest are replaced in steps of N by
  a one-line note (tool summary cut to 120 bytes, size, `read_original` handle when present), so
  N to 2N-1 stay whole and the cached prefix holds between steps; results of 256 bytes or less stay
  whole. It replaces server clearing (no `context_management` sent). History, `messages.json`,
  checkpoints and events keep full results; AGENTS.md names it as the one exception to the
  append-only rule. Measured: a loopback model server accepts and ignores `context_management`
  (same prompt size); on a six-read task the same answer came in 7 turns with 16% less context.
  Not tried against Anthropic's API, so it stays off by default.
- 2026-11-06: #785, a parse check for the api loop's own file tools (PR #818), opt-in with
  `parse_check`. `edit_file` and `write_file` refuse a change that leaves a `.go` or `.json` file
  unparseable, with line:col, leaving the file unchanged; a file that did not parse before is
  written as before so it can be repaired, and the check runs before any directory is created.
  `server/platform` `JobOptions` accepts neither new option yet (the issues did not ask). A load
  flake seen on the way is #819.
- 2026-11-06: #783, a local model as the last carry-on partner (PR #802). `hrn backends set
  --local-api URL` stores `local_api` in `backends.json`. Only `localhost` or a loopback or
  private-network IP literal is accepted, refused on save and load. With it, `api` stands in
  after every enabled plan backend, and every `api` run (eval and judge too; not `exec` or `feed`)
  goes only to that URL, with no proxy or redirects. While the opt-in is set, a set
  `ANTHROPIC_API_KEY` or `ANTHROPIC_AUTH_TOKEN` refuses every `api` run instead of billing it,
  because a `--continue` of a local run inherits `api`. Without the opt-in nothing changed. A local
  run still shows the api model's estimated price, since pricing is keyed by model name.
- 2026-11-06: #780, retrieval increments 2-3 tightened (PR #803). Entry keys weigh A and content D
  in `search_vector` (migration 005, schema 5; PostgreSQL 16 has no `SET EXPRESSION`, so the column
  is dropped and added again), ranking `simple-or-exact-v3` (main was already at v2, not v1 as the
  issue said). An entry that does not fit the room left in the 8 KiB packet is sent as a
  `ts_headline` excerpt marked `excerpt=true`; this covers any such entry, not only the first-ranked
  one, and the headline is computed only for those entries. `hrn knowledge markdown` writes an
  import request from named Markdown files inside the repository (never under `.git`). The
  retrieval eval fixtures cannot show the ranking change (synthetic counters, empty corpus); the
  evidence is the PostgreSQL tests. Not done: a small last section stays alone; setext headings
  are read as text.
- 2026-11-06: #784, file-mounted secrets for the control service (PR #789): `hrn-server` and
  `hrn-worker` read `HRN_DATABASE_URL`, `HRN_OPERATOR_TOKEN`, `HRN_SCALER_TOKEN` and
  `HRN_WORKER_TOKEN` from the file named by the same variable with `_FILE` appended, as Docker and
  Kubernetes mount secrets. Both set is an error; one trailing newline is trimmed; a missing,
  non-regular, empty or over-64 KiB file fails at start-up, and errors name the variable and path,
  never the content. No file-mode check, since Kubernetes mounts secrets 0644 by default. A
  secrets manager (Infisical) was scoped and declined: reading from env or a file lets operators
  bring their own.
- 2026-11-05: #224's first slice, `hrn feed` (PR #777): a stream of small text items, each one
  read-only, single-turn run with no tools (claude with `--tools ""`, other CLIs refused, the api
  loop only against a loopback `ANTHROPIC_BASE_URL`), results as JSONL. Its eval in hrn-evals
  (stream suite, PR hrn-evals#76): 40 labelled messages, Gemma 4 26B-A4B on the local server 40/40
  at 13.3 s median per item, Claude Haiku on the plan 40/40 at 4.6 s; the local model reasons
  before each one-word answer because the api loop always asks for adaptive thinking, so turning
  thinking off for feeds is the next step. #773 (an access test that once got 403 under load) was
  fixed by serving the fixture's certificates in process (PR #775).
- 2026-11-04: Ada's own growth, the `ada` track of #306 (PR #774). Her XP comes from a setup change
  `hrn eval setup` measured better, a `route.json` row an eval set, and a kept script merged into a
  repository (one `git log` per repository, first-parent diffs whatever `log.diffMerges` says);
  a lesson admitted earns nothing locally because admission verdicts live in the control service.
  Her level is shown apart from the person's (`hrn bot stats`, `--json` `ada`, her own watch card)
  and never feeds the person's level, streak or badges. A run of the full check met #773, a
  public-access test that once got 403 under load.
- 2026-11-04: #117's comparison: the same implement, review and fix chain on Claude Sonnet,
  continued and as fresh hand-overs, twice (hrn-evals results/2026-11-04-fresh-handover.md).
  Equal correctness (4 of 4), 14-18% less context carried by the fresh path, total usage about
  even at three phases; docs/backends.md now says when to pick which. Adamap identity stays with
  the adamap decision.
- 2026-11-03: Ada's live work map (#90; slices PRs #738, #768-#771, merged to main as PR #772):
  every piece of work in the map's repositories on its furthest stage, from PLAN.md, git, hrn
  records, GitHub through the local gh login (cached, read-only, forks never joined to local
  branches) and Claude Code transcript metadata; stuck marks for a failed gate, red CI,
  changes requested and a green PR ready to merge; an owner-only SVG page with a live stream; Ada's
  "waits for you" and "work moves" messages and her summary. The review of how the slices fit
  found what each slice's own review could not: git run once per run record, a slow build holding
  Ada, ready-to-merge hiding a newer gate failure, a review run raising the wrong branch, and a
  test race once builds moved to goroutines (fixed by per-server map settings); all fixed before
  the merge.
- 2026-11-03: the capability kernel migration (ADR 0001) is done through step 21. Steps 1-18 (PRs
  #733, #741, #742, #744-#748, #750-#760) added the architecture test and moved values, options,
  results, tasks, run records, limits and evidence out of `agent` into `kernel` behind aliases,
  with golden JSON proving the encodings unchanged. Step 19 (#761) defined the worker subprocess
  contract, step 20 (#762) runs each durable job through `hrn exec --worker`, and step 21 (#763,
  #765) gave `server/` its own job and knowledge wire types, so the module no longer imports the
  root module and its `replace` is gone. The worker image builds hrn and the server from one
  revision; a newer hrn needs a matching server, since checkpoints decode strictly.
- 2026-11-03: the worker test's cancel scenarios waited on a 500 ms timer that also covered
  workspace preparation and failed 4 of 5 runs in a Linux container (#764; PR #766). The fake hrn
  now writes a ready marker once it waits, and the test cancels on it.
- 2026-11-02: tool definitions trimmed (#438; PR #740), measured with evals on a base build from
  the merge base: the trim matched the base except `read_original`, whose full description the
  local model needed, so it stays. agy reports input without cache reads, pinned with a real
  cache-hit sample (#355; PR #743).
- 2026-10-31: the watch merges a passing batch task's branch behind a one-time confirmation, the
  first irreversible watch action of #38 (PR #734); the public access log rotates at 8 MiB (#726;
  PR #732). Knowledge searches a version's members first (#178; PR #735) and admits run-derived
  lessons only after a gated comparison (#549; PR #737). Batch tasks may retry best-of-k after a
  failed gate, the gates picking the winner (#548; PR #736). A fresh hand-over carries and
  revalidates the retrieval pin (#117; PR #739). The work map's first slice, the local model of
  the work and its stages, landed on the feature branch `ada-work-map` (#90; PR #738).
- 2026-10-31: game slice 4, hrn bot stats --json (#728; PR #730), the object the Ada desktop app
  reads (adanext-os #128, its own pull request). Read-only: no exercise picked, no ledger rebuild,
  no gh, no network. `version` changes only for a change that breaks a reader; fields may be added
  within a version, so readers ignore fields they do not know (docs/experience.md).
- 2026-10-31: watch action audit, the first slice of #38 (PR #729). Changing backend preferences
  writes an intent and an outcome line to $HRN_HOME/watch-audit.jsonl with the client (loopback, a
  verified email, or unverified), so a change cut short shows as interrupted; a refused request
  writes one refused line. Refusals are capped at 10 per client per minute with one rate-limit line
  per window, ordered by a sequence number, since Windows CI showed equal clock readings hid the
  window's turn. The loopback page shows recent changes from the file's last 256 KiB.
- 2026-10-31: the capability kernel ADR (docs/adr/0001-capability-kernel-boundaries.md, PR #727)
  sets the boundaries #574 and #555 ask for and a 21-step migration under an architecture test
  whose baseline only shrinks. Order of work, decided the same day: #38's control slice before the
  migration steps.
- 2026-10-31: token defaults from a 30-day look at the run records, aggregates only (#720, #721,
  #722; PRs #723, #724, hrn-evals #74). Codex continuing codex now starts a fresh session with a
  bounded hand-over unless the caller asks to resume (--resume, fresh: false): 52 resumed codex
  continuations had used 17% of all tokens. Claude review and test runs get a 30-turn default
  unless the run sets its own (negative means none), on every path except eval cells, which stay
  uncapped so comparisons stay fair. A small effort eval (6778d, below the publication gate) found
  medium effort lost no planted defect, so the review route keeps medium effort and no effort
  change is claimed.
- 2026-10-31: game slice 6, familiarity per area (#718; PR #719, docs/experience.md). Runs record
  the files and first-parent commits they changed; exposure counts exercises and the person's own
  commits outside hrn runs, never authorship guesses; shown in hrn bot stats and the loopback card
  from a cache refreshed in the background. Git reads of agent-written workspaces run with filters,
  hooks, signature programs, submodules, lazy fetches and inherited -c parameters off, and only on
  git 2.44 or later.
- 2026-10-30: the experience card on the hrn watch index, slice 3 of `docs/experience.md` (#306,
  #715; PR #716). Loopback viewers see level, this week's experience, the streak, badges and
  today's exercise (masked material only, never an answer or reveal); `--lan` viewers see level,
  streak and badges; `--public` serves nothing of the game; the switch hides the card. Rendering
  only reads files, never `gh` or the network, and who counts as local is the Backends card's rule.
- 2026-10-30: maintainer decisions on four open questions (#462, #464, #562, #671; PRs #711, #712,
  #713). A log summary keeps the two lines after an error and the trace after it up to the next log
  entry, at most 20 lines, with a count valid recomputes; an error word wrapped across terminal
  lines is accepted as a limit of line-based shaping. The eval judge's agent runs with a scratch
  HRN_HOME, leaving worktree names and reading the real home by path as documented limits. Slot
  caches are never pruned per dependency, since Cargo does not touch artifacts it reuses; with
  --slot-cap set, an idle, unlocked, unleased slot cache still above the cap after any incremental
  trim is removed whole.
- 2026-10-30: a contributor's review, @mattabate (#700, #701, #702 and three points sent privately;
  PRs #707-#710). edit_file follows a CRLF file without doubling carriage returns, grep names a
  file a long line cut short, and glob commas outside braces are literal. Display masking covers
  more secret names and token forms, records under HRN_HOME are created owner-only (folders 0700,
  files 0600, existing ones unchanged), and a public watch stream ends when its access token
  expires.
- 2026-10-30: shaping fixes from the adversarial probes (#461, #463, #465, #482, #483, #484, #619;
  PR #694, `docs/tool-shapes.md`). `valid` reads numbers from the colour-stripped original, as
  whole tokens and as digit runs, and exempts only the lines it recomputes; failures are qualified
  by package and parents reset per package; the oracle catches invented error lines; a large JSON
  sample is dropped rather than failing the summary. Terminal summaries keeping more middle lines
  (#619, part 2) need a new selection rule, not a fix, and were left; #462 and #464 wait for a
  maintainer's decision.
- 2026-10-30: codex reads every form of its config's MCP servers and follows codex's own trust
  (#495; PR #693, `docs/backends.md`): project configs from the run directory up to the root count
  only when the run directory, the root or a worktree's main root is trusted; a `--mcp` name that
  collides with a config server is refused, one from `~/.hrn/mcp.json` skipped; `Authorization:
  Bearer ${VAR}` becomes `bearer_token_env_var`; a `.cmd` shim refuses cmd.exe's special
  characters.
- 2026-10-30: smaller leftovers closed (#180, #455, #474, #475, #480, #489, #498, #542, #564, #684,
  #704; PRs #692, #695-#699, #703, #705). Originals are hard-linked across a continuation and a
  refused save is reported; eval route and diff compare lean, shaping, retrieval and a task's
  effective run options; the scripts hint catches more inline forms and `hrn runs prune` trims its
  log; comment-check precision; tool-shapes reports api cache writes; the knowledge tests the
  review named (the PostgreSQL ones run in CI); three Windows timing tests given room without
  losing what they test.
- 2026-10-30: batch gate temp folders sit outside every git work tree (#683; PR #687,
  `docs/batches.md`). Since PR #673 they were made under `<repo>/.hrn`, so tests walking up from
  `t.TempDir()` found the real checkout (a gc test listed its real worktrees). `.hrn-gate-tmp`
  now sits above the outermost repository on the same volume, used only if it is a real folder we
  own with no group or other permissions, else the system temp folder.
- 2026-10-30: review leftovers closed (#372, #425, #476, #496, #497, #499; PRs #685, #686, #688,
  #689, #690). runlog refuses records when no home can be resolved and `.`/`..` as run ids; the
  Backends card dedupes and shows unknown for a malformed file; worktree list/remove retry the
  commondir race in gc too, and a batch creates its task branch first so a failed add deletes only
  what it made; codex MCP servers expand every field from the guarded environment and may not set
  `GIT_CONFIG_*`; `skills` is reported as not enforced where it is not, and a continuation that
  keeps a non-lean session says it turned lean (a record without `lean` counts as lean only from
  2026-10-19 10:03 UTC, when PR #595 made lean the default).
- 2026-10-30: practice, slice 2 of the experience game (#306; PR #681, `docs/experience.md`).
  One exercise a day in `$HRN_HOME/game/reps/<date>.json`, picked by an FNV-1a seed of the UTC
  date and the attempt; the reveal is returned only once an answer is saved, and material and
  reveal are masked before they are written. The pick lists pull requests once per repository
  and state and fetches material for the chosen candidate only; every reference and repository
  name is validated before it reaches `gh`. Recall reads this file's dated entries as well as
  `###` headings. A closed, unmerged pull request settles its read, so a reopened one is not
  checked again; `hrn bot stats` needs no network once reads are credited or settled.
- 2026-10-30: plan-billed runs only, at both ends (#358, #364; PRs #679, #680). agy never
  receives `GEMINI_API_KEY`, `GOOGLE_API_KEY` or `GOOGLE_GENAI_USE_VERTEXAI`, whatever the
  switches, since its stream does not say which credential it used; it stays an automatic
  carry-on partner because those keys cannot reach it. Automatic carry-on picks only claude,
  codex or agy: gemini and opencode can bill per token on provider keys and run only when named.
  Open: whether agy's ADC sign-in (`GOOGLE_APPLICATION_CREDENTIALS`) can bill a Cloud project.
- 2026-10-30: `hrn exec` honours the worker's backend preference (#367; PR #678,
  `docs/exec-protocol.md`): disabled backends are unavailable in `hello`, a start for one is
  `unsupported`, an unreadable preference file is `storage`, and no message carries a local path.
  Server projects may name agy (#359; PR #677); job submission still accepts only `api`.
- 2026-10-30: PLAN.md keeps only open work and the log from 2026-10-16 on (PR #682); the rest
  moved to `docs/plan-history.md`, cutting the file every agent reads from 224 KB to 53 KB.
- 2026-10-26: a run given a GitHub issue leases it, so two runs never work on the same issue
  (#645; PR #657, `docs/workspaces.md#issue-leases`). `hrn run --issue`, the MCP `run` tool's
  `issue` and a batch task's `issue` take a slot-style lease under `$HRN_HOME/leases/issues`,
  shared by every checkout on the computer, and post the same `claimed` label and
  `Claim:`/`Released:` comments as the claim tool outside hrn, so Claude Code sessions and runs
  on any backend see each other. An open pull request that closes the issue, or another
  worker's live claim, refuses the run (exit 2 or a tool error naming the holder) unless
  `--take-over`. Only comments by the account gh is logged in as count, since anyone can comment
  on a public issue. Without gh the local lease still holds and the claim is noted as skipped.
- 2026-10-25: experience is two tracks, delivery and daily practice, with Ada's growth apart
  (#306; PR #642, `docs/experience.md`). The streak counts practice only, never merges, so the
  game never pushes towards merging every day. The ledger is an append-only file keyed by
  source record, with caps applied when it is summed, and `hrn runs prune` folds records into
  it before deleting them. Only a revert takes experience away; no model grades practice.
- 2026-10-25: records can be shared by project, and every read decision in public mode is
  logged (#575 toward #580; PR #650). `$HRN_HOME/grants.json` lists `{viewer, owner?, project}`;
  a grant opens that owner's records whose repository root is the project or inside it, matched
  on directory boundaries (case-insensitive on Windows), with the repository found by walking
  parents for `.git` and only when a grant is checked. hrn never writes the file; a malformed one
  fails closed. The decision stays one function used by every read path, so Ada and the MCP flow
  tool follow it, and batch child runs are checked on their own. In public mode each record read
  logs `record`, `decision` and `basis` in `watch-access.log`; a denied read still looks missing.
  Organisations, membership and revocation without a restart remain for the Team release.
- 2026-10-25: unstarted eval cells are rerun under a bounded policy, the flow page wakes on new
  steps between polls, and parallel lanes, per-run numbers and next actions show on the flow page
  (#567, #576, #577; PR #646). `rerun_unstarted` (default 1) reruns only cells whose every attempt
  did not start, under ids ending `.u<round>`; the first round's raw results are kept, `start_rate`
  reports started over scheduled cells, setup comparisons pair a rerun with its first-round cell,
  and a kept eval names every rerun batch. The flow watcher checks at a quarter of the poll but
  wakes at most once per poll, keeping a change made in the cooldown; `hrn runs prune` removes
  orphan flow files. Lanes are pure CSS; commands are text to copy, never links.
- 2026-10-20: gc also removes a batch task's worktree when merging its commit into the default
  branch changes nothing (#626, PR #627). This reopens the 2026-10-13 decision of #85: a change
  that landed split over several commits, or inside a larger one, matched no single patch id and
  was kept for ever. The merge proof is refused when any file either side changed has a `merge`
  attribute or `merge.default` is set, since a union or custom driver can keep the branch's side;
  attributes are read from the branch (`--attr-source`), so it needs Git 2.43.
- 2026-10-22: attempts whose backend never started are classified and left out of eval pass
  rates, Ada answers questions about a run or batch from its records, and the exec protocol
  routes an omitted backend (#567, #576, #577 toward #580; PR #636). `did_not_start` is set only
  from evidence that no model was reached (no turns, tool calls, final answer or tokens), a cell
  counts only when every attempt did not start, and the routing table skips such cells. Ada's
  answers (`/bot/answer`) use fixed keyword rules, the viewer's permissions, the flow page's
  masking and path shortening, and read a bounded set of records; today's count is bounded by
  its own two-day window so the number it states is exact. A continuation through the exec
  protocol is never routed: it stays on the earlier run's backend. The eval rerun policy for
  unstarted cells, live push of flow events and organisations with grants (#575) are left for
  later slices.
- 2026-10-21: the execution flow page updates while its batch or run is going, runs record why no
  route row applied, and `hrn mcp` serves a `flow` tool (#576, #577; PR #633 into #632). A record
  caught mid-write keeps the last good tree instead of ending the stream; a batch that fails to
  read is still a batch, never a missing run. `route_note` holds what was only a stderr warning
  before: a named backend, no row for the purpose, a disabled or unknown backend, the default
  backend used, or the limit that moved the run; a continuation keeps "continues run X" and adds
  the limit's reason when one was weighed. The shared renderer lives in `internal/flowview`;
  moving it there had double-encoded its `✓ ✗ ⊘ … —`, which a review caught and a test now pins.
- 2026-10-21: run and batch records carry a local owner, batches write a versioned execution-event
  file, and the dashboard, `hrn flow` and Ada show the recorded steps, reasons and next actions
  (#575, #576, #577 toward #580's Transparent Local; PR #632). `internal/flow` is the envelope
  (version, sequence, step and parent ids, status, reason, next); `hrn batch` appends to
  `batch-flows/<id>.jsonl` and older batches and every run are rebuilt from their records with the
  same step ids, checked both ways. `internal/owner` names the local user (`local:<OS user>` or
  `$HRN_OWNER`); records without the field belong to the local user, and every watch route answers
  "not found" for a record the viewer may not read. Reasons are only recorded causes, never model
  reasoning. Text is redacted before any cut: three review rounds found the same bug in different
  places. Organisations, grants and an admin flag, live push of events, Ada answering flow
  questions and #567's did-not-start class are left for later slices.
- 2026-10-21: the purpose classifier closes the gaps measured on real runs (#614, PR #621).
  `internal/purpose` gained an anchored review-brief rule, skips hand-over headings, lets a
  continuation inherit its parent run's resolved purpose (`purpose.Inherited`, saved in
  `task.purpose`), and keeps the CI, deploy and compare keywords to the lead's first sentence and
  off branch, file and path names. Re-measured over 2,450 local run records, undeclared runs
  classified unknown fell from 30.4% to 24.9% and agreement with declared purposes rose from 25.2%
  to 60.9%. Open: whether "Fix round for ..." briefs are implement or debug is still to be decided
  (`debug.fix` unchanged; 63 runs). The rules stay deterministic; hosted decision models were
  declined.
- 2026-10-20: a loaded run record takes the id it was loaded by, not the one stored in it (PR
  #622, no issue: harness is public). A record whose stored id was edited could otherwise point
  a continuation's originals copy outside `runs/`; the watch's fallback read of `task.json`
  follows the same rule.
- 2026-10-19: the gc and batch test packages build their git fixture once per test binary and copy
  it per test (#310, PR #598; #333, PR #599). Under memory pressure a process start on the
  development PC costs seconds or fails ("The paging file is too small"), and the old fixtures spent
  nine and five git processes per test; the gc fixture repoints its origin with one git call, the
  batch one needs none, and both builds drop GIT_* from the environment so the first test cannot
  bake its settings in. The check commands carry `-timeout 40m` so a slow package fails with a
  readable dump. What remains is the git work of the code under test, so the full suite still needs
  a quiet machine here: it passed in 17 minutes idle and was killed at 40 in gc beside other
  sessions' test binaries.
- 2026-10-19: an attempt records when its agent moved its branch or HEAD with git (#592, PR #597).
  hrn-evals cell `fbc00.fix-sum.luna-low.r1` ran `git commit` against its prompt and nothing said
  so. `runAttempt` reads the branch tip and HEAD just before and after the agent runs and sets
  `agent_committed` when either moved (a commit, reset, rename, orphan switch, or a commit on
  another branch or none); hrn's own commits fall outside that window. The eval table counts such
  cells ("N of M cells committed on their own") and `hrn batch show` marks the task. Recorded, not
  failed: failing a cell for it is a maintainer's choice, raised in #592.
- 2026-10-19: a task's own empty gate list is refused (#588, PR #594). `"gate": []` ran gateless,
  but records dropped it and diff and `Summarize` read it as the spec's gates. Option 1 of the
  issue: refusing it keeps the record format and the nil-means-inherit reading every consumer
  already had; a task that needs no gates under a gated spec moves the gates onto the tasks.
- 2026-10-19: hrn drops the git repository variables it inherited (#561, PR #586). Started from
  a git hook or a `!` alias, hrn carried `GIT_DIR`, `GIT_INDEX_FILE` and five more, and a batch
  made its branch and moved HEAD in that repository. `internal/gitenv` drops them for hrn's own
  git (batch, eval's judge copy, the follow-up handover, the MCP profile check), agent CLIs, the
  api backend's commands and MCP servers, and gates; an MCP server's own `env` still applies.
  ws and gc keep their own copies of the list. Running `GIT_DIR=... hrn run` no longer hands
  the agent that repository.
- 2026-10-19: a task records the commits its agent made itself (#560, PR #585). `commitChanges`
  found a clean tree and recorded nothing, so diff, merge and the eval saw no change. `agentCommit`
  now records the task branch's tip when it contains the base and moved past it: a detached
  commit, a renamed branch and a tip rewritten below the base are left out (the last with a note,
  since merging it would revert the base), and a continued attempt that resets to the base clears
  the commit. The eval judge's workaround from PR #566 went. Left: hrn's own commit on a detached
  `HEAD` is still recorded (#582).
- 2026-10-18: evals count cells that never acted apart from failures (#569, PR #583). A failed
  cell whose run ended `ok` in one turn with no tool call and no change did not act; four of
  luna-low's five failures in eval `f353a` were such cells, misled by the fixture's own wording.
  They stay out of the pass rate and medians, the table and footer say to re-run them, and an
  answer-only task (an `expect` and no gate) still counts a wrong answer. The review found routing
  from an eval rebuilt pass rates without the count, so `route.FromEval` carries it, and `hrn eval
  list` counts only the cells that acted.
- 2026-10-18: the retrieval saving gate reads passing pairs and the baseline's own noise (#570,
  PR #573). A flat 10% over every pair let a variant that failed cheaply look efficient, and over
  the 58 saved evals one variant's passing median moves between repeats by more than 10% in most
  rows. The saving must now reach the larger of 10% and that movement, over pairs where both cells
  passed, and with fewer than two passing repeats there is no saving verdict; variant rows also
  hold passing-cell medians. The same rule is planned for setup comparisons (#547).
- 2026-10-18: batches and evals protect the files their gates rely on (#552, PR #563). Gates run in
  the worktree the agent edited, so `protect` globs name the tests and scripts the gates read;
  an attempt that changed or removed one is flagged (`report`, the default) or fails before its
  gates (`fail`, the eval default), and a retry is told which files to restore. The review found
  the comparison ran plain git in the agent's worktree, where planted config could run a program
  or point git at a clean copy; it goes through `agentGit`.
- 2026-10-17: two tests from the long-gate change failed on Windows CI (#550, PR #551). One read the
  batch record with `os.ReadFile` while the beat renamed over it, the other set a batch's end
  microseconds after the watcher's look, which a coarse VM wall clock can reorder. Both were test
  defects; the product code was unchanged.
- 2026-10-18: the eval judge is blind to the variant (#554, PR #566). The judge's prompt never named
  the variant, but it ran in the cell's worktree, whose path, branch and commit message do. It now
  runs in a fresh repository under a neutral temporary name with commits `base` and `candidate`, so
  `git diff HEAD~1` also shows what the prompt clips past 60 KB, and verdicts are asked for in an
  order shuffled by the batch id. Beyond the issue: `batch.CheckoutTree` writes the copy under the
  task worktree guards and pins NTFS/HFS path protection, since the shared config could turn it off
  and plant `GIT~1/config` in the copy's `.git`; a cell whose agent committed its own work is judged
  on the worktree's HEAD; a cancel is recorded as canceled. Left for later: `batch.Diff` misses such
  self-commits (#560), batch git and agent CLIs inherit `GIT_DIR` (#561), and a read-only judge can
  still read run records (#562, a maintainer's call).
- 2026-10-16: four issues closed in the triage without a code PR. #388 (tests reading the
  developer's `backends.json`) was fixed by PR #386, its timing half by PRs #387 and #413. #190 (no
  `syscall.Flock` on solaris and aix) is not worth doing while neither is a release or CI target;
  reopen it with an fcntl lock if one becomes one. #360 (a model id starting with a dash reaches the
  CLI as a flag) is a duplicate of #397, an allow-list of model ids before any CLI argument. #37 (a
  budget across runs) is not needed: only plan backends are used (claude, codex, agy), `api` is
  disabled in `backends.json`, no API key is set, and none of 1,498 run records spent real money;
  reopen it if a metered backend is ever enabled.
- 2026-10-16: gemini and opencode cache semantics, and totals that carry their missing status
  (#320, #334, PR #506). Gemini counts cached tokens inside its input and opencode apart from it;
  `ModelTokens` now knows both, so their runs are no longer "unknown". Token totals are summed
  with their missing status: MCP rows, the report and eval's context median leave out runs whose
  usage is missing instead of adding zeros, and an adapter turn that would overflow marks the
  usage missing. For the api backend that turn's cost is left out too (`CostStatus: "missing"`),
  so the cost reads unknown rather than absurd. The review found the overflowing turn's cost still
  counted as known and eval counting cached tokens twice; both fixed.
- 2026-10-16: `hrn runs` masks prompts, and the `git` URL user stays (#311, PR #511). What #304's
  display masking left out, decided on the issue. `hrn runs` masks prompt excerpts as `hrn show`'s
  header does. Live `hrn run` output stays masked per fragment, and `docs/watch.md` says a secret
  split across two fragments can show in halves while it streams; `hrn show` and hrn watch mask the
  assembled text, and records keep the original. A URL's user part stays masked except the literal
  lower-case `git` with no password, a protocol name rather than a credential.
- 2026-10-16: stopped runs, Ada's watcher and one cache of cleaned batch records; all of #88 done
  (#96, #124, #88, #403, PRs #456, #486, #510). A record with no write for an hour shows as
  stopped instead of running for ever, worked out at render time and never written to records (PR
  #456). Ada forgets a batch she cannot read after three looks, announces no late-reading batch as
  new, hears "un mute" and drops the follower of a stopped run (PR #486). The watch index and Ada
  share one cache, so a batch record is cleaned again only when its file changes (PR #510). Left
  open in #403: a gate running over an hour shows its batch as stopped.
- 2026-10-16: a remote watch started after the job ended ends (#361, #169, PR #509). `WatchJob`
  reads the job's state first; for a finished job with the cursor at or past its last event it
  prints what remains and returns, instead of waiting for a terminal event that never comes. A 5xx
  or network error on that read falls through to the streaming watch, which retries as before (the
  review caught the first version dropping that retry), and `WatchJob` validates the job id
  itself. The client tests #169 named (TLS, 3xx and 4xx, malformed and oversized events, `--after
  -1`, the MCP `job_id` cases) landed with it.
- 2026-10-16: a remote job's cost ceiling is capped from the environment (#168, PR #508). Anyone
  with a client could queue remote jobs at any cost ceiling. Decided on the issue: caps read from
  the environment, unset keeping today's behaviour. The control service refuses `max_cost_usd` above
  `HRN_MAX_COST_USD_PER_JOB` with 422 `cost_limit` after the token and tenant checks, an invalid
  value stops it before it opens the database, and an idempotent retry of an existing job still
  returns it after the limit is lowered. `hrn remote submit` and the MCP `remote_submit` tool refuse
  a cost above `HRN_REMOTE_MAX_COST_USD` before any request. Tenant budgets are still not enforced,
  as `server/README.md` says.
- 2026-10-16: `hrn watch --public`: token, Host and Origin cases (#219, #229, PR #507). Tests pin
  what the code already handled: an absent, null or numeric `aud` is refused, an upper-case Host
  accepted and one with a trailing dot refused as `bad host`. A stream's access-log row is now
  written at its start (after the first flush) as well as its end, and the `*accessWriter`
  assertion checks `, ok` instead of panicking. The navigation exemption is narrowed to what the
  docs said: no Origin or `Origin: null`; any other Origin takes the normal check.
- 2026-10-16: the #44 security follow-ups, and hrn's own git in a task worktree runs nothing the
  agent configured (#56, PR #479). The guard refuses more deploy spellings (`npm -w`, `yarn
  workspace`, `wrangler publish`) and protects opencode's `auth.json`. Every git command hrn runs
  in a worktree an agent touched goes through one helper that neutralises hooks, fsmonitor, gpg
  signing and repository-scope filters through `GIT_CONFIG_COUNT`, skips submodules and diffs with
  `--no-ext-diff --no-textconv`; five review rounds, three adversarial, each closed an escape.
  Left as #467: an agent can set `core.worktree` so hrn's add commits files from outside the
  worktree, a read escape already on main.
- 2026-10-16: routing by the declared purpose, and routed choices dropped off their backend (#327,
  #332, PR #505). Routing uses `purpose.Resolve(declared, prompt)`, and `routed_by` says when the
  category was declared. A retry on another backend clears the routed model and effort, and a
  usage-limit switch also clears `routed_by`, in run, MCP and batch alike, so `hrn report --by
  routed` no longer credits a partner's results to a row. An invalid route row warns and is skipped
  instead of refusing every run of its purpose (decided on #327).
- 2026-10-16: a declared purpose follows continuations and exec (#322, #325, PR #504). A continued
  run inherits the earlier run's declared purpose unless given a new one, as mode is; an invalid
  stored purpose is not inherited (a review finding). `hrn exec`'s `start` accepts a `purpose`,
  checked with `purpose.Declarable()`, and a batch task's declared purpose shows on the batch page
  and in `hrn batch show`.
- 2026-10-16: `hrn gc` streams the default branch's log into patch-id (#225, PR #503). gc read the
  whole `git log -p`, binaries included, into memory and fed it to `git patch-id` again for every
  batch worktree. Now the log is piped straight in and the landed patch ids are kept per merge
  base for the run, with the same arguments and results; any failure still leaves gc without
  proof, so the worktree is kept. If patch-id fails, gc cancels before waiting on `git log`, so a
  full pipe cannot hang it.
- 2026-10-16: the review rule: fix every defect in the branch, drop the nits (PR #502, AGENTS.md).
  The rule since 2026-10-16, after a backlog run in which every merged PR spawned a follow-up issue
  of non-blocking findings (59 opened against 47 closed). A branch finishes everything its issue
  asks; every defect, missing test, broken house rule or security hole a review finds in the
  branch's code is fixed before the push, blocking or not, one commit per review round. Nits are
  dropped; only a defect elsewhere on `main` or a maintainer's decision becomes an issue, never a
  follow-up of a follow-up. The base branch is merged in once before the final checks, since CI
  tests the merge with `main`. The Definition of done says the same.
- 2026-10-16: the usage chart's review follow-ups (#243, PR #501). claude's per-turn output keeps
  the largest count across a message's lines instead of undercounting; a stream connect decodes
  only usage and compaction lines; the live chart is drawn once a poll and thinned past 500 turns,
  so a long run no longer sends about 1.5 MB per update. A mixed report row's median context takes
  one average per run, and the day-row test no longer flakes at midnight.
- 2026-10-16: a retry can recover from a failed required retrieval (#182, #262, PR #500). When the
  search itself failed and no pin was recorded, a retry retrieves afresh instead of failing every
  attempt with "pin cannot be resumed"; a recorded pin is honoured as before and kept after a
  refused replay, so no attempt falls back to an unpinned search. The spec check refuses retrieval
  with a retry on another backend, and the automatic switch at a usage limit is skipped when
  retrieval is on: a switch clears the model, which retrieval needs, so the task ends `limited` with
  the reason. Both decided on the issues.
- 2026-10-16: the api tool definitions measured per mode and held to a byte budget (Refs #438, PR
  #492). Steps 1 and 3 of #438: hrn's own definitions are 1,409 bytes read-only, 2,836 in auto and
  yolo and 3,295 with shaping, about 16%, 32% and 37% of the median api call (2,211 tokens over
  1,110 calls); those calls were local models without cache writes, so a call to Anthropic's API
  would be larger. A test holds each mode under its budget, and `scripts/tool-shapes.sh
  --definitions` reports the figures (`docs/tool-shapes.md`). Nothing is trimmed: a third less would
  save about 240 tokens a call, mostly at the cache-read rate, and step 2 waits for a maintainer's
  decision and an eval, so #438 stays open.
- 2026-10-16: a fresh continuation with a bounded hand-over (Refs #117, PR #494). `hrn run
  --continue <id> --fresh`, MCP `fresh: true` and exec `fresh` start a new session instead of
  forking the old one, in the earlier run's workspace and mode, carrying a hand-over built from
  the record with no model call (task, status, error, final answer, changed files, gate results),
  each part capped and saved as `handoff.md`. A later ordinary continue, the limit carry-on
  included, never reaches back past a fresh hand-over. The first slice of #117, which stays open
  for retrieval pins, adamap identity and the long-chain eval.
- 2026-10-16: the purpose card's costs summed exactly, and a purpose kept on one line (#122, #125,
  PR #490). Costs are summed as integer micro-dollars before the lower bound is floored to four
  decimals; floating-point sums printed an exact sum $0.0001 low past about $100. The runs table's
  purpose cell no longer breaks its word at medium widths; the phone layout is unchanged.
- 2026-10-16: JSON and table summaries (#336, PR #487). `internal/shape` gains the kinds `JSON`
  and `Table` (`Classify` tries JSON, Test, Table, Log, Terminal in that order), held to the same
  invariant: the summaries copy raw spans of the original rather than re-encoding it, which would
  add numbers the original never held, and `valid` rebuilds the one generated first line and
  compares it exactly. Error, `FAIL` and `panic` lines are kept verbatim. `go test -json` output
  stays line-based, and logs with comma timestamps stay logs.
- 2026-10-16: `hrn scripts hint`, an advisory hook that names a kept script (#439, PR #481). An
  opt-in Claude Code PreToolUse hook: when an inline script (a heredoc, `python -c`, `node -e`,
  `bash -c`, a PowerShell block) matches a kept script's `matches:` header, it adds one line of
  context naming the script. It never makes a permission decision and never exits 2; anything it
  does not understand is silent with exit 0, and the hint is limited to a plain file name and 200
  bytes of parameters, so a repository cannot put arbitrary text in an agent's context. It stands
  in until the gate does this (adanext-exec #2).
- 2026-10-16: the attempt id is left out of the durable task identity digest (#147, PR #478).
  `Task.AttemptID` was part of the digest that binds a checkpoint to its task, so a coordinator
  giving each retry a new id would fail every resume with "task identity does not match". Decided:
  the attempt id names an attempt, not the task. Existing checkpoints still resume, since
  `attempt_id` is `omitempty` and no stored checkpoint had one.
- 2026-10-16: stronger chart verifier assertions, with regression tests in CI (#173, PR #473).
  `server/deploy/verify_charts.py` makes the ten assertions #139's review listed (a pinned control
  image, Secret names, tenant and project ids, the control container's securityContext,
  NetworkPolicy egress contents, no repeated kinds, no `envFrom`), and `test_verify_charts.py`
  breaks each on purpose. The review found nothing ran those tests; the charts job in CI now does.
  No chart changed.
- 2026-10-16: adversarial probes and a fuzz target for the summary invariants (#436, PR #468). They
  found one defect: `valid` compared error lines with the raw original while summaries are built
  from colour-stripped text, so a colour code inside `error` or `FAIL` let a long terminal result
  drop that line and still pass; it now compares stripped lines. Left open, each needing a mechanism
  of its own: #461 (digits in escape codes satisfy the number check), #462 (an error word wrapped
  across two lines), #463 (the oracle does not catch invented error lines), #464 (a stack frame far
  after a log error; a maintainer's decision) and #465 (one test name in two packages always falls
  back).
- 2026-10-16: which `Usage` is which on `Result` and `Event` (#265, PR #471). `Result.Usage`
  (`*UsageMetadata`, how to read the run's totals) and `Event.Usage` (the per-call `*Usage`) now
  say what they are and name each other. The issue's smaller option: no rename, since
  `Result.Usage` is a stored field.
- 2026-10-16: live event streams bounded per tenant and closed at a terminal state (#156, PR
  #470). The control service's SSE route had no limits. Now each instance allows at most four open
  streams per tenant (a fifth gets 429 `stream_limit`), a slot is taken only after the token and
  job-scope checks and released on every exit, a stream closes once its job is terminal whichever
  event made it so, and a stream lasts at most 30 minutes before the client reconnects with its
  cursor. An event-ordering problem already on main is in #469.
- 2026-10-16: the #46 security follow-ups for the limit carry-on (#54, PR #466). Key variables
  count as set on any non-empty value (only the `CLAUDE_CODE_USE_*` switches keep "`0` or `false`
  is unset"), so `ANTHROPIC_API_KEY=0` refuses the carry-on with a reason. When a run stays on its
  backend, run, MCP and batch record why before it starts, and a batch no longer sends a `switch`
  event when nothing switched. A cancel stops the carry-on, but a real limit is still remembered
  in `limits.json`. `docs/backends.md` names what hrn cannot see (a Console login, a settings
  `env` block, codex profiles).
- 2026-10-16: hrn watch hides the backend start line and the shell wrapper around commands (Refs
  #435, PR #460). The display-only first step, asked for on 2026-10-16. A run's first info event,
  the backend's own command line, is hidden when its first word is the recorded backend; command
  calls lose one outer `powershell -Command`, `bash -lc`, `sh -c` or `cmd /c` layer and its quotes,
  in the event text, the tool input and Ada's "running" line, and a command that cannot be unquoted
  cleanly is shown as it was. Records and `hrn show` keep the full text. The gate itself is #435,
  re-scoped to run every agent command through adanext-exec.
- 2026-10-16: the comment rule, and a check with a baseline that only shrinks (Refs #441, PR
  #457). Part one of #441: AGENTS.md's rule, and `scripts/comment-check.sh` over the whole tree
  with a baseline of today's comments, so new code is held to the rule without a base ref. Today
  0.1859 of non-test bytes are whole-line comments; the target is under 0.10. A stale baseline
  entry fails the check and editing a baselined block changes its fingerprint, so a touched
  comment comes up to the rule. "Review" matches review narration, not the bare word, which hrn
  uses as a purpose. The cleanup, part two, comes after item 18's slices.
- 2026-10-16: quoted compact windows over MCP, and the lean carry-on and `--continue` covered (#208,
  PR #450). `compact_window`'s MCP schema is one type every host accepts, and a quoted `"200000"`
  passes the same check as a number; a test checks that a lean claude attempt carried on on codex
  records no `lean`; `hrn run --continue` of a lean batch run runs without lean unless asked, as
  `docs/backends.md` now says; `.claude/rules/records.md` forbids changing a stored field's JSON
  type. The issue's last item, measuring `compact_window` on a long real task, needs a maintainer's
  approval of the plan usage and moves to *Under consideration*.
- 2026-10-16: the incomplete-worktree test skips where git adds the worktree anyway (#451, PR
  #452). git 2.55.0 on GitHub's ubuntu runner adds a worktree beside a half-written
  `.git/worktrees/<n>` entry, so the test from PR #426 found no error and turned every PR's ubuntu
  job red. It now checks the kept error only when git fails, and skips with the reason otherwise.
  Test only.
- 2026-10-16: retrieval tests for a continuation without a packet, child MCP credentials and the
  durable refusal (#185, PR #448). Tests only, the ones #141's review named: a child MCP server
  cannot see retrieval credentials, `LoadConversation` keeps a failed optional retrieval's scope
  with no packet, and the durable refusal makes no request. Two of the cases were already on main.
  Each new one was seen failing against a temporary regression; no bug was found.
- 2026-10-16: UTF-16 gate output decoded, and a gate whose shell never started is not retried
  (#84, PR #446). WSL's launcher writes UTF-16, which was stored and handed to a retry as
  NUL-interleaved text; it is decoded to UTF-8 first. A gate whose process fails to start, or
  whose decoded output begins with a WSL or HCS launcher error, records `infrastructure_error` and
  fails the task instead of asking a backend to fix working code. The review narrowed the check to
  the start of the output, so a real failure that merely prints `HCS_E_` still retries.
- 2026-10-16: tests pin how a run's folder is spelt when recorded and continued (#75, PR #444).
  Windows-only where 8.3 names are needed: a session recorded under a short name is refused when
  continued from the long one; exec records the long spelling when sent the raw temp dir; a batch
  run reached through a short name records the long worktree path, for `fresh` and `slots`, and is
  continued (no test had continued a batch run). Tests only.
Older entries: [docs/plan-history.md](docs/plan-history.md#decisions-log-2026-09-21-to-2026-10-15).
