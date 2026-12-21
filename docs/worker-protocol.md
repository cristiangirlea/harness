# Worker subprocess protocol, version 1

The worker runs each job attempt through this contract. Framing, output sequence numbers,
events, errors and exit codes follow [exec protocol v1](exec-protocol.md). The worker starts
`hrn exec --protocol v1 --worker` for one job attempt.

The worker image builds hrn and the server from the same revision, so their versions match. A
newer hrn, for example one adding result fields (results also appear inside checkpoints), needs
a matching server release; the worker reads the result frame leniently as a convenience, not as
a compatibility guarantee.

After `hello`, the worker sends `start` with the attempt ID and task and, on recovery, the last
accepted checkpoint. The task carries the job options `timeout`, `max_turns`,
`max_cost_usd` and `task_budget` when set; omitted limits retain the backend defaults.
Limits are validated as in `hrn exec`.
The cost ceiling is enforced using the same usage estimates as the in-process worker.
The client preserves the complete terminal result, including failed status, error and usage.
The child accepts only the `api` backend and an HTTP base URL whose host is
`localhost` or a loopback IP, with no user information, using the same test as `RunOnce`. It
offers no tools; a start frame containing `mcp`, `skills`, `command_gate` or an unknown `tools`
field is rejected. The API
endpoint comes from `ANTHROPIC_BASE_URL`, which must be set. Redirects and proxy use are disabled.
Worker mode rejects continuation and retrieval options as unsupported.
Plain exec retains its existing rules. Credentials
enter the child only through its environment, filtered by `envpolicy`; checkpoints carry none.
The worker validates the endpoint before spawning as well.

For each durable boundary the child sends a numbered `checkpoint` frame and waits for an `ack`
or `nack` for that number. The worker revalidates the workspace, posts the checkpoint with the
job generation, and acknowledges only after the service accepts it. A failed validation, fenced
generation or failed post is a `nack`. A `nack`, timeout or closed input before the answer ends
the run with `ErrRecoveryRequired` and a result with `recovery_required: true`; the child never
continues or resends it. A resumed checkpoint with `Pending` also requires recovery.

The start frame places the optional checkpoint in a top-level `checkpoint` object. A checkpoint
output uses the usual output envelope, plus `checkpoint` containing the complete durable snapshot.
Its `sequence` identifies the durable save and continues from the saved value on resume; it is
distinct from the output envelope's `seq`, which starts over with each attempt. The response is
`{"type":"ack","attempt_id":"...","sequence":1}` or the same object with `type` set to `nack`.
The attempt and sequence must match the outstanding checkpoint. Only one checkpoint can be
outstanding. The response timeout is 15 seconds from sending the frame; an invalid or unmatched
response ends the run as a failed acknowledgement.

A `cancel` frame requests cancellation. The worker reports `canceled` only when no operation is
in flight; otherwise the result requires recovery. If the worker kills the child after its grace
period, there is no result: the service reaches recovery through expiry of the job lease.

The worker validates the workspace with `prepareWorkspace` before start and at every checkpoint,
and handles `finishWorkspaceRecovery` when validation fails. Fencing remains in the worker. Only the
worker calls the control service, always with the job generation. A fenced or canceled heartbeat
causes it to send `cancel`. These responsibilities remain in the worker when execution moves to
the child; the service's behavior does not change in this step.

The crash-point integration table faults each two-turn control request: kill before service,
kill after commit with the reply withheld, or return 500 after commit and let the worker exit.
Heartbeats are recorded separately and excluded from fault indices and targets.
Recovery follows `ResolveRecovery`: no checkpoint or a settled one resumes, a finished one
completes, and a pending effect stays `recovery_required`. The oracle then requires the expected
final state, at most one model call per turn (so a resume never replays an acknowledged turn),
acknowledged checkpoints kept with monotonic sequences, and the untracked workspace marker kept.
