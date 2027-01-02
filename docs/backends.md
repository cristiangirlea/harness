# Backends and continuing runs

[← README](../README.md)

## Backends

The status column preserves the original implementation notes. It is not a current
compatibility matrix for every CLI version; check your installed backend with `hrn backends`.

| Backend | Billing | How it runs | Status |
|---|---|---|---|
| `api` | per token | The harness's own loop: Messages API (streaming, adaptive thinking, prompt caching, server-side refusal fallbacks on `claude-opus-5`) + [built-in tools](permissions.md#api-tools) + MCP tools. Needs `ANTHROPIC_API_KEY` (or an OAuth `ANTHROPIC_AUTH_TOKEN`); `ANTHROPIC_BASE_URL` overrides the endpoint. | Every path is covered by tests against a fake API server; it has not yet run against the real API. |
| `claude` | your Claude subscription | `claude -p --output-format stream-json`. Found on PATH, `~/.local/bin`, npm, or the Claude desktop app's bundled build (that build needs its own `claude /login` first). | Verified end to end: `run`, `batch`, `eval`, and Claude Code delegating through `hrn mcp`. |
| `codex` | your ChatGPT subscription | `codex exec --json`. Found on PATH, npm, or the Codex desktop app's bundled build. | `run` and `--continue` (fork, and handing a claude run over) verified on codex-cli 0.155; not exercised by `batch` or `eval`. |
| `gemini` | your Google login | `gemini -o json` (single JSON result, no live stream). | Not yet run for real. |
| `opencode` | whatever opencode is configured with | `opencode run --format json`, prompt attached as a file. | `run` verified; not exercised by the later layers. |
| `agy` | your Antigravity plan (Google) | `agy --input-format stream-json --output-format stream-json`, the prompt as one stream-json event on stdin. Found on PATH or `%LOCALAPPDATA%\agy\bin` (Windows), or `~/.local/bin` elsewhere. | Parser tested against an anonymised agy 1.3.3 sample; `run` and `--continue` verified once each on agy 1.3.3 (2026-10-14); not exercised by `batch` or `eval`. |

"Verified" means a real agent did real work through that path and the result was checked
by hand, not that a test passed. Treat the unverified rows as drafts that need one run and
probably one fix.

Without preferences, the default backend is `api` when credentials exist, otherwise
`claude`, or the route table's row for the prompt's purpose, when one exists.

### Choosing which backends hrn may use

