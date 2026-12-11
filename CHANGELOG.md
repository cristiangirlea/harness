# Changelog

All notable changes to this project are documented in this file. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project uses [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

Changes merged since v0.2.0, before this file was kept, are in [the comparison](https://github.com/cristiangirlea/harness/compare/v0.2.0...main).

### Added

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

### Fixed

- A new run with retrieval on (`hrn run --retrieval`, the MCP `run` tool) is no longer moved to
  the partner backend when its own backend is at a remembered usage limit, where it lost its model
  and failed retrieval. With `--wait-limit` (`wait_limit`) it waits for its own backend's reset;
  otherwise it is not started and says why. `--no-switch` starts it there anyway.

## [0.2.0] - 2026-11-26

The first tagged release: 515 merged pull requests, listed in [the history up to v0.2.0](https://github.com/cristiangirlea/harness/commits/v0.2.0).

[Unreleased]: https://github.com/cristiangirlea/harness/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/cristiangirlea/harness/releases/tag/v0.2.0
