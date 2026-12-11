# hrn: run coding agents, keep every run, compare them

[![CI](https://github.com/cristiangirlea/harness/actions/workflows/ci.yml/badge.svg)](https://github.com/cristiangirlea/harness/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/cristiangirlea/harness)](https://github.com/cristiangirlea/harness/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

**hrn** is one Go binary that hands a coding task to an agent (Claude Code, Codex, Gemini,
opencode, agy, or its own Anthropic API loop), saves everything that happened, and lets you
watch it live, replay it, run several in parallel, and score agents against each other.
You can also [test whether a lesson from one run helps on other tasks](#test-a-lesson-from-a-run)
before giving it to future agents.

![The hrn watch index: runs grouped by purpose, a running batch, and the runs list](docs/images/watch-index.png)

## How a run works

```mermaid
flowchart TD
  you["You: hrn run, hrn batch, hrn eval"] --> hrn[hrn]
  peer["Another agent, through hrn's MCP tools"] --> hrn
  hrn --> pick{"Pick a backend from your enabled list"}
  pick --> api["hrn's API loop"]
  pick --> cli["Claude Code, Codex, Gemini, opencode, agy"]
  api --> place
  cli --> place
  place["Where it works: hrn run in your folder,<br/>a batch task in its own slot or worktree and branch"]
  place -.->|batch with a plan| plan["Plan stage: requirements and tests first"]
  plan -.-> work
  place --> work["The agent works: guarded environment, permission mode,<br/>with the command gate, shell commands through adanext-exec"]
  work -.->|usage limit reached| pick
  work --> gates["Gates in a batch or eval: your build and tests"]
  gates -.->|failed: retry or best-of-k| work
  work --> record[("Run record on your disk")]
  gates --> record
  record --> watch["hrn watch and hrn show: follow and replay"]
  record --> land["hrn batch diff and merge: land what passed"]
  record --> evals["hrn eval and eval diff: compare backends"]
  record --> knowledge["hrn knowledge propose and admit: lessons for later runs"]
```

1. **You give a task.** A prompt on the command line, a batch or eval spec, or a call from
   another agent through hrn's [MCP tools](docs/mcp.md): one server per session over stdio, or
   one shared server over HTTP.
2. **hrn picks a backend.** Its own API loop, or an agent CLI you already have installed and
   signed in to, from the backends you enabled. Each uses its own plan or credentials. When
   claude or codex has under 10% of a usage window left, hrn starts the run on a ready
   partner instead, and a run that hits its plan's usage limit is carried on by a partner.
3. **The agent works in a place of its own.** `hrn run` works in the folder you start it in. A
   batch gives each task a reusable slot or a fresh git worktree on its own branch, so parallel
   agents never step on each other. A batch can [plan first](docs/batches.md#a-plan-stage): a
   planner writes each task's requirements and tests, then the task's backend implements them.
4. **Commands are guarded.** Tokens and keys are left out of the agent's environment, and the
   [permission mode](docs/permissions.md#permission-modes) sets what it may run. With the
   [command gate](docs/permissions.md#the-command-gate) (`--gate`, on the api backend, or on
   claude or codex in `yolo` mode), every shell command goes through
   [adanext-exec](https://github.com/cristiangirlea/adanext-exec), which applies a policy and
   keeps an audit log.
5. **Gates check the result.** In a batch or eval, your build and tests run after the agent
   finishes. A failing gate can trigger a retry, or best-of-k attempts with different brief
   additions.
6. **Everything is recorded.** Prompts, tool calls, answers, tokens, cost and timing go to a run
   record on your disk, and a batch adds its execution events. The record stays local; the
   agent's own requests still go to its provider.
7. **You review, land and learn.** Follow a run live or replay it, merge the branches that passed,
   run the same task set across backends and models with `hrn eval` and diff the results, or turn
   a successful run into [project knowledge](#test-a-lesson-from-a-run) for later runs.

## Try it in a minute

You need Go 1.26.11 or later, and at least one backend. Install hrn, then see which backends
it can use:

```bash
go install github.com/cristiangirlea/harness/cmd/hrn@latest
hrn backends
```

Run a read-only task in one of your projects:

```bash
cd path/to/your/project
hrn run -b codex --mode readonly "Explain this project and its main entry points."
```

Open the dashboard in another terminal, then go to **http://127.0.0.1:8089**:

```bash
hrn watch
```

It shows runs started through hrn, as they happen. For a tour of the pages, see
[hrn watch and Ada, in pictures](docs/presentation.md).

Prefer the terminal? `hrn runs` lists recent runs, `hrn show <run-id>` replays one, and
`hrn show -f <run-id>` follows a run live.

Backend setup, with each agent's login and what it costs, is in [backends](docs/backends.md).
Updating an existing install is `hrn update`; see [hrn update](docs/commands.md#hrn-update).

## What you can do

- **Run and revisit tasks.** Save prompts, tool calls, answers and usage. Continue a run on the
  same backend, or hand it to another.
- **Watch progress.** A built-in local dashboard shows runs, batches and tool calls as they happen.
- **Split work across agents.** Run a batch in separate git worktrees, with build and test gates
  and retries. A batch can [plan first](docs/batches.md#a-plan-stage): one backend writes each
  task's requirements and tests, and the task's backend implements against them.
- **Stay within your plans.** When a run hits a plan's usage limit, or claude or codex has under
  10% of a usage window left, hrn starts or carries the run on with a ready partner backend
  ([usage limits](docs/backends.md#when-a-plans-usage-limit-is-reached)).
- **Compare results.** Evaluate backends and models against the same tasks and checks.
- **Connect through MCP.** Give the API loop any stdio MCP server's tools, or expose hrn itself
  as an MCP server so another agent can delegate work to it. One `hrn mcp --http` process on
  loopback can [serve every session](docs/mcp.md#one-server-for-every-session---http) on a machine.

The Go code uses only the standard library. Agent CLIs are optional external programs: install
the ones you want.

## Test a lesson from a run

Suppose an agent finds the fixture a repository's integration tests need. With the hrn control
service configured, `hrn knowledge propose` can draft a note from the successful run and cite
its source. You review the note and import it as a candidate. Then `hrn knowledge admit` runs
the same held-out tasks with the current and proposed project knowledge. It compares pass rates
and token use, activates a candidate that passes, and leaves an inconclusive result pending.
You can roll back to the previous version. [Project knowledge commands](docs/commands.md#project-knowledge)

In a separate retrieval pilot, Codex answered ten questions about a repository three times each,
with and without retrieved project notes (60 runs). Human review found all 30 answers correct
in each condition. Retrieval cut median model tokens per run by 44%. On the 12 runs where
retrieval supplied no guide to the answer, the median increase over the paired run without
retrieval was about 7%. [Pilot results](docs/retrieval-pilot-report.md)

## Status

The latest release is [v0.2.0](https://github.com/cristiangirlea/harness/releases/tag/v0.2.0)
(2026-11-26). Among the changes merged since then, listed under *Unreleased* in the
[changelog](CHANGELOG.md): the batch plan stage, the shared MCP server over HTTP, and a sooner
move to a partner backend, at under 10% of a usage window (was 5%). Open work is in
[the issues](https://github.com/cristiangirlea/harness/issues) and [PLAN.md](PLAN.md).

## Where it fits

hrn runs the coding agent and records its work in AdaNext. The technical brief walks through
how one agent hands work to another. In the engineering dossier, pages 4–10 follow a handoff
through review and recovery, and pages 14–18 cover the 60-run retrieval pilot.
[AdaNext engineering guides](https://github.com/cristiangirlea/adanext-guides)

| Repository | How it relates to hrn | Status |
|---|---|---|
| [hrn-evals](https://github.com/cristiangirlea/hrn-evals) | The eval suites hrn runs. Each suite is an `hrn eval` spec, and the diff between two runs is how a regression shows up. | In use, v0.1.0 |
| [harness](https://github.com/cristiangirlea/harness) (this repo) | The engine: runs, records, batches, evals, the dashboard. | In use |
| [adanext-exec](https://github.com/cristiangirlea/adanext-exec) | The gate agent shell commands go through: policy, limits, process-tree control and an audit log. With the [command gate](docs/permissions.md#the-command-gate) on, hrn runs the api, claude and codex backends' commands, and batch gates, through it. | In use, v0.1.0 |
| [adanext-map](https://github.com/cristiangirlea/adanext-map) | A code map for agents: exact symbols from SCIP indexes and a ranked repo map, as a CLI and MCP tools. hrn's `--mcp` can load it today; its README says hrn will hand the map to every backend it runs. | Slices 1–5 built, no release yet |
| [AdaNext OS](https://github.com/cristiangirlea/adanext-os) | The desktop workspace that runs an agent on a feature branch and brings back checked changes for review. | Developer preview, v0.1.0 |

## Choose your next step

| I want to… | Read |
|---|---|
| Find commands, flags and budgets | [Command reference](docs/commands.md) |
| Classify, extract or summarise a JSONL text stream | [Text feeds](docs/feed.md) |
| Choose a backend or continue a run | [Backends and continuation](docs/backends.md) |
| Understand what an agent is allowed to do | [Permissions and command guard](docs/permissions.md) |
| Connect hrn to an MCP host or tools | [MCP integration](docs/mcp.md) |
| Run parallel tasks and manage their branches | [Batches and worktree cleanup](docs/batches.md) |
| Reuse a few worktrees per repository instead of making new ones | [Reusable workspaces](docs/workspaces.md) |
| Use the dashboard, phone view or Ada bot | [Live dashboard and Ada](docs/watch.md) |
| See the dashboard and Ada in pictures | [hrn watch and Ada, in pictures](docs/presentation.md) |
| Score tasks or compare models | [Evaluations and reports](docs/evaluations.md) |
| Inspect or prune saved data | [Run records](docs/run-records.md) |
| Read command output from a script | [Versioned JSON outputs](docs/json-outputs.md) |
| Understand local and GitHub work in an owner-only watch map | [Work map](docs/work-map.md) |
| Integrate hrn with a supervising program | [Exec protocol](docs/exec-protocol.md) |
| Use or write a plugin, or import the plugin protocol's Go types | [Plugins](docs/plugins.md) |
| Plan how a part of hrn becomes a plugin and its own repository | [Repository extraction](docs/repository-extraction-spec.md) |
| Find, write or verify a kept script | [Kept scripts](docs/scripts.md) |

## Permissions and privacy

Start with `--mode readonly` and read the [backend-specific permission
modes](docs/permissions.md#permission-modes). The command guard is a guardrail, not an
operating-system sandbox, and the same mode does not mean identical permissions on every backend.

Run records can contain source code, prompts and tool output, so treat the records folder as
you would the code itself. The dashboard listens on loopback by default. `--lan` lets anyone on
the selected network read the records without a login. With `--public`, the page is reachable
beyond loopback only through a Cloudflare Tunnel and Access application that you set up; see
[watch exposure](docs/watch.md#behind-cloudflare-access). Security boundaries and how to report a
vulnerability are in [SECURITY.md](SECURITY.md).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for source builds, checks, the repository layout and
releases. [PLAN.md](PLAN.md) records the work queue and past decisions, and
[CHANGELOG.md](CHANGELOG.md) what changed in each release.

## License

[MIT](LICENSE).
