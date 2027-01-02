# `hrn exec`: the supervisor protocol, version 1

[← README](../README.md)

`hrn exec --protocol v1` runs one task for a supervising program and reports it as a stream of
JSON lines. It exists so a program such as Ada can start, follow, cancel and record a run without
parsing terminal output. People use `hrn run`; programs use this.

One process runs one task. The supervisor owns the process: when it goes away, the run is
cancelled.

## Framing

- stdin and stdout carry UTF-8 JSON, one object per line, ended by `\n`. stderr carries human
  diagnostics only and is not part of the protocol.
- An input line longer than 4 MiB is refused (`bad_request`). Before `start` it is a rejection;
  after `accepted` hrn discards through the next newline, reports a non-fatal error and keeps
  reading. An unterminated line at end of stdin still cancels the accepted run.
- Every output line has `v` (always `1`), `seq`, `type` and `time` (RFC 3339 with nanoseconds).
  `seq` is 1 on the first line and increases by exactly one on every line hrn writes, so a gap or
  a repeat means lines were lost or duplicated.
- An event's text longer than 256 KiB is cut to its first 256 KiB on a UTF-8 boundary and marked
  `"truncated": true`. An event's `input` larger than 256 KiB is omitted and also marks the event
  `"truncated": true`. The run record keeps the full text and input.
- Field names are case-sensitive. Unknown or duplicate fields in a caller's message are refused,
  so a misspelt field cannot be ignored.

## Sequence

```text
hrn       -> hello
caller    -> start
hrn       -> accepted | rejected (then exit 2)
hrn       -> event, event, ... (and error lines if something fails)
caller    -> cancel                (optional, at any time after start)
hrn       -> result                (always the last line after accepted; then exit 0)
```

### `hello` (hrn, first line, before reading stdin)

```json
{"v":1,"seq":1,"type":"hello","time":"...","protocol":"v1",
 "hrn":{"version":"0.4.0","revision":"<vcs revision or unknown>","go":"go1.27.5"},
 "pid":1234,
 "limits":{"max_input_line":4194304,"max_event_text":262144},
 "backends":[
   {"name":"codex","available":true,"detail":"<path or reason>",
    "modes":["readonly","auto","yolo"],
    "efforts":["low","medium","high","xhigh","max"],
    "sessions":"fork",
    "options":["model","mode","effort","timeout","mcp"],
    "approvals":false,
    "command_gate_modes":["yolo"]}
 ]}
```

- `revision` comes from the binary's build information; it is `unknown` when Go did not stamp
  one. A supervisor identifies the binary by its hash, not by this field alone.
- The worker's backend preference marks disabled backends unavailable, with a reason in `detail`.
  If the preference cannot be loaded, all backends are unavailable.
