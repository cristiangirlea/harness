# Contributing to hrn

[← README](README.md)

## Build from source

Use the Go version pinned in `go.mod` (currently 1.27.5):

```bash
git clone https://github.com/cristiangirlea/harness.git
cd harness
go build ./cmd/hrn
go test ./...
```

This produces `hrn` on Linux/macOS or `hrn.exe` on Windows. The Go code uses only the
standard library, with no third-party modules or separate runtime to install.

## Checks and pull requests

Read [AGENTS.md](AGENTS.md) for the complete checks, repository rules, and review/merge
requirements before changing code. Tests use fake API servers and helper processes;
do not make paid model calls as part of validation. A whole-package run of `internal/batch`
with `-count` runs its tests in up to four processes at once; set `HRN_TEST_SHARDS=1` to keep it in one.

The pull request template asks for the failure, change, evidence and review questions; closing fixes that change non-test Go code require an added or changed test, unless a maintainer applies the `no-repro` label.

CI tests pull requests and pushes to `main` on standard GitHub-hosted Linux and Windows
runners. Releases build on `ubuntu-latest`. These runners are free for public repositories;
both workflows skip their jobs if the repository is private. No self-hosted runner is needed.
Windows starts processes slowly, so its tests are dealt over three runners: `internal/batch`,
`scripts` and every other package (`scripts/test-parts.sh` names each one's packages, and its
test fails when a package is left out). The required `test (windows-latest)` check is a small
job that passes once every runner of `test` has passed.
A change that touches only documentation (top-level `*.md` except AGENTS.md, whose script
index `scripts/verify.sh` checks; `docs/**/*.md` except `docs/plugins.md`, whose examples a test
compares with its fixtures; `.png`, `.svg`, `.jpg`, `.jpeg`, `.gif` and `.webp` images under `docs/images/`; `server/README.md`;
`server/deploy/README.md`; the list and its tests are in `scripts/docs-only.sh`)
builds and tests nothing: CI's `changes` job decides, the `test` jobs still report with their
steps skipped and `test-windows` after them, and the other jobs are skipped except `privacy` and
`changelog`, which run on every change. Any other `.md` file counts as code.
A new `Fuzz*` target is added to both `ci.yml` and `.claude/skills/check/SKILL.md`, and every
action in the workflows is pinned to a full commit hash with its version in a comment;
`internal/archtest` fails otherwise.
CI also installs the pinned release of the first plugin, `hrn-search`, and calls it
(`scripts/plugin-pin.sh`, [The pinned plugin](docs/plugins.md#the-pinned-plugin)); it needs
network access to GitHub's releases, and it pins the release's bytes as well as its tag.
The `vuln` workflow runs a pinned `govulncheck` on both modules every Monday and on demand; CI
fetches the tool with `go run`, so it adds nothing to `go.mod`. It stays off pull requests, so an
advisory published overnight does not block unrelated work.
See [SECURITY.md](SECURITY.md) for the security boundaries and private vulnerability reports.

- **Standard library only.** No third-party Go modules, and Windows syscalls go through
  `syscall.NewLazyDLL`, not `x/sys`. The CLI backends are external programs, not
  dependencies.
- **Tests first, seen failing.** Process-spawning code is tested by re-running the test
  binary as a helper; the API loop against a fake SSE server; MCP over in-memory pipes.
- **One pull request per increment**, small enough to review, with the plan updated in its
  own Markdown-only PR once the increment has merged.

## Release development

Releases are cut by pushing a `v*` tag that matches `agent.Version` in
`internal/agent/agent.go`: the release workflow takes the notes from the version's
`## [X.Y.Z]` section of `CHANGELOG.md` (`scripts/release-notes`, which fails when the
section is missing or empty, or holds a link it cannot point at the tag), runs the tests,
builds with `.github/release.sh`, and publishes. CI's `changelog` job and `/check` run the
same notes check for the declared version, so a version bump needs its section. Tags
and releases are a maintainer's to create.
A pushed `v*` tag cannot be moved or deleted (a GitHub ruleset refuses it). A tag
on the wrong commit, or a release that needs a code fix, is followed by a new
version: bump `agent.Version` and tag again. A workflow that failed for another
reason can be re-run on the same tag.
Rulesets with no bypass protect `main` and `v*` tags. GitHub refuses direct pushes
to `main`, squash or rebase merges, merges with failing or missing checks, and
moved or deleted `v*` tags. In an emergency, a maintainer turns the ruleset off
in Settings > Rules and back on afterward.

For a local release dry run, use `bash .github/release.sh`. It writes static binaries
for Linux, macOS, and Windows (amd64 and arm64), plus `SHA256SUMS`, into `dist/`.
Running that script does not publish a release. Use Git Bash on Windows.
The install scripts depend on the asset names `.github/release.sh` produces.

## Layout

```
cmd/hrn/           CLI + terminal renderer (batch subcommands in batch.go)
internal/agent/    Backend interface, api loop + stdlib Messages client, one file per CLI adapter
internal/tools/    workspace-confined tool runtime + MCP tool adapter
internal/mcp/      MCP over stdio: JSON-RPC codec, Client, Server, config loader
internal/hrnmcp/   hrn's own MCP server (run, runs, show, backends)
internal/batch/    orchestrator: parallel worktrees, gates, retries, batch records
internal/eval/     a batch across a matrix of variants, scored per variant and per task
internal/report/   aggregation over run and batch records (hrn report; reused by eval)
internal/runlog/   run recording
internal/watch/    following records as they are written: hrn show -f, and hrn watch's page
internal/qr/       QR codes for hrn watch's phone links (byte mode, level M, versions 1-10)
internal/followup/ continuing a run: what the backend picks up, what it is handed
internal/limits/   plan usage limits: which backend takes over, the reset times in limits.json
internal/gc/       hrn gc: which worktrees are proven merged, and removing them
```

## Validation notes and work queue

The original implementation notes below describe the validation still outstanding
at that stage; they are not a current compatibility matrix.

The three layers from the original brief are all here: the agent core (`hrn run`), the
orchestrator (`hrn batch`, `hrn mcp`) and the scoring layer (`hrn eval`). What remains,
in the order it is worth taking:

1. **A real run of the `api` backend**, and with it **the context-editing measurement**.
   It is the only backend that has never spoken to its API. `scripts/api-check.sh` does
   both in one command once `ANTHROPIC_API_KEY` is set: a read-only run, a `--continue`
   of it, and one long task with context editing on and off, printed side by side with
   the server's reports of what it cleared. It makes paid API calls and records
   into a temporary `HRN_HOME`.

`PLAN.md` is the work queue and the decisions log: every increment so far, what was
deferred and why. It still calls the binary by its old name, `hx`, in entries written
before the rename.

The architecture test checks all Go imports, including tests and the server and contracts modules.
Run `bash scripts/archtest-baseline.sh origin/main` to compare the baseline and
review layer map changes against the base branch; pass a different base ref when needed.