The [Backends card in hrn watch](watch.md#backends) can also change the enabled backends and default.

Set the enabled backends once for runs, MCP calls, batches, eval cells and judges,
and the supervisor protocol:

```bash
hrn backends set --only claude,codex --default claude
hrn backends
hrn backends reset
```

`set` validates names against the backends registered in this hrn binary and writes
`$HRN_HOME/backends.json` (normally `~/.hrn/backends.json`) atomically:

```json
{"enabled":["claude","codex"],"default":"claude"}
```

For a build that registers `agy`, use `--only claude,agy` instead. A name need not
be installed to be enabled, but it must be registered. `--default` is optional;
when supplied it must appear in `--only`. `set` replaces the backend preference while keeping the work map keys and plugin settings.
`reset` restores today's default backend selection while keeping the work map
keys and plugin settings. Over a file that is not valid, both keep the old text beside it as
`backends.unreadable.json`, say so on stderr and go on without those settings; when the file
cannot be read at all, they refuse and change nothing. A missing file or an empty enabled list with no default leaves all
backends enabled. A nonempty default without an enabled list is refused.

The same file accepts `work_map_repos`, `work_map_github` and `work_map_sessions` for the
[work map](work-map.md); GitHub collection and session collection default to enabled.

While it saves, hrn keeps an empty `.backends-saving-*` marker file beside `backends.json`. On
Windows `backends.json` is briefly absent while the new file is moved over the old one; a read
that finds it missing and sees a marker waits up to two seconds for the new file instead of
treating the preferences as unset. A marker left by a killed process is ignored after 15 seconds
and removed by the next save.

The configured default wins when installed; otherwise hrn chooses enabled `api`
when credentials exist, then the first installed enabled backend in preference
order. When none is installed it names the configured default, or else the first
enabled backend, so the run fails because that backend is not installed. Without
preferences the fallback is `claude`. `hrn backends` shows enabled/disabled, the
configured default (or the selected default when none is configured), availability
and remembered limits beside each backend. The MCP `backends` tool marks one default:
the backend a run without `backend` would use.

An explicit disabled backend is refused before execution (`hrn run` exits 2). So is
`hrn run --continue <id>` without `-b` when that run's backend is now disabled; the
refusal comes before a prompt is read from stdin.
Purpose routing ignores disabled rows with a warning and records no routing evidence;
`hrn route set` with a disabled backend saves the row and warns that runs ignore it.
Batch retry lists lose disabled entries while keeping their original order and
repetitions; a nonempty list with no enabled entries is refused.

At a usage limit the carry-on partner is the first other installed enabled backend
in preference order that passes the readiness and billing checks: one that is limited
too is passed over for the next. Under the plan policy, one that would bill per token
is passed over for the next. With no preference, the claude/codex pairing is unchanged.
With no ready enabled partner, the run stays limited.
Under the plan policy, automatic carry-on partners are limited to claude, codex and agy; gemini and opencode can still be run by name.
An opted-in local api endpoint comes after all of them (see
[A local model as the last partner](#a-local-model-as-the-last-partner)).
`--no-switch` disables switching to a carry-on partner. If its backend is still limited,
a retrieval-pinned carry-on waits for that backend's reset if `wait_limit` covers it,
or stays limited and names the pin and limit.

Agy runs with `GEMINI_API_KEY`, `GOOGLE_API_KEY`, and `GOOGLE_GENAI_USE_VERTEXAI` withheld, including with `--allow-dangerous` and `--inherit-env`, so it uses its plan login. The run names any it withheld (never the value).

The `agy` adapter sends one `{"event":"user","message":{"content":"..."}}` line on
stdin with `--input-format stream-json --output-format stream-json`, which selects
print mode without putting a long prompt in Windows' command line. The `antigravity`
IDE launcher is not the CLI. `-m` passes `--model` (use `agy models` to list IDs), and
all hrn effort levels pass through as `--effort`: low, medium, high, xhigh and max.
Usage comes from the result event; output tokens already include thinking tokens,
and input tokens exclude cache reads. When agy exits 0 without a result event (a
truncated stream), the run stays `ok` with the answer it streamed, its usage is marked
`missing`, and an info line says no result arrived; the counters are what the finished
(`DONE`) steps reported, if any, never an estimate. Usage is `missing` in the same way when agy
times out, is canceled or fails before its result. A requested model is retained, but marked as
reported only if an event names one.

| hrn mode | agy flags |
|---|---|
| `readonly` | `--mode plan` |
| `ask` | `--mode plan` (no interactive approval) |
| `auto` | `--mode accept-edits` |
| `yolo` | `--dangerously-skip-permissions` |

These are agy's permission modes; `plan` is not a filesystem sandbox.

By default, the `claude` backend uses the plan login. If Claude Code's init line reports an
`apiKeySource` other than `none`, hrn stops the worker as soon as that init line arrives
and ends the run with an error. Claude Code may already have sent its first request.
Older CLI versions that omit the field keep their existing behaviour.

### Context management

A long run carries every tool result, and the cap is 30 KB per result, so the
conversation reaches hundreds of thousands of tokens. The api backend therefore asks
the server to clear old tool results itself (`clear_tool_uses_20250919`). hrn still
uploads its whole history, which stays append-only; what the clearing changes is the
context the model is given, so it is the context window and the billed input that
shrink, not the request body. A clear invalidates the cached prefix from that point,
which is the trade: one cold turn for a smaller context afterwards. That balance has
not yet been measured against a real long run, so compare `cache_read_tokens` across
two runs before trusting it. If the API ever refuses the beta, the run says so and
retries once without it. `hrn run --no-context-edits` turns it off for good, as do the
`no_context_edits` field on a batch spec or task and the MCP `run` argument.

`hrn run --mask-tool-results N` (batch/MCP `mask_tool_results`) opts into request-only
masking for endpoints without server clearing; 0 is off and negative values are rejected.
It replaces server clearing, even without `no_context_edits`. Once there are at least
2N tool results, older results are replaced in steps of N by one-line notes, leaving
between N and 2N-1 newest results whole. Results of at most 256 bytes also stay whole.
Notes retain the tool summary, byte count and any `read_original` handle. Stored history,
`messages.json`, durable checkpoints and run events keep the full results. This option
has only been tested against the fake server. With `compact_window`, masking applies to the
outgoing view after compaction, including the view sent for the next summary.

Whatever the server reports about the edits it applied is recorded as an info event,
`server context management, turn N: {...}`, with the JSON exactly as it arrived: its
shape was not documented where this was written, so hrn keeps it rather than guessing at
it. Nothing about it goes back into the history.

### What a run loads

Every run on claude or codex is lean unless it says `--lean=false` (`"lean": false` in a
batch or eval spec or task, or on the MCP `run` tool; a task's `false` wins over a spec's
`true`). Lean means the worker starts with the MCP servers its task names and nothing else:
the run's `--mcp` files, `~/.hrn/mcp.json`, or a batch or eval task's `mcp` list. A task that
names none gets none, on every backend. A record keeps `lean` as written: absent when the run
did not set it (the default applied), `false` or `true` when it did. Records from before lean
was the default load unchanged; one without `lean` now reads as lean, which only matters if it
is continued.

**claude.** A lean worker gets `--strict-mcp-config`, so none of your user-scope servers, the
project's `.mcp.json`, plugin servers or claude.ai connectors start, and
`--disable-slash-commands`, so no skills or slash commands load. `--skills` (`"skills": true`)
keeps the skills in a lean run (codex, gemini, opencode and agy report `skills` as not
enforced); `--lean=false` drops both flags and loads everything. Every
setting source still loads: your `~/.claude/CLAUDE.md` and rules, the repository's `CLAUDE.md`
and `.claude/rules`, your hooks and permission rules, and your subscription login. hrn's guard
is the same either way: its `--disallowedTools` rules are command-line flags, not settings.
Claude Code's `--bare` is not used: it logs in only with `ANTHROPIC_API_KEY` or an
`apiKeyHelper`, never the subscription.

**codex.** In a lean run, hrn reads server names from `$CODEX_HOME/config.toml`
(or `~/.codex/config.toml`) and `.codex/config.toml` files from the project root to the
run directory. It disables project servers by name only when the home config marks the
project root trusted. It recognizes table headers, inline server tables and dotted keys;
the top-level inline `mcp_servers = { ... }` form is not supported;
header-like text inside multiline strings is ignored. Codex only loads a project config when
it trusts the project. A server provided by a codex plugin can still start. A config server
whose name is not a bare key (letters, digits, `_` and `-`) cannot be disabled by name and
stays loaded. `--lean=false` leaves config servers enabled; settings and login still load.

The run's `--mcp` files (Claude Code's `.mcp.json` format) reach codex as `-c` overrides
on any run. Project server names are checked for collisions even when untrusted. A server
from a `--mcp` file that matches a codex config server is refused, naming the file, because
codex would merge their settings; a colliding server in the home MCP file is skipped with a
warning. A server in a command-line `--mcp` file whose name is not a bare key is refused;
one in the home MCP file is skipped with a warning. For a URL server,
`Authorization: Bearer ${VAR}` maps to `bearer_token_env_var` without putting the token on
the command line; the variable must reach codex's environment. Other headers are refused,
as is `"type": "sse"`: codex speaks streamable HTTP. On Windows, a `.cmd` or `.bat` codex
shim is refused if a `-c` value contains cmd.exe-sensitive characters; install codex as an
exe to use those values safely.
In server `command`, `args`, `url` and `env`, `${VAR}` expands from the guarded CLI environment;
a withheld or guard-added variable expands to empty (or its specified default). With
`--allow-dangerous`, expansion uses hrn's environment as before. Environment values never go on the command line, where the process list
and the run's start line would show them: hrn sets them in codex's own environment and names
them in `mcp_servers.<name>.env_vars`, which codex passes on to the server. They pass hrn's
guard like the rest of that environment: on a guarded codex run, server secret env such as
`GITHUB_TOKEN` is withheld, so those servers need `--allow-dangerous` or a login of their own.
A server cannot set `GIT_CONFIG_*` variables because they conflict with the git guard; other
guard variables keep the guard's values.
Two servers that set one variable to different values are refused, since codex has one
environment for all of them, and so is a server variable that codex's own environment already
holds with another value, since codex itself would run with it. A server's `env` cannot set
`CODEX_HOME`, even to hrn's current value, so codex uses the same home hrn reads.
Values in `env` are kept off
the command line, not from the agent: codex's shell commands can read them. A server's
`command`, `args` and `url` are on codex's command line, where the process list shows them;
the run's start line shows them as `<hidden>`.

gemini, opencode and agy load what they always load; they say `lean: not enforced` only when
a run asks for lean explicitly, and the api loop never reads a CLI's settings.

To add back what a task needs, name it: put the server in an MCP config and pass it with
`--mcp` (or the task's `mcp` list), add `--skills` for a claude task that needs skills, or run
with `--lean=false` to load everything as your CLI is set up.

Loading `CLAUDE.local.md` under lean was not checked against Claude Code 2.1.284.
To check it, put a unique harmless instruction in `CLAUDE.local.md` in a temporary
repository, then compare `hrn run -b claude --lean=false` with a default run using the same
prompt that exercises that instruction. These runs use your Claude plan; record the
Claude Code version and whether each run follows the instruction.

Measured on 2026-10-13, when lean meant `--strict-mcp-config` alone (Claude Code 2.1.284, claude-sonnet-5-5, a developer's own setup, one
read-only question on this repository, two runs each; `context_tokens` is the context of the
last turn):

| Run | `context_tokens` | `cache_read_tokens` | `cache_write_tokens` | Turns |
|---|---:|---:|---:|---:|
| default | 61,617 | 88,349 | 34,724 | 2 |
| default | 61,874 | 98,866 | 24,721 | 2 |
| lean | 55,150 | 92,042 | 17,997 | 2 |
| lean, `--compact-window 200000` | 55,051 | 92,043 | 17,898 | 2 |

Lean took about 6.6K tokens (11%) off the context; the rest is the system prompt, built-in
tools, and the settings, rules and skills lean now keeps. Claude Code already defers most
MCP tool definitions until a tool is searched for, so the saving depends on how many
servers you have and grows with every turn of a long run. The compaction window does
nothing on a run this small; it accepted the value (`--autocompact 200000` in the
recorded command line) and the run succeeded.

Before #204, lean also passed `--setting-sources project`, which kept the user's
`CLAUDE.md`, rules, plugins and skills out as well; workers then lost the user's own rules,
which is why it was dropped.

### A clean environment for CLI workers

claude, codex, gemini, opencode and agy start from an allowlisted environment, not
yours as a whole (#411). They get:

- the shell, the user and the terminal: `HOME`, `USER`/`USERNAME`, `LOGNAME`, `PATH`,
  `SHELL`, `TERM`, `COLORTERM`, `LANG`, `LC_*`, `TZ`, `TMP`/`TEMP`/`TMPDIR` and the
  `XDG_*` directories;
- the proxies (`HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY`, `ALL_PROXY`, any case) and the
  certificates they need (`SSL_CERT_FILE`, `SSL_CERT_DIR`, `NODE_EXTRA_CA_CERTS`);
- where each CLI keeps its login and settings (`CLAUDE_CONFIG_DIR`, `CODEX_HOME`,
  `GEMINI_CLI_HOME`, `OPENCODE_CONFIG`, `OPENCODE_CONFIG_DIR`), and claude's plan login
  `CLAUDE_CODE_OAUTH_TOKEN`, for claude only;
- for gemini only, which Cloud project and sign-in route it uses (`GOOGLE_CLOUD_PROJECT`,
  `GOOGLE_CLOUD_QUOTA_PROJECT`, `GOOGLE_CLOUD_LOCATION`, `GOOGLE_GENAI_USE_VERTEXAI`,
  `GOOGLE_GENAI_USE_GCA`, and the service-account file `GOOGLE_APPLICATION_CREDENTIALS`,
  which the guard still withholds, so it reaches gemini only with `--allow-dangerous`);
- for agy only, which account and Cloud project it signs in with and where it keeps its
  state (`AGY_ACCOUNT`, `AGY_ADC_AUTH`, `ANTIGRAVITY_GEMINI_DIR`, `ANTIGRAVITY_APP_DATA_DIR`,
  `GOOGLE_CLOUD_PROJECT`, `GOOGLE_CLOUD_QUOTA_PROJECT`, `GOOGLE_CLOUD_LOCATION`,
  `GOOGLE_CLOUD_REGION`, `GOOGLE_GENAI_USE_ENTERPRISE`, and
  `GOOGLE_APPLICATION_CREDENTIALS`, which the guard still withholds); its Google sign-in
  itself is on disk;
- where the usual toolchains are (`GOPATH`, `GOROOT`, `GOCACHE`, `GOMODCACHE`,
  `GOTOOLCHAIN`, `GOPROXY`, `GOPRIVATE`, `GONOSUMDB`, `GOFLAGS`, `JAVA_HOME`,
  `CARGO_HOME`, `RUSTUP_HOME`, `NVM_DIR`, `PNPM_HOME`, `BUN_INSTALL`, `VIRTUAL_ENV`,
  `PYENV_ROOT`, `ANDROID_HOME`, `ANDROID_SDK_ROOT`), Git Credential Manager's `GCM_*`
  settings and hrn's own `HRN_*`;
- on Windows also what nothing starts without and where programs find their files:
  `SystemRoot`, `windir`, `SystemDrive`, `ComSpec`, `PATHEXT`, `APPDATA`,
  `LOCALAPPDATA`, `USERPROFILE`, `HOMEDRIVE`, `HOMEPATH`, the `ProgramFiles`,
  `CommonProgramFiles` and `ProgramData` family, `ALLUSERSPROFILE`, `PUBLIC`, `OS`,
  `COMPUTERNAME`, `USERDOMAIN`, `PROCESSOR_ARCHITECTURE`, `NUMBER_OF_PROCESSORS`,
  `PSModulePath` and `CLAUDE_CODE_GIT_BASH_PATH`.

A declared claude provider adds its [per-target names](#provider-for-the-claude-cli)
to the allowlist.

Anything else stays out: `GH_*`, `GIT_CONFIG_GLOBAL` and your own `GIT_CONFIG_*`
entries, `SSH_AUTH_SOCK`, a `DATABASE_URL`, editor and tool settings. A name that says it
holds a secret ([the guard's patterns](permissions.md#the-guard-for-every-backend))
stays out even when it matches the list, and so do hrn's own addresses and key files
(`HRN_*_URL*`, `HRN_*KEY_FILE`); a `GCM_*` name that says secret stays out too. Proxy
URLs (`HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`, `GCM_HTTP_PROXY` and each entry of
`GOPROXY`) pass without a user and password. `ANTHROPIC_API_KEY` never reaches a CLI, with
`--inherit-env` either: the api backend uses that key in-process, and the CLIs log in on
their own. A codex run refuses an `--mcp` server whose env sets it, since the server would
start without it. The guard still applies on top. The run's
info events say `environment: sanitized, N variables dropped`, never which; under the guard
its line names the secret-looking ones, as it always has, and with `--allow-dangerous` the
line only counts them, so a CLI that logs in with a key says why it cannot.

MCP servers set up in a CLI's own config that expand `${VAR}` from the environment now see
only the allowlisted variables, unless the run has `--inherit-env`.

The allowlist changes only the environment: a claude worker still loads your
`~/.claude` CLAUDE.md, rules, plugins and skills as before, and its MCP servers follow
[what a run loads](#what-a-run-loads).

`--inherit-env` (spec or task field `inherit_env`, MCP `run` argument of the same name,
recorded in `task.json`) turns all of this off: the CLI gets your environment as before.
Use it for a repository whose
installs or tests need something from your environment, a package registry token or a
database address. The guard still applies, so a secret-looking token stays withheld
without `--allow-dangerous` as well. An hrn inside a guarded run refuses `inherit_env`, like
`allow_dangerous`. The api backend does not start a CLI, so the option
changes nothing there.

### Egress hosts per backend

With `--egress`, a CLI's proxy allows the run's own hosts and the backend's below, its
model and login hosts (`egressDefaults` in `internal/agent/egress.go`). Every list is
**unmeasured**: no real proxied run has confirmed it yet, so a run may need more; the run's
`egress: refused` events name what to add.

Node reads `NODE_USE_ENV_PROXY` from 24.5 and 22.21 on; an older Node ignores it, and its
CLI then goes around the proxy without a sign.

| Backend | Hosts added | Proxy variables read through |
|---|---|---|
| claude | `api.anthropic.com` | Node, so `NODE_USE_ENV_PROXY=1` is set |
| codex | `chatgpt.com`, `api.openai.com`, `auth.openai.com` | its own client |
| gemini | none yet | Node, so `NODE_USE_ENV_PROXY=1` is set |
| agy, opencode | none yet | their own clients |

See [Egress allowlist](permissions.md#egress-allowlist-advisory) for what the proxy does
and does not stop.

### Compaction window

Claude Code compacts a conversation (summarises its history into one message) when the
context nears the model's window. On a 1M-token model that is only at about 967K tokens, so a
long run carries 300-400K tokens of context into every turn well before it compacts, and
each of those turns reads them back from the cache. `compact_window` sets the threshold
instead: `hrn run --compact-window 200000`, or `"compact_window": 200000` on a batch or eval
spec or task (a quoted `"200000"` works too). The MCP `run` tool advertises a string:
`"compact_window": "200000"` or `"compact_window": "auto"`; it also accepts unquoted integers
for existing callers. The shared option accepts integers from 20480 to 1000000, or `"auto"`.
Backend limits are checked before a run starts: claude requires at least 100000 and passes
`claude --autocompact <value>`; `auto` keeps Claude Code's own choice. Unset, nothing is passed.

The api backend enforces numeric thresholds of at least 20480 tokens, reserving room for
a 4096-token summary. Leave the largest expected tool output plus another 4096 tokens between
the threshold and the model's context window: the tool results and continuation prompt still
have to fit in the summary request. For example, a 64K-token model with tool output up to 8K
tokens has room with `hrn run -b api --compact-window 32000`. Unset, requests behave as before. `auto` still emits
`compact_window: not enforced by the api backend`, since hrn cannot discover the model's window.

After a tool turn's results are appended and all durable operations are confirmed, api
compacts when the last reported context (input plus cache reads and writes) reaches the
threshold. It calls the same client and model with the same system prompt and tool
definitions, `tool_choice: none` and `max_tokens: 4096`, asking for the task, success checks,
completed files and commands, findings, failed approaches and next steps. The continuation
prompt is appended as a text block to the last user message containing the tool results.
Summary generation disables thinking, output configuration and top-level history caching
to leave the 4096 tokens for continuation text without caching a history no later call reads.
Its usage and estimated cost count toward the run's totals, and reaching `max_cost` prevents
another summary call. A failed, empty or incomplete summary emits an error and leaves the
outgoing view unchanged. Another attempt waits until the reported context has grown by at
least 4096 tokens from the failed attempt; a later context-length error still ends the run as before.

On success, the next request starts with one user message containing the current run's task
prompt and a `<continuation_summary>` block, followed by only the history accumulated after
that summary. Each later compaction summarizes this current view. Stored history,
`messages.json` and transcripts stay whole. Summary calls emit `usage`, then a `compaction`
event with trigger `compact_window` and the prior context token count, then an info event
prefixed `compaction summary: ` with the summary text. Durable checkpoints add `compaction_k` (the number
of history messages summarized), `compaction_summary` and `compaction_failed_context` (the
context at the last failed attempt), all omitted when unset, so recovery rebuilds the same
outgoing request and retry boundary. Summary requests also persist intent and completion; an
unresolved intent after a crash requires recovery rather than repeating a potentially billed
call. A returned summary error is saved and the run continues with its existing outgoing view.
A continuation of a finished run (`continue_run_id`,
`hrn run --continue`, or `resumeMessages`) starts from the full saved history and compacts
again after a tool turn reaches the threshold. In a continued run, the prompt in the compacted
message is the follow-up prompt; the original task survives only inside the summary. The
continuation's full history can already exceed the model's window before compaction can act,
so its first request may fail. This has only been tested against the fake server.

The trade: every compaction is one expensive turn (the whole history is read to write the
summary), and the summary loses detail the model may later want (exact error text, a file
it read early). A lower window means smaller turns and more compactions. Set it for long
runs whose early history matters little; leave it unset for short ones, which never reach
it anyway. codex, gemini, opencode and agy say `compact_window: not enforced`.

### Codex cost estimates

Codex costs are list-price estimates from the OpenAI table in
`internal/agent/prices_openai.go`, never a bill or subscription charge. The table
records its source URL and date and uses standard short-context rates; service
tiers, long-context rates and regional uplifts are not represented. Reported input
includes cached input: cache reads use the cached-input rate (0.1x input for an
entry without one), the remaining input uses the input rate, and output uses the
output rate.

The model the run asked for (`-m` or the routing table) selects the price, with
a `-YYYYMMDD` or `@YYYYMMDD` snapshot suffix stripped as in the Claude table, and
OpenAI's `-YYYY-MM-DD` suffix stripped too. The adapter records no
CLI default model: a run with neither keeps cost marked `missing`, as does an
unknown model or missing usage. `gpt-6-sol`
is omitted because the pricing page fetched on 2026-10-15 did not list it.
Known models with reported usage carry `cost_is_estimate` and an `estimated`
usage cost status, including an explicitly reported zero.

### Continuing a run

A finished run can be picked up where it stopped, on the backend that ran it or on
another one:

```bash
hrn run --continue 20260921-095628-f18a6d "now fix the failing test"
hrn run --continue 20260921-095628-f18a6d -b codex "review what claude just did"
```

The follow-up is a new run whose `task.json` says which run it continues, so a
conversation is a chain of runs. It inherits the earlier run's backend, workspace,
mode and declared purpose unless you pass those flags (or, for the purpose, a
`Purpose:` header), and its model only from runs on the same backend: a
claude model name means nothing to codex. The MCP `run` tool takes the same thing as
`continue_run_id`.
Lean is not inherited: a follow-up is lean by default whatever the earlier run was, so pass
`--lean=false` (or `"lean": false` on the MCP tool) again to load everything.
If the run whose session is continued had `lean: false`, or no `lean` field and started before lean
became the default (2026-10-19), a lean follow-up says so; a fresh hand-over does not.

If the run whose conversation or session is carried on recorded more than 150,000
tokens of context at its last turn, hrn warns with its run id and context size and
suggests a fresh run with a short hand-over. This may be the named run or an earlier
run in the chain on the same backend; a transcript-only hand-over to another backend
gets no warning.
The CLI shows the warning before starting: as an info line in plain mode, on stderr
with `--json`; the MCP tool includes it in its answer and `hrn exec` in the `accepted`
frame's notes, and every path records it once as an info event in the new run. Continuing is still allowed. Unknown
context sizes and sizes at or below the threshold produce no warning.

#### A fresh hand-over

A codex run continued on codex uses a fresh hand-over by default. Pass `--resume` (or explicit `fresh: false` over MCP or exec) to pick up the saved session. Claude and agy keep their existing defaults.

When to pick which: a measured three-phase chain (implement, review, fix; hrn-evals
`results/2026-11-04-fresh-handover.md`) passed equally both ways, and the fresh hand-over carried
14-18% less context into its last phase, but total usage was about even at that length, since a
fresh phase re-reads what it needs. Continue the session for a short chain whose next step leans
on the reasoning just done; take a fresh hand-over once a chain is long, its context is large
(hrn warns past 150,000 tokens), or the next phase needs only the record of what was done.

A fresh hand-over inherits the latest retrieval pin's mode, tenant, project, model,
revision and version when retrieval options are omitted. The retrieval server checks
that exact version when the run starts; a disabled or missing version fails retrieval.
A caller-supplied retrieval revision must match the pin. To use the active version,
pass `--retrieval-refresh` (MCP or exec `retrieval_refresh: true`): it keeps the scope,
uses the caller's revision if supplied or the pinned revision otherwise, and records
the refresh. Refresh requires a fresh continuation and an existing pin. The retrieval
revision is the caller's retrieval scope, not the workspace's Git HEAD.

`--fresh` with `--continue` (MCP `fresh: true` beside `continue_run_id`, `hrn exec`'s
`fresh` in `start`) starts a new session instead: nothing any run saved is picked up,
not a claude or codex fork, not agy's `--conversation`, not an api `messages.json`,
on the same backend or another, and no context warning applies. It is for a phase
boundary (implementation, then review, then fixes) where the next step needs a short
brief, not the whole earlier context:

```bash
hrn run --continue 20260921-095628-f18a6d --fresh "review the parser change"
```

The new run inherits backend, workspace, mode and model as an ordinary follow-up
does, and its prompt is yours preceded by a hand-over that hrn builds from the
earlier run's record, with no model call: that run's task (up to 6 KiB), its
status and error, its final answer (up to 6 KiB), the workspace's changes as a
`git diff --stat` plus untracked files when it is a git repository (against the
batch's base commit for a batch attempt, otherwise against `HEAD`, so only what is
uncommitted), and for a batch attempt its gate results. git runs there with the
repository's fsmonitor, filter drivers, external diff drivers and textconv turned off,
since the earlier run could have set them to any command, and with `GIT_NO_LAZY_FETCH=1`,
so a partial clone fetches no missing object from its remote (the diff then fails and
says so); files under a filter (git lfs) may then show as changed. The whole is capped at
16 KiB, cut from the end with a note saying so; a fact the record lacks is said to
be missing. It describes only the run named, not the turns before it, and points to
the full record (`hrn show <id>`). As with a transcript, it is saved as `handoff.md`
and quoted line by line. The record keeps `continues` and adds `continue_route:
"fresh_handover"`, and a later follow-up, on any backend, never looks back past that run:
no session or conversation before it is picked up, handed over or measured for the
warning. For other continuations, or with `--resume`, `--continue` picks up the saved session when possible: prefer it when
the next step needs the earlier session's reasoning or tool results.

What the backend carries on from:

| Backend | Saves | A follow-up on it |
|---|---|---|
| `api` | its message history, `messages.json` | resumes that conversation |
| `claude` | the session id the CLI reports | `--resume <id> --fork-session` |
| `codex` | the thread id the CLI reports | `codex exec … fork <id>` |
| `agy` | the conversation id the CLI reports | `--conversation <id>` (resumes in place) |
| `gemini`, `opencode` | nothing yet | starts a new session |

A follow-up looks back along the chain for the latest run on its own backend that saved
something, carries on from that, and is handed the turns after it as a transcript at the
top of its prompt: each turn's request and final answer, not the tool calls or the
reasoning, oldest turns left out first past 32 KiB. With nothing saved in the chain it
starts fresh and gets the whole chain that way. So claude → codex → claude works: codex
starts fresh with claude's turn, and claude then forks its own session and is told only
what codex did. The run records the prompt as you typed it; what went before it is saved
beside the run as `handoff.md`, and the run's first info lines say what was picked up.

A claude or codex session is forked, never resumed in place, so every run keeps a session of its own
that nothing appends to later, and continuing the same run twice gives two separate
branches, the way api runs do. `hrn show` prints the session id, so a run can also be
opened by hand: `claude --resume <id>` from the run's workspace, or `codex resume <id>`.
A session is only forked in the workspace it ran in: claude finds a session from the
directory it started in, and the session refers to that workspace's files.

agy uses the same continuation hook but resumes the saved conversation in place:
continuing the same run twice appends to that conversation instead of creating two
branches. Its session capability is `resume`, and the continuation note says
`resuming`. Only one hrn run at a time may continue an agy conversation: a second
`--continue` (or MCP `run` with `continue_run_id`) on the same conversation is refused
while the first runs. The lock is a file under `$HRN_HOME/locks`, held by the running hrn
process and dropped by the OS when it ends, even in a crash; the file itself stays.
Continuing a run that is not the newest on its conversation is allowed, with a note
naming the later run: the conversation already holds that run's turns, so the agent
sees them too. `--fresh` starts a new conversation instead.

Except for the codex fresh default, continuing on the same backend refuses rather than quietly starting over when that
backend saved nothing: a run from before session ids were recorded, a gemini run, or an
api history that ended on a tool call the model never got an answer for, which the API
refuses to resume from. Batch attempts save their conversations too, so a failed attempt
can be picked up by hand.

A retrieval pin stays with the backend that recorded it. A continuation on another
backend is refused when retrieval is omitted or enabled. Pass `--retrieval off` (MCP
`retrieval: "off"`) explicitly to hand the transcript over without retrieval. Exec
does not accept retrieval options, so it cannot switch backends while a pin exists.
A refresh does not override this refusal.

Thinking blocks belong to the model that produced them. Continuing an api conversation
on a different model is allowed and warned about: the API serves it without the earlier
thinking.

### When a plan's usage limit is reached

Without preferences, the claude and codex CLIs stand in for each other at subscription
usage limits. With preferences, the partner follows the enabled list described above.
A run that ends because its CLI said the limit was reached ("You've hit your
session limit · resets 10:10pm (Europe/Bucharest)", "You've hit your usage limit ... try
again at Oct 16th, 2026 3:29 PM", or agy's `AGY_ERROR` object with status
`RESOURCE_EXHAUSTED` and error code 429, its reset read from "Resets in 167h4m51s") is
`limited`, not `error`, and its result keeps the time the limit lifts as `limit_resets` when
the message gives one. Then:

- The partner carries it on, once, as a follow-up run (see above): a new record that
  continues the limited one, with the transcript handed over, the same workspace and
  mode. A model is never carried from one backend to the other: the new backend runs the
  model chosen for it earlier in the same chain, as any follow-up does, or its default. `hrn run` and the MCP `run` tool answer
  with that run; the MCP result names the limited one as `limited_run_id`.
  Cancellation before a carry-on is planned stops it without creating another run
  record, including in a batch.
- The reset time is kept in `~/.hrn/limits.json`. Until it passes, a run, a batch
  attempt or a retry meant for that backend starts on the other one, and its transcript
  says why. A `--continue` follows the same rule. `hrn backends` (and the MCP `backends`
  tool) lists active plan and model limits under each backend, including backends with no partner
  (agy without preferences). The MCP tool reports `model_limits` with the model, reset time
  (`until`) and account name when present. A limit can lift early (codex sells credits), and
  deleting the file forgets it.
  A limit that names a model (such as "hit your Fable limit") holds back only work on that model,
  and unnamed work only when the limited run named no model.
- Before a limit is reached, the plan quota that `hrn backends` shows is weighed too. When
  a current 5h or weekly window of claude or codex has less than 10% left, a run, a batch
  attempt, a retry or a `--continue` meant for it starts on its partner, and the run's
  info event (a batch's `switch` event) names the window and how much is left. Nothing
  moves when the partner is not ready, or is itself under 10% in a window: the run stays
  and the info event says why. A window with no report, or whose reset has passed (shown
  as stale), never moves a run. A backend with named accounts keeps choosing among them
  by `account_reserve_percent` (below) instead.
- A backend named for the run (`-b`, the MCP `backend` field) moves the same way, so the
  last 10% of a plan is kept rather than spent on a run that may stop at the limit; the
  model it was given belongs to that backend and is dropped. `--no-switch` keeps a run on
  its backend. A run or batch with retrieval on, or a continuation of a run with a
  retrieval pin, stays, since its knowledge version is bound to the backend and model
  and a move would break the pin ("running on codex to keep its retrieval pin"). A reset
  further off than its window can last (6 hours for the 5h window, 8 days for the weekly
  one) is taken as a misread figure and ignored.
- A new run with retrieval on is not moved at a remembered limit either. With
  `--wait-limit` (field `wait_limit`) it waits for that backend's own reset, never the
  partner's sooner one. Without one, or when the reset is further off, it is not started
  and says why ("codex is at its usage limit until ...; staying on codex to keep its
  retrieval pin; not started"). `--no-switch` (field `no_switch`) starts it there anyway,
  for a limit that may have lifted. Pinned continuations and batch tasks with retrieval on
  also wait for their own backend's reset if `wait_limit` covers it, or stop and name the
  pin and limit. A pinned continuation that names or resumes a specific account waits for that account.
- Under the plan policy, nothing moves automatically to `api`, which is billed per token, unless its endpoint is
  opted in as local (below). Without preferences, gemini, opencode and agy are not partners either.
  Under the plan policy, with a preference, the enabled installed plan backends stand in,
  in preference order, past any that is limited too. If no enabled
  partner is installed, or every one is limited, the run stays `limited` and says so.
- `--wait-limit D` (field `wait_limit`, default 0) waits instead, when every eligible
  backend (the run's and its partner's, or only the run's with `--no-switch` or no partner)
  is limited: for the soonest reset that `limits.json` remembers, if it is within D, then
  the run starts once on that backend. A run that would start on a limited backend waits
  before it starts; a run that ends `limited` waits and is carried on by a follow-up run, as
  above, on the backend that reset. With `--no-switch`, or with `--account` or
  `--continue` on a run without a retrieval pin, any wait comes after a limited result. With
  `--no-switch` or `--account` that wait is only for the run's own backend and account,
  never another account's or the partner's sooner reset. A run with a retrieval pin waits
  only for its own backend, since the pin cannot move to the partner.
  D bounds all of a run's waits together, the one before the start and the one after a
  limited result: the bound is a deadline set at the first wait, so the agent's own working
  time between two waits counts against it too. A later wait gets only what is left (a 1h
  start wait under `--wait-limit 2h` followed by a 1h run leaves nothing for a wait after a
  limited result), and once it is spent nothing waits again. The waits do not count against
  `timeout`, which bounds each agent run. Every wait lasts 30 seconds past the reset, since CLIs report
  resets to the minute; those 30 seconds count against D too. After the wait the
  preferences are read again: a backend disabled meanwhile, an account no longer declared,
  or a backend that would now bill per token is not started (a new run exits with the
  reason, a carry-on is not made and the run stays `limited`).
  The wait is shown as it starts (stderr, MCP progress)
  and recorded as an info event, so a flow step, on the run that follows it; a batch
  attempt shows it as a `waiting` step (see [Batches](batches.md)). Nothing waits without a
  remembered reset, or for one further off than what is left of D: the run stays `limited`
  and says why. Cancelling stops the wait. An hrn inside a guarded run refuses `wait_limit`
  (see [Permissions](permissions.md)).
- Under the plan policy, nothing moves automatically to a CLI that would bill per token.
  With `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`
  or a `CLAUDE_CODE_USE_BEDROCK`/`_VERTEX`/`_FOUNDRY` switch set, claude prefers them to
  the plan. Codex uses `CODEX_API_KEY` in API-key mode; older releases or API-key mode
  can use `OPENAI_API_KEY`, which hrn treats as metered to be safe. Any non-empty key
  or token counts as set, including `0` and `false`; only the `CLAUDE_CODE_USE_*`
  switches treat `0` or `false` (case-insensitive) as off. Under the plan policy, that CLI does not stand in,
  and the run names the variable, never its value. When a remembered limit would
  otherwise move the run, this reason is recorded before it starts; a batch reports
  it before the attempt starts.

#### Billing policy

The default `plan` policy allows claude, codex and agy to take over from the enabled
list when they can use plan billing. With `--billing metered`, any enabled, installed
CLI can take over in preference order, including one configured to bill per token.
Readiness still checks usage limits.

An enabled `api` can take over in preference order when you set `--max-cost USD` under
the metered policy. This saves `billing_max_cost_usd` as a per-run ceiling for metered
`api` runs through `hrn run`, carry-on, batch attempts, eval cells and judges, the MCP
`run` tool and `hrn exec` without a worker. The API loop refuses a model with no known
price, checks estimated cost between turns and uses a lower positive task limit if
one is set. `hrn feed` runs `api` only on a loopback endpoint. hrn cannot cap what an
agent CLI spends. The provider's own budget applies.

`hrn backends set` without `--billing` returns to the plan policy and clears the ceiling.
The watch Backends card keeps both settings when it saves. The local API opt-in
keeps its own rule under either policy.

#### Provider for the claude CLI

Use `hrn backends set --only claude --billing metered --provider claude=bedrock` to
declare a provider in `backends.json`. The targets are `plan` (the default), `bedrock`,
`vertex`, `foundry` and `gateway`. Any target other than `plan` needs `--billing metered`.
Omitting `--provider` from `backends set` or running `backends reset` clears it.
The watch Backends card keeps the target when it saves.

| Target | Switch set by hrn | Environment names passed when set |
| --- | --- | --- |
| `plan` | | |
| `bedrock` | `CLAUDE_CODE_USE_BEDROCK=1` | `AWS_REGION`, `AWS_DEFAULT_REGION`, `AWS_PROFILE`, `AWS_CONFIG_FILE`, `AWS_SHARED_CREDENTIALS_FILE`, `ANTHROPIC_BEDROCK_BASE_URL` |
| `vertex` | `CLAUDE_CODE_USE_VERTEX=1` | `CLOUD_ML_REGION`, `ANTHROPIC_VERTEX_PROJECT_ID`, `ANTHROPIC_VERTEX_BASE_URL` |
| `foundry` | `CLAUDE_CODE_USE_FOUNDRY=1` | `ANTHROPIC_FOUNDRY_RESOURCE`, `ANTHROPIC_FOUNDRY_BASE_URL` |
| `gateway` | | `ANTHROPIC_BASE_URL` |

All four metered targets also pass `ANTHROPIC_MODEL`, `ANTHROPIC_DEFAULT_OPUS_MODEL`,
`ANTHROPIC_DEFAULT_SONNET_MODEL` and `ANTHROPIC_DEFAULT_HAIKU_MODEL` when set.
With a metered target, hrn replaces the caller's provider switches and withholds the plan
login token (`CLAUDE_CODE_OAUTH_TOKEN`), even with `--inherit-env`. It accepts HTTP and
HTTPS base URLs and removes usernames, passwords, queries and fragments before passing
them to the worker.

| Target | Default guard | With `--allow-dangerous` |
| --- | --- | --- |
| `plan` | Claude plan login | Claude plan login |
| `bedrock` | Instance or task role only | Also a named profile or single sign-on |
| `vertex` | Application Default Credentials from the cloud CLI's login are expected in the user's profile. This was not verified against a live account. | A service-account key file needs both `--allow-dangerous` and `--inherit-env` because hrn does not pass `GOOGLE_APPLICATION_CREDENTIALS` by name. |
| `foundry` | Managed identity only | Also the cloud CLI's login |
| `gateway` | Key helper in the Claude CLI's own settings | Key helper in the Claude CLI's own settings |

For Bedrock, Vertex and Foundry, the CLI's provider switch selects the cloud account.
Gateway always requires `apiKeyHelper` in the Claude CLI's own settings. hrn reacts to
the CLI's first lines and refuses the run unless the first stream message is an init
that reports `apiKeyHelper`, so an init reporting the plan login on disk is refused.
A run with no init line is refused too. Claude Code may already have sent its first request.
Codex names its providers in its own config.

#### Accounts

A named account pairs a name with the claude or codex CLI's own absolute config
home. Each owner signs in with the CLI itself. hrn never copies or reads a login.
Declare accounts with repeated `--account BACKEND=NAME:PATH` flags on
`hrn backends set`. Account names use 1 to 32 lowercase letters, digits or
hyphens, with up to 16 unique names per backend. The optional
`--account-reserve N` sets the minimum quota left for automatic selection
(default 10 percent, range 0 to 90). Omitting the flags on `backends set`, or
running `backends reset`, clears the account list and reserve.

- An explicit account is used even below the reserve. Unknown accounts and
  accounts at a remembered limit are refused.
- Otherwise, take the first account in declaration order that is ready and
  meets the reserve in every current, known quota window. Unknown or expired
  windows count as available.
- If all ready accounts fall below the reserve, take the one whose lowest
  current window has the most left. Declaration order breaks ties.
- If all accounts are at a remembered limit, the backend is out.

Limits are remembered per account. When a run reaches its limit, carry-on first
tries a ready account on the same backend using a fresh session and a hand-over,
then tries the partner backend if no account is ready. Resuming or forking a
session uses the account recorded with that session and requires it to remain
declared. Use `--fresh` to pick another account on a continuation.

Codex quota comes from the selected home's `sessions` directory. Claude quota
comes from hrn runs recorded on that account. Account listings, run events and
run results show names. The config home paths are never printed.

Accounts are for seats and organisation accounts that each belong to the people or team using them. hrn does not check a provider's terms; using several logins of one person to pass a plan's limit may break them.

#### Plugin settings

The optional `plugins` block in `$HRN_HOME/backends.json` controls
[`hrn plugin install`](plugins.md#plugins-in-hrn).

```json
{
  "plugins": {
    "install": "on",
    "sources": {"echo": "example/hrn-echo"},
    "allow": ["example/*", "another/hrn-search"]
  }
}
```

- `install` accepts `"on"`, `"off"` or an empty string. Installation is enabled by default.
- `sources` maps short plugin names to GitHub repositories as `owner/repo`. Names start
  with a lowercase letter and have up to 64 lowercase letters, digits and hyphens.
  `server`, `worker` and `fixture-model` are reserved.
- `allow` restricts installation to listed repositories or all repositories under a GitHub
  account with `owner/*`. Matching ignores case. An empty or omitted list allows all sources.

The organisation file accepts the same block and can lock it with `"locked": ["plugins"]`.
When unlocked, a user block replaces the entire organisation block, including when the user
sets `"plugins": {}`. A missing user block inherits the organisation block.

#### Organisation settings

hrn reads organisation settings from `/etc/hrn/backends.json` on non-Windows
systems and from `ProgramData\hrn\backends.json` on the Windows system volume.
An unreadable or invalid organisation file stops runs.

The organisation file can set `enabled`, `default`, `billing`, `providers`,
`accounts`, `local_api`, and `plugins`. Its optional `locked` array names the groups the
organisation controls. `billing` includes `billing_max_cost_usd`, and
`accounts` includes `account_reserve_percent`. Each pair moves together.

- A locked group uses the organisation's settings, including an empty group.
- An unlocked group uses the user's settings when any field in the group is
  set. Otherwise it inherits the organisation's settings.
- Work-map settings are personal and come from the user's file.

The `hrn` folder must be a real folder and the file must be a regular file with
no other hard links.
On Windows the file and its `hrn` folder must be owned by the local Administrators
group, Local System, or TrustedInstaller. Elsewhere both the file and its folder
must be owned by root, with group and other write permissions disabled.
A file that fails these checks stops runs.
On Windows an ordinary user can create that folder or file when no administrator has; hrn then refuses to run until an administrator removes it or replaces it with their own, rather than treating a file of unknown origin as no policy.

When the organisation locks `enabled`, omit `--only` to set an unlocked preference.
An explicitly set default must be in the effective enabled list.

#### A local model as the last partner

A local inference server that speaks the Messages API on loopback or the private network
bills nothing. Under the plan policy, it can carry a run on once every plan is limited.
It is a weaker model, so it is opt-in and always last:

```bash
hrn backends set --only claude,codex,agy,api --local-api http://127.0.0.1:8081
```

- `--local-api` is stored as `local_api` in `backends.json` and needs `api` in the effective enabled list.
  Only an `http` or `https` URL whose host is `localhost` or a loopback or private-network
  IP literal (127.0.0.0/8, ::1, 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, fc00::/7) is
  accepted, with no credentials, query or fragment; other host names are refused, since
  they could resolve anywhere. A hand-written file with another URL fails to load, as a
  malformed preference does.
- Under the plan policy, the local api is the partner only when no enabled plan backend is ready: claude, codex
  and agy come first in preference order, wherever `api` sits in the list. Without an
  enabled list the claude/codex pairing comes first.
- It is never used while `ANTHROPIC_API_KEY` or `ANTHROPIC_AUTH_TOKEN` is set: with a real
  key in the environment, the run stays `limited` and names the variable (never its value).
  While the opt-in is set, every `api` run is refused with such a key set, since a
  `--continue` of a local run inherits `api` and would otherwise bill the key: unset it, or
  drop `--local-api`.
- While it can be used, every `api` run (a carry-on, a run a remembered limit moved, a batch
  attempt or its best-of-k proposals, an eval cell or judge, a `--continue` of a local run,
  an `hrn exec` start, and `-b api` itself) goes to that URL only: no proxy, no redirects, a
  placeholder key, and `ANTHROPIC_BASE_URL` ignored. The same key refuses an `hrn exec` start
  with `api`. `hrn exec --worker` and `hrn feed` keep their own loopback `ANTHROPIC_BASE_URL` rule.
- `hrn backends`, the MCP `backends` tool and the `hrn exec` hello show `api` as the local endpoint, or why it is
  not used; the watch Backends card shows it installed only while it can be used, and
  applying the card keeps the endpoint. `set` without `--local-api` and `reset` remove it;
  without it nothing changes.

hrn cannot see these API-billed configurations; use `--no-switch` with them:

- Credentials in a CLI's own files (`codex login --with-api-key`, claude's
  `apiKeyHelper`), or claude logged in to an Anthropic Console (API) account through
  `/login`.
- A Claude Code settings `env` block setting one of these variables, in the user's
  settings or the workspace's `.claude/settings.json`.
- Codex's `config.toml` `model_provider` or a profile pointing at an API-billed
  provider (OpenAI API with `env_key`, Azure, OpenRouter), or a `CODEX_HOME` elsewhere.

The same mode is not the same permissions on both: `auto` lets codex run commands in its
sandbox but claude only edit files, and codex's `readonly` reads the whole disk (see the
[permission table](permissions.md#permission-modes)). A carried-on run's `--timeout` starts again, so the two runs together can
take twice as long. `--no-switch` (field `no_switch`) keeps a run on its backend, and on the
vendor it was meant for. `hrn eval` always sets it: a cell measures its own backend. `hrn
exec` never switches; its supervisor decides. Limits are recognised by the CLIs' wording
(agy's by its error object), which is matched in `internal/agent/limit.go` against messages seen in real runs; a new
wording is an `error` until it is added there. A remembered time more than eight days ahead
is ignored, as a CLI's would be.

### Project instructions

The api loop reads `HRN.md`, `AGENTS.md` and `CLAUDE.md` from the workspace root and
puts them in its system prompt, so it sees the same house rules the agent CLIs read
from their own files. Only the root is searched, the files are sent in that order, and
the total is capped at 32 KiB; the run says what it loaded and whether the cap cut
anything. A file that is a symlink out of the workspace is refused, like any other
path. `hrn run --no-instructions` skips them, as do the `no_instructions` field on a
batch spec or task and the MCP `run` argument of the same name.

### How to commit

Every run that may write, on every backend and in batches too, gets a short "How to commit"
block before its prompt. By default it says: "Reviews are text, commits are changes. Review
findings and the reason for a fix go into the review on the pull request, not into commit
messages and not into a commit per round or per finding. Before a commit exists, everything
found goes into that one commit; no fix-round commits for work that was never pushed. After a
commit, a new finding means one more review entry and one more commit for all of it. Every
defect a review finds in what this run changes is fixed before the push; nits are dropped."
It adds that these rules take precedence over a repository instruction such as "one logical
change per commit" when the two conflict. A repository replaces both with its own
`.hrn/rules.md` in the checkout (read up to 4 KiB; only a regular file is read, so a symlink,
a FIFO or a directory by that name is ignored). hrn ignores `.hrn/` in git, so commit it with
`git add -f`; only a committed file reaches batch worktrees. Either way the block then says
"Commit your work before you finish, as one clean commit for this task; leave the working tree
clean." A run that continues another (`--continue`, the MCP `continue_run_id`, or a carry-on
after a usage limit), the usual fix round, gets one more line: "This is a fix round: one
review, one commit; every fix from this review goes into one commit." Read-only runs, such as an eval's judge, get no block. The run record keeps the prompt as typed. A batch's own commit of
whatever a task left behind (`<id>: <prompt>`) stays the fallback for an agent that did not
commit.