- With a [local api](backends.md#a-local-model-as-the-last-partner) opted in, `api` is reported
  as `hrn backends` reports it: the local endpoint, or why it is not used. A start with `api` then
  runs on that endpoint, as `hrn run -b api` does. `--worker` keeps its loopback
  `ANTHROPIC_BASE_URL` and reports `api` from the environment.
- `modes` lists the modes the backend accepts in exec. `ask` is never listed in v1: nothing can
  answer an approval yet.
- `efforts` is empty for a backend that cannot apply a reasoning effort.
- `sessions` is `fork` (a continuation copies the native session), `resume` (it continues the
  same session in place), or `none`.
- `options` includes the required `mode` field and lists the optional task fields the backend
  honours. A task that sets any other optional field is rejected as `unsupported`. A field counts
  as set when it is present, even with a zero or empty value (`"max_turns":0`, `"mcp":[]`), so a
  caller leaves out what it does not mean to set.
- `command_gate_modes` lists the modes in which the backend honours `command_gate`: every listed
  mode for `api`, `yolo` for `claude` and `codex`. It is left out when there is none, so a caller
  that needs the gate refuses a backend whose list is missing or lacks the mode. `command_gate`
  is not repeated in `options`, which cannot say that it depends on the mode. The list says what
  hrn can route, not that the gate is installed; `start` checks that.

Claude review and test tasks default to 30 max turns when `max_turns` is omitted or zero.
A negative `max_turns` disables that default and leaves the Claude CLI unlimited; a positive
value sets the limit. When the default is applied, an `info` event announces it.

### `start` (caller, exactly one, the first line)

```json
{"type":"start","attempt_id":"att-01J...","task":{
  "prompt":"...","dir":"C:\\work\\project","backend":"codex","mode":"auto",
  "model":"gpt-6.1-sol","effort":"high","timeout":"30m"}}
```

- `attempt_id` is the caller's identity for this attempt: 1 to 128 characters from
  `[A-Za-z0-9._-]`. hrn records it with the run and echoes it on every later line.
- `model`, when set, is 1 to 128 characters from `[A-Za-z0-9._:/@+[]-]`, starting with a letter
  or digit; anything else is `bad_request`, as is a continuation whose earlier run recorded such
  a model. The model becomes a CLI argument, and on Windows the CLIs run through `cmd.exe`.
- `prompt`, `dir` and `mode` are required. When `backend` is omitted or empty, hrn routes by the
  task's purpose and prompt as `hrn run` does, then uses the default backend if routing did not
  select one. A named model or effort bypasses routing. The run record stores `routed_by` for a
  selected route, or `route_note` explaining the default or named choice; a named backend records
  `backend X was named for this run`. `accepted.requested.backend` reports the resolved backend.
- `skills` is an optional boolean for the claude backend. Set it to `true` to keep the Claude
  CLI's skills and slash commands in a lean run. Omitting it or setting it to `false` keeps
  them disabled. A continuation uses the new task's setting. Other backends and worker mode
  reject the field as `unsupported` whenever it is present, even as `false`.
- `command_gate` is an optional boolean: `true` runs the task's commands through the
  `adanext-exec` binary in PATH, as `hrn run --gate` does (see [The command
  gate](permissions.md#the-command-gate) for how, and for what it does not cover). Where the
  backend's `command_gate_modes` lacks the task's mode, and in worker mode, the field is rejected
  as `unsupported` whenever it is present, even as `false`; `null` is `bad_request`. `true` with
  `skills: true` is `unsupported` too, since a skill's own commands do not reach the
  gate. With `true`, hrn tries the gate before `accepted`: a binary that is missing or does not
  speak `adanext-exec/1` is rejected as `unavailable`. The backend checks again before it starts
  anything, and a failure there, such as a gate without the Claude Code hook, ends the accepted
  run with status `error` and nothing started. On `claude` and `codex` a command that skipped the
  gate during the run (hooks turned off in a settings file, for instance) is detected, not
  prevented: hrn stops the run, but that command may have run. Such a run has an `error` event or
  a result error starting `gate: stopped: `, and is not one to repeat blindly. MCP servers' tools
  never pass the gate, and `$HRN_HOME/mcp.json` is loaded whenever it exists, also when `mcp` is
  left out or empty; a supervisor that needs every command gated uses an `HRN_HOME` without that
  file. `accepted.requested.command_gate` echoes the field when it was set, and the run record
  keeps `task.command_gate`. A continuation does not inherit it: the supervisor states it, as it
  states the mode.
- `continue_run_id` continues a finished run, as `hrn run --continue` does; `accepted` says how
  (`notes`). A continuation is never routed: with `backend` omitted it stays on the earlier run's
  backend, and its record carries no `route_note`.
  When the saved session or conversation being carried over ended above 150,000 tokens of
  context, these notes include the same fresh-run warning as the CLI and MCP. The new run
  also records it once as an `info` event. A transcript hand-over alone does not warn.
  It is accepted for every backend independently of `options` and is not listed there.
- `purpose` optionally declares what the run is for: `review`, `debug`, `implement`, `refactor`,
  `test`, `research`, `plan` or `ops`, lowercase. Any other value is rejected as `bad_request`.
  Without it, a `Purpose: <category>` header on the prompt's first non-blank line is used, as
  for `hrn run`; either is recorded in `task.purpose`. A continuation does not inherit the
  earlier run's purpose here: the supervisor states it, as it states the mode. Like
  `continue_run_id`, it is accepted for every backend and is not listed in `options`.
- `fresh: true` with `continue_run_id` starts a new session handed the earlier run over
  from its record instead of resuming or forking anything, as `hrn run --continue --fresh`
  does (see [A fresh hand-over](backends.md#a-fresh-hand-over)). When codex continues codex,
  omitting `fresh` defaults to a fresh start; `fresh: false` resumes the session. Without
  `continue_run_id`, `fresh` is rejected with `bad_request`.
- `retrieval_refresh: true` requires a fresh continuation with a retrieval pin. It
  keeps the pin's mode and scope but resolves the active version, and records the
  refresh. Without it, a fresh continuation carries the pinned version and scope.
  Exec accepts no retrieval options, so it cannot change the revision or explicitly
  turn retrieval off; a backend switch with a pin is refused.

### `accepted` or `rejected` (hrn)

```json
{"v":1,"seq":2,"type":"accepted","time":"...","attempt_id":"att-01J...","run_id":"20261011-...",
 "requested":{"backend":"codex","model":"gpt-6.1-sol","mode":"auto","effort":"high"},
 "continues":"","notes":[]}
```

```json
{"v":1,"seq":2,"type":"rejected","time":"...","attempt_id":"att-01J...",
 "error":{"code":"unsupported","message":"the gemini backend cannot apply an effort"}}
```

A rejected start creates no run record. Codes: `bad_request` (malformed line, missing or unknown
field, bad attempt id or bad model id), `unsupported` (a mode, effort or option the backend cannot
honour, or a backend disabled by the worker's preference), `unavailable` (the backend's CLI or
credentials are not found, `command_gate` is on and the gate is missing or fails its handshake,
every eligible account of the backend is at its usage limit, or the
opted-in local api is not used because `ANTHROPIC_API_KEY` or `ANTHROPIC_AUTH_TOKEN` is set), `storage` (the run record could not be created or the worker's backend
preference could not be loaded). Preference failure messages do not disclose local paths. The
preference is checked again for the resolved backend at start. hrn exits 2 after `rejected`.

A second `start` after `accepted` receives a non-fatal `error` with code `bad_request`.
It creates no additional record, and the accepted run continues to its final `result`.

### `event` (hrn)

```json
{"v":1,"seq":7,"type":"event","time":"...","attempt_id":"att-01J...","run_id":"...",
 "event":{"t":"...","kind":"tool_call","tool":"shell","call_id":"item_3","text":"go test ./...","truncated":false}}
```

`kind` is one of `text`, `thinking`, `tool_call`, `tool_result`, `info`, `error`, `session`,
`usage` and `compaction` (see [Run records](run-records.md#usage-per-turn)), and `quota` (see
[Run records](run-records.md#quota)); a supervisor should ignore a kind it does not know.

A `tool_call` and its `tool_result` carry the same `call_id`, the backend's own ID of the call:
the tool use ID on claude and api, the item ID on codex, and the call ID for codex calls that hrn
reads from the session's rollout after the run. Results can come back in another order than their
calls. An ID can appear again later in a run, for instance when an output repair starts the
backend a second time, so a result belongs to the latest call with its ID. The field is left out
when the backend gave no ID, on the other backends and in records from before it existed.

A `session` event carries the backend's native session id in `text`, as soon as the CLI reports
it, so a supervisor knows which session to resume even if the run is interrupted. Streaming
fragments are not sent; each event is complete.

### `cancel` (caller)

```json
{"type":"cancel","attempt_id":"att-01J..."}
```

The run is cancelled and its whole process tree stopped; the `result` that follows has status
`canceled`. A second cancel is ignored. A cancel with another attempt id is answered with a
non-fatal `error` (`bad_request`) and otherwise ignored. End of stdin after `start` counts as a
cancel: the supervisor is gone, so nothing owns the run any more. An interrupt signal does the
same.

### `error` (hrn)

```json
{"v":1,"seq":9,"type":"error","time":"...","attempt_id":"...","run_id":"...",
 "error":{"code":"storage","message":"3 events not recorded: write ...: no space left on device"},
 "fatal":true}
```

A `storage` error means the run record is failing. It is fatal: hrn cancels the run rather than
continue unrecorded, and the `result` follows. Non-fatal errors report a caller mistake that did
not stop the run.

### `result` (hrn, last line)

```json
{"v":1,"seq":42,"type":"result","time":"...","attempt_id":"...","run_id":"...",
 "result":{"backend":"codex","model":"gpt-6.1-sol","status":"ok","final":"...","turns":3,
           "input_tokens":0,"output_tokens":0,"duration_ns":0,"session":"..."},
 "requested_model":"gpt-6.1-sol","resolved_model":"","record_error":""}
```

`result` is the same `agent.Result` a run record holds. `requested_model` is the task's requested
model after applying the continuation plan, including any inherited model; `accepted.requested.model`
reports the same value. `resolved_model` is what the backend reported running (empty when it did not say).
`status` is one of `ok`, `error`, `refused`, `max_turns`, `timeout`, `budget`, `canceled` and
`limited`. A `limited` result means a claude, codex or agy run reached a usage limit.
The result includes `limit_resets` when the CLI reports a reset time and `limit_model` when
its message names a model. exec does not carry a limited run on to another backend, as
`hrn run` does: the supervisor decides. A caller treats a status it does not know as not ok.
`record_error` is set when the run record is incomplete. hrn exits 0 after `result`, whatever the
task's own status: the status is in the line.

## Exit status

Missing `--protocol`, any value other than `v1`, or extra command-line arguments are a usage
error on stderr: hrn exits 2 without writing `hello` or any other protocol line.

| Code | Meaning |
|---|---|
| 0 | A `result` line was written. |
| 1 | Internal failure after `accepted` with no `result` possible, for example stdout closed. |
| 2 | `rejected`, or the command line was wrong. |

## Records

Every accepted start is recorded under `$HRN_HOME/runs` like `hrn run`, with the attempt id in the
task (`attempt_id`), so `hrn runs`, `hrn show` and `hrn watch` show exec runs too.

## Compatibility

Version 1 only grows by adding optional fields to hrn's lines and adding backends, modes, efforts
or options to `hello`. A caller must ignore fields it does not know in hrn's lines. Anything else
is a new version, negotiated with `--protocol`.
