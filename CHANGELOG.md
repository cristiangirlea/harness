# Changelog

All notable changes to this project are documented in this file. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project uses [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- [`hrn cooperate`](docs/batches.md#two-phase-offline-fixtures) runs two offline
  fixtures with or without suggestions and checks their changes separately and
  together. `hrn cooperate show` reads the private historical report.
- [Check the final JSON answer](docs/commands.md#structured-answers) with
  `hrn run --output-schema FILE` or inline `output_schema` on MCP runs and batch
  tasks. After one correction, a second invalid answer returns `invalid_output`.

- [`hrn batch verify`](docs/batches.md#verify-selected-tasks-together) runs a trusted check
  on selected tasks together before merging. It leaves the checkout unchanged and saves a
  receipt for the combined tree.
- `hrn version` and `hrn backends` say when a newer release exists, at a terminal only. They ask GitHub
  at most once a day; `HRN_NO_UPDATE_CHECK=1` turns it off
  ([commands](docs/commands.md#a-newer-release)).
- `hrn update --restart-mcp` also restarts a shared `hrn mcp --http` server on the new build. It waits for
  the server's running calls to end, up to 30 minutes or `--mcp-wait`, and cuts none off. A server of
  v0.4.0 or earlier has to be restarted by hand once ([commands](docs/commands.md#hrn-update)).
- A tool call and its result carry the same `call_id` in the [exec protocol](docs/exec-protocol.md#event-hrn),
  `hrn show` data and the run record, on claude, codex and api, so a program can match results to calls
  that overlap.

### Changed

- `hrn show` exits 4 when there is no such run and 3 when its folder is there but its record cannot be
  read, so a script can tell them apart. Both exited 1 before, as every other failure still does
  ([commands](docs/commands.md)).

### Fixed

- Concurrent `hrn bot stats` and `hrn runs prune` calls no longer append duplicate rows to
  the experience ledger. Thanks to [@Lazarus-coder](https://github.com/Lazarus-coder)
  for the fix and regression tests ([#1219](https://github.com/cristiangirlea/harness/pull/1219)).
- `hrn update --file` installs an edited build over another edited build of the same commit again.
  Since the first release tag the two counted as the same, and backups carried the whole module
  version in their name instead of the short commit ([commands](docs/commands.md#hrn-update)).
- `hrn update` restarts only the watch of the user who runs it. Run with more rights, as under `sudo`,
  it stopped another user's watch and started it again as root; that watch is now left running and
  reported. A watch that ended during the update is not started again
  ([commands](docs/commands.md#hrn-update)).
- `hrn update` without a flag no longer replaces a newer build, such as one of `main`, with the newest
  release. It leaves that copy alone and says how to get another build; `--ref`, `--file` and
  `--rollback` still go back ([commands](docs/commands.md#hrn-update)).
- `hrn backends set` no longer drops the work map and plugin settings without a word when the saved
  preferences do not load. Over a file that is not valid it keeps the old text as
  `backends.unreadable.json` and says so; when the file cannot be read it refuses and changes
  nothing ([backends](docs/backends.md)).
- `hrn backends reset` follows the same rule. It used to delete a preferences file that did not load,
  a stray comma being enough, with the work map and plugin settings and without a word.
- Applying backend preferences on the watch page is refused when the saved ones could not be read.
  It could replace a valid file, leaving its text only in `backends.unreadable.json`
  ([watch](docs/watch.md)).
- On Windows publishing to an offline exchange no longer fails with "Access is denied" when another
  program, such as a scanner, has the exchange journal open for a moment: replacing the journal is
  retried for up to two seconds, as a batch record save is
  ([run records](docs/run-records.md#offline-exchange-records)).
- On Windows `hrn batch verify` no longer loses its receipt when it is canceled or runs out of time
  while saving it and another program, such as a scanner, has the unfinished file open
  ([run records](docs/run-records.md#batch-verification-receipts)).
- Large numbers in the structured answers of MCP servers and of the control server are kept as they
  were sent. hrn rounded those above 2^53, so an id could change by one, and a number such as `1e400`
  made the whole result fail. Numbers in text answers were never changed.
- The approval prompt, the run display and the watch page show the numbers in a tool call's arguments
  as they were sent. An id above 2^53 could be shown one off from the id the tool received.
- A resumed or continued api run keeps large numbers in saved tool calls as the model sent them. A
  tool could be called with an id one off, and a number such as `1e400` stopped the run.
- `git status` no longer lists a batch task's `hide` files as deleted while its agent runs, so an agent
  does not learn their names from it. If hrn is killed meanwhile, `hrn batch rm` refuses the worktree
  and says how to clear the marks that hide them ([batches](docs/batches.md)).
- `hrn retrieval compare` counts runs that report their tokens without usage details, as claude runs
  do. Such pairs were never comparable. A run without those details that timed out, was canceled or
  failed stays out, since its total may be partial ([retrieval pilot](docs/retrieval-pilot.md)).
- `hrn knowledge markdown` leaves out identifiers that the knowledge import refuses, such as `.env`,
  and names on stderr every entry the import would refuse. They used to come up one per import try
  ([commands](docs/commands.md)).
- On Windows `hrn update` and its rollback no longer give up when another program, such as a scanner,
  has `hrn.exe` open for a moment: a refused rename is tried again for up to three seconds
  ([commands](docs/commands.md#hrn-update)).
- Two `hrn update` runs, or an update and a rollback, no longer work on the same copy at once, which
  could delete the only copy of a build. The second waits up to ten seconds, then stops and changes
  nothing. An empty `.hrn-update.lock` stays beside the binary ([commands](docs/commands.md#hrn-update)).
- On the api backend an MCP tool's input schema reaches the model with its numbers as the server sent
  them. Large ones were rounded, and one such as `1e400` left the tool without parameters.
- `hrn retrieval compare` counts a run that ended `invalid_output` as a task that did not pass, where it
  used to stop. It still stops at a `limited` run, and now says that a usage limit ended it
  ([commands](docs/commands.md)).
- `hrn update` exits 1 when a copy cannot say its version, also with `--rollback` or `--dry-run`. It
  used to exit 0, and a copy that hung was skipped as if it were another program
  ([commands](docs/commands.md#hrn-update)).
- The Windows installer no longer gives up when another program, such as a scanner, has the download or
  `hrn.exe` open for a moment: it tries again for about three seconds.
- An agy run that timed out, was canceled or failed before its result no longer reports the tokens of its
  finished steps as the whole run; its usage is `missing`. The same goes for the sum of a run and an
  answer repair that was cut off, cost included ([run records](docs/run-records.md)).
- The index of `hrn watch` reads a finished run's record once and no longer on every refresh. For a viewer
  who may read only a few runs it used to read every record each time ([watch](docs/watch.md)).
- `hrn knowledge markdown` no longer stores plain words such as `error`, or a lone dash or digit, as
  identifiers. They used up an entry's 32 places, and a dash in a question could bring up unrelated
  entries ([commands](docs/commands.md)).
- `hrn a2a serve` reports a run that ended `invalid_output` as failed instead of answering HTTP 500
  ([commands](docs/commands.md)).

### Security

- The question before a write or a command shows the file that will really be written, the whole
  command, or every argument of an MCP tool. A long text is marked row by row and counted, and characters
  that hide or reorder text show as `�` ([permissions](docs/permissions.md)).
- The git commands hrn guards in batches, run records and hand-overs no longer run hooks that newer git
  versions read from the repository config. hrn refuses what it cannot turn off: a filter, merge driver
  or hook whose name is not valid UTF-8, and a conditional include in that config when it makes a task
  worktree ([permissions](docs/permissions.md)).

## [0.4.0] - 2026-12-22

### Added

- `hrn exec` takes `command_gate` on a task, so a supervising program can have that task's commands
  run through `adanext-exec`. `hello` lists the modes that can honour it per backend
  (`command_gate_modes`), and a task that cannot be gated is rejected instead of run without it
  ([exec protocol](docs/exec-protocol.md)).

### Changed

- `hrn plugin install` sends `GITHUB_TOKEN`, when it is set, with its request to GitHub's release
  API, as `hrn update` does, so installs are not held to the anonymous request limit. The token
  is not sent with the downloads, not printed and not passed to the plugin
  ([plugins](docs/plugins.md#plugins-in-hrn)).

### Fixed

- On Windows a first `hrn plugin install` of a plugin no longer fails with "Access is denied" when
  another program, such as a scanner, has the new executable open for a moment: it retries for up to
  two seconds. Replacing an installed plugin still fails at once while its file is in use.
- On Windows a save of the backend preferences (`hrn backends set`, the watch page) is less likely
  to be refused when several saves arrive at once on a busy machine: a save now waits random,
  growing times between tries, for up to three seconds, instead of retrying in step with the others.
- On Windows a command that starts at the moment the backend preferences are being saved, and finds
  their file missing, waits up to two seconds for the new one instead of running with the built-in
  defaults ([backends](docs/backends.md)).
- `hrn batch` no longer tries a claude or codex task with `command_gate` four times when its mode is
  not `yolo`: the gate refuses that mode every time, so the task now ends after one attempt instead of
  waiting about 35 seconds first.
- `hrn batch` refuses a spec with `command_gate` when it loads if claude or codex would have to plan
  (`plan`) or propose approaches (`retry_k` of 2 or more). The gate always refuses those two steps on
  these backends, so such a batch used to fail partway. End `retry` with `api`, or plan on `api`
  ([batches](docs/batches.md)).
- `hrn batch` no longer passes a task's model and effort to another backend when `retry_k` asks that
  backend for approaches.

### Security

- A claude run with `--gate` is refused when skills are on (`--skills`, or `--lean=false` without
  `--no-skills`), from `hrn run`, `hrn batch`, `hrn eval` and the MCP tools. Claude Code runs the
  commands embedded in a skill or command file itself, so they never reached `adanext-exec` and hrn
  did not notice. Skills are off by default
  ([permissions](docs/permissions.md#the-command-gate)).

## [0.3.0] - 2026-12-19

Changes merged before this file was kept are in [the comparison](https://github.com/cristiangirlea/harness/compare/v0.2.0...v0.3.0).

### Added

- [`hrn retrieval pack`](docs/retrieval-pack.md) checks Go excerpts from a pinned local
  `adamap` against the source bytes and index supplied by the host. It checks paths, line
  ranges and digests before showing the excerpts.
- `hrn a2a` offers a small local subset of Agent2Agent 1.0, behind a token in `HRN_A2A_TOKEN`:
  `hrn a2a` answers one fixture request on stdin, `hrn a2a serve RUN_ID` serves one run's state
  over HTTP on 127.0.0.1, and `hrn a2a ask [SSH_ALIAS]` sends text for one read-only review by
  Claude, locally or on another machine over SSH. It cannot submit or cancel tasks.
- `hrn mcp --http ADDR --token-file FILE` serves hrn's MCP tools over Streamable HTTP on loopback,
  so one process serves every session on a machine instead of one per session over stdio. Every
  request needs the bearer token; a non-loopback `Host` or `Origin` gets 403, and the shared server
  refuses `--allow-dangerous-runs`.
- Batches can plan before they implement: `plan` on a batch spec or task names a backend that
  writes each task's requirements and its tests first, committed as `<id>: plan`. Another backend
  then implements against that plan, cannot change the planned test files without failing the
  task, and retries start again from the plan. `hrn batch show` and `hrn flow` show the plan
  step; `"plan": {"off": true}` skips it for one task.
- `hrn backends` lists each remembered model limit under its backend ("Fable limit until …"),
  and the MCP `backends` tool returns them as `model_limits`. A limited run's `result.json` names
  the model in `limit_model` when the limit message names one.

### Changed

- `hrn mcp`'s `run` tool takes a relative `dir` under the server's `--dir`, as `batch` does,
  instead of under the folder the server process was started in. On Windows, in both tools, a
  rooted `dir` without a drive (`\repo`) goes on the `--dir` drive and a drive-relative one
  (`C:repo`) is refused.
- Runs, batch attempts, retries and continuations move to the partner backend when their plan has
  under 10% of a usage window left, instead of 5%. A run with a named backend (`-b`, or the MCP
  `backend` field) moves too and drops its named model; `--no-switch`, backends with named
  accounts and runs with retrieval on stay where they are.
- A `no_switch` batch attempt, such as an eval cell, is not started on a backend under 10%. The
  eval counts that cell as did not start: it is out of the pass rate, has no cost, is retried by
  `rerun_unstarted`, and an eval where no cell started exits non-zero.
- hrn and the server need Go 1.27.5 to build from source, instead of 1.26.11. On Windows and
  macOS, hrn's own HTTPS connections now trust the certificates in `SSL_CERT_FILE` or
  `SSL_CERT_DIR` when either is set, instead of the system's; `GODEBUG=x509sslcertoverrideplatform=0`
  goes back to the system's.

### Fixed

- A new run with retrieval on (`hrn run --retrieval`, the MCP `run` tool) is no longer moved to
  the partner backend when its own backend is at a remembered usage limit, where it lost its model
  and failed retrieval. With `--wait-limit` (`wait_limit`) it waits for its own backend's reset;
  otherwise it is not started and says why. `--no-switch` starts it there anyway.
- A usage limit that names a model ("You've hit your Fable limit") now holds back only work on
  that model, and unnamed work when the limited run named no model. Before, it held back the whole
  backend until the reset, so runs on its other models moved to the partner.
- Continuations, carry-ons after a limited result and batch tasks with a retrieval pin now wait
  for their own backend's reset under `--wait-limit` (`wait_limit`), instead of moving to a ready
  partner and being refused there. Without a wait they stop with a reason that names the pin and
  the limit. A `no_switch` batch task still goes on to its next retry entry.
- `hrn mcp --http` no longer ends a session that has a call running on it when the session's idle
  time passes, and the session cap ends the least recently used idle session before any busy one.
- `hrn exec` runs `api` on the local endpoint set with `hrn backends set --local-api`, as `hrn run`
  does. Before, it ignored the setting: without a key the start was rejected, and with
  `ANTHROPIC_API_KEY` or `ANTHROPIC_AUTH_TOKEN` set it ran on the key. Now such a start is rejected
  as `unavailable`, and the hello names the local endpoint or why it is not used. `--worker` is
  unchanged.
- On the codex backend, a command that codex declined or that failed before it started is no
  longer recorded as a successful tool result.
- On the codex backend, a gated command that its turn cut off before it finished, or that ended
  with any status other than completed, is now recorded as an error instead of a success; a
  cut-off call says it did not finish.
- On the codex backend, a file edit that its turn cut off before it finished, or that ended with
  any status other than completed, is now recorded as an error instead of a success; a cut-off
  edit says it did not finish.

### Security

- Builds use Go 1.27.5, which fixes GO-2026-7049, GO-2026-7051 and GO-2026-7052 in `net/http`.

## [0.2.0] - 2026-11-26

The first tagged release: 515 merged pull requests, listed in [the history up to v0.2.0](https://github.com/cristiangirlea/harness/commits/v0.2.0).

[Unreleased]: https://github.com/cristiangirlea/harness/compare/v0.4.0...HEAD
[0.4.0]: https://github.com/cristiangirlea/harness/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/cristiangirlea/harness/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/cristiangirlea/harness/releases/tag/v0.2.0
