# Experimental durable task ledger

This package contains in-process C02 and partial C03/C06 slices. It stores explicit work without a Git
repository, chat, development Goal, Candidate, review policy or running Leader.
Constructing it starts no process, harness, scheduler, service or background loop.
The standalone experimental CLI below composes the ledger with native session startup.

`NewManager(db)` is a trusted host configuration capability, equivalent to already
holding the Store. The host retains it privately; applications and legacy
Owner/node/chat routes must not receive it. It does not authenticate an external
administrator. The host explicitly configures grants and instances with CAS.
Grant tokens must be independently generated secrets of at least 32 bytes; the
ledger stores only SHA-256 hashes, compares them in constant time, and never
copies credentials or context into the globally visible legacy audit. Existing
profile/source IDs and credentials confer no new permission.

`New(db)` exposes the application ledger. Each call presents a principal ID and
token. The current stored grant determines the application, allowed actions and
exact instance/node pairs; caller-selected IDs are not authentication. Grant App
ownership and instance App/node/harness identity cannot be rebound. Configuration
changes advance the instance version. Capability support is four-state metadata,
not proof of authentication, execution permission or actual native compatibility.

The initial API is:

- `SubmitTask` / `ReadTask`: create or read an application-owned open task and
  its immutable, bounded context snapshot.
- `UpdateContext`: store a complete replacement snapshot of at most 64 KiB and
  an immutable source input. It does not deliver work or change old Run snapshots.
- `RegisterRun` / `ReadRun`: explicitly pin instance/config version, node,
  harness, model, effort, opaque workspace reference, current context and grant
  version. State is `registered`, native disposition `not_started`.
  Model and effort are independently optional: empty means unspecified. Supplied
  nonempty values remain exact, bounded identifiers; no default is selected or
  inferred. Required target identity/scope/config checks remain in force. A
  specific native adapter can still reject a missing selection before execution;
  registration does not prove the target is executable or configured effectively.
- `RecordContinuation` / `ReadInput`: record at most 64 KiB for an exact
  Run/generation/context version. `recorded` is not queued, delivered or consumed.
- `CancelRun` / `CancelTask`: cancel unstarted or proven session-stopped records. No native stop,
  process-tree or completion evidence is invented. A new Run requires an explicit
  registration after cancelling the current one; its generation/attempt advances.

Task ownership is fixed to its application, while every Run independently pins
its target. Context versions remain immutable and readable through old Runs.
Active turns, effects/ACKs and durable native request reconciliation still belong
to the later C03–C06 integration.

All mutations use the existing SQLite transaction. Current credentials, action,
ownership and applicable target scope are checked before request replay. CAS and
lifecycle checks apply only to first writes. Exact successful retries return
historical receipts, including after cancellation; these receipts do not describe
the latest object state or authorize later native execution. Read the current
Task/Run and revalidate authority before any future execution integration.

Source identity is the unambiguous digest of application/source/event/task,
stored under the records primary key. A duplicate source with identical content
returns its original immutable input; different content or target conflicts.
Explicit multi-task fanout remains distinct. State, source input, audit/outbox
notification and request receipt commit or roll back together. Audit/outbox here
is a notification only, not a native effect queue, claim or delivery receipt.

The independent `runtime.*` record/event kinds are additive within the existing
store schema. Old development `task`/`run` scans cannot dispatch these records.
Reopening SQLite restores facts and receipts; it does not resume or replay work.
The current trusted private host boundary remains unchanged and is not an OS
isolation claim.

## Explicit session binding slice

`NewBindingProducer(db, config, port)` is trusted host wiring. It creates a fresh
private owner identity without changing persisted state, taking over a resource
or calling the port. The host resolves instance/config, profile, workspace,
protocol and effective permission modes. References and fingerprints do not
prove login health or OS isolation. Applications cannot supply native IDs or
arbitrary executable, environment, cwd, RPC method or prompt through this API.

- `PrepareBinding` requires the separate `session.control` action, the current
  grant and exact Run authorization/config/target/context snapshot. It stores a
  unique per-Run binding and pending command transactionally. An old Run cannot
  gain native authority merely because its grant is later widened.
- `Produce` durably claims that command once, then calls the narrow host `Create`
  port outside SQLite. Its typed input contains fixed configuration and command
  identity, with no Task/context body or Turn. A second transaction revalidates
  current authority and owner/generation before publishing `ready`. Duplicate or
  unknown calls do not create again. Effective configuration must match exactly.
- `ReadBinding` reads scoped ledger facts. It performs no native reads or writes.
- `Release` closes only this producer's known idle binding. It requires an exact
  binding/owner/native-ID `TreeStopped` proof before `released/session_stopped`.
  It retains Task/context and does not cancel them. A nil Stop error or completed
  Turn alone is not such proof.
- `Resume` is an explicit host operation for DSH bindings with pinned storage
  and authority identities. It requires the current `session.control` grant,
  the original Run, an exact configuration match, and a persisted release
  command that proves both native close acknowledgement and process-tree stop.
  It claims a new binding generation before calling the host port with the
  saved native ID. It sends no prompt. A lost response leaves the outcome
  unknown and neither repeating the request nor reopening the database resends it.
  A DSH turn may carry forward only after its correlated completion and
  release are recorded. Each receipt retains its original generation and
  opening command, along with the matching release command after stop.
- `RecoverUnknown` explicitly advances the binding generation and fences the old
  owner. It performs no native I/O, recreation, resume or automatic takeover.
  A late result remains an observation of its original command and cannot make
  the new generation ready. Reopening SQLite does not automatically recover it.

Logical Task, Run and Binding IDs remain distinct from provider-native IDs.
Pending, bound or unknown sessions block the older immediate local cancellation
path and retain the current Run slot. Explicit rejected/not-sent creation may
return to `unbound/not_started` only after matching cleanup stop evidence is
saved in the same transaction. Otherwise the binding remains unknown even if
cleanup stopped the owned process; observed native IDs/configuration and stop
proof remain on the original command. This does not authorize a new create.

The Linux experiment below composes the resume operation with a local ACP
process port. The Workbench's existing task resume allocates a new Run and
worktree. A future Workbench action needs separate authority and a verified
mapping to the original paired Runner and workspace.

### Private diagnostic disclosure after native I/O

Create failure observations are retained on the original command before a
separate current-authority/target/original-Run-authorization and owner/generation/
command check decides whether native or cleanup errors may reach the caller.
Revocation, a changed owner/generation or an unverifiable fence yields bounded
unknown/fence classifications without the original private error objects.
This check also runs when missing stop proof bypasses the confirmation path.
A command's own quarantine transition is not a foreign ownership change.

Release uses its existing cleanup admission semantics instead: current
session.control, target scope, original principal/configuration and exact owned
command/generation. A retired/disabled instance or a newer grant version can
still allow cleanup of the same old resource; no new creation authority follows.
Current authorized callers retain native diagnostic/classification details.
Expired callers cannot unwrap private Stop or persistence error chains, while
the original command keeps its Stop observation. Unknown outcomes, a newer
generation and the Run slot cannot be cleared or restarted by a late result.

The new error payloads in these tests are provider-neutral typed BindingPort
faults, not captured native transcripts or real harness responses. Stop evidence
comes from an actually started owned Go child through Stop/drain/Wait, with a
non-nil-child guard. Missing-proof cases intentionally lose the returned receipt
while retaining independent fixture cleanup evidence; the ledger must not infer
TreeStopped from nil errors or that internal fixture fact. They do not prove
remote Session deletion, business completion, authentication or provider support.

## Local Codex session startup

`runtime-session` is a foreground experiment for a new local Task. Supply an
absolute trusted Codex executable, an existing workspace, a new data directory
with an existing parent, and the exact model and task title.

```sh
coordica runtime-session --data /path/to/new-runtime-data \
  --workspace /path/to/workspace --codex /path/to/codex \
  --model exact-model-id --title "Inspect session startup"
```

The command creates a private SQLite ledger and a fresh Codex home. Its runtime
grant is local to this invocation and scoped to one application, instance and
node. The session explicitly requests read-only mode, never approval and no
provider model fallback. The child receives a minimal environment with the new
home and system path variables.

The command registers the Task and Run, creates a native thread and waits for
the `thread/started` notification matching the returned native identity. Its
JSON receipt links that notification to the exact Task, Run and binding and
reports the durable release result. If the notice is missing, a successful
release still produces a stop receipt and the command returns an error.
The command ends after release. Turn execution, native history reading,
reconnect, durable event replay and work result capture remain outside this
slice. The local ledger retains the Task, Run and binding lifecycle facts.

The startup design borrows no upstream code. T3 Code uses the thread ID from
the start response to route events, which is also the authority for binding
identity here. Coordica handles the startup notification as a separate
observation. [T3 Code startup](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/server/src/orchestration-v2/Adapters/CodexAdapterV2.ts#L8668-L8721) · [T3 Code routing tests](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/server/src/orchestration-v2/Adapters/CodexAdapterV2.test.ts#L356-L457) · [T3 Code MIT license](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/LICENSE)

Orca ADE correlates early notifications after it receives the thread ID.
Coordica retains a bounded set of startup notification IDs in a single
owned peer. Orca's shared-server routing and replay are outside this CLI.
[Orca ADE routing](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/main/codex/app-server/shared-servers/codex-shared-server-router.ts#L87-L135) · [Orca ADE routing tests](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/main/codex/app-server/shared-servers/codex-shared-server-pool.test.ts#L404-L439) · [Orca ADE MIT license](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/LICENSE)

## Two local Codex turns

Add `--turns-file` with a JSON array of two nonempty strings and
`--effort` with an explicit native effort to the startup command.
The same native thread receives both inputs. The command uses a fresh
ledger and grants `turn.start` only for this explicit mode.

Before sending a turn, the ledger claims its exact binding generation and
ordinal. A pending claim blocks duplicate dispatch and session release.
Only a durably completed first turn admits the second. Successful results
require both a matching native terminal notification and a complete final
assistant message. A missing terminal leaves an `unknown` result with no
reply text. Release records a separate owned process stop. The command
reopens SQLite and includes the scoped results in its receipt. Reusing
the data directory fails before starting a process, so running the same
command again cannot resend an uncertain turn.

The current binding, generation, owner and grant are checked before
dispatch and again before result publication. A replacement generation
cannot read or accept the old result. An unsettled persisted claim can
remain after abrupt host loss. This command performs no automatic
recovery of such a claim.

T3 Code registers the turn intent before sending and fences native turn
IDs from earlier attempts. Its replay integration exercises multiple
turns and persists provider events. Coordica uses the same separation
between RPC acceptance and terminal facts, with complete final text as
the only successful answer evidence.
[T3 Code dispatch](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/server/src/orchestration-v2/Adapters/CodexAdapterV2.ts#L8278-L8319) · [Turn identity tests](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/server/src/orchestration-v2/Adapters/CodexAdapterV2.test.ts#L2866-L2956) · [Replay persistence tests](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/server/src/orchestration-v2/testkit/CodexReplayFixtures.integration.test.ts#L83-L115)

Orca ADE correlates each dispatch before sending and reports unknown when
delivery cannot be established. Its SQLite restart test covers dispatched
input with missing acknowledgement, and its Codex log test assigns two
answers with the same item ID to separate turns. Coordica stores a
terminal result for each ordinal and leaves uncertain claims unrepeatable.
The reference projects use MIT licenses at the commits linked above.
No source or tests were copied from either project.
[Orca ADE dispatch](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/main/codex/structured/turns/codex-structured-turn-start.ts#L227-L264) · [SQLite recovery tests](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/main/native-chat/agent-session-journal/journal-domain-input-recovery.test.ts#L162-L240) · [Turn identity tests](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/main/codex/structured/journal/codex-structured-journal-items.test.ts#L8-L40)

## Single-command review trial

This is an internal host API with a synthetic peer test. No CLI, Web, Center
or paired Runner grants it. The host must independently authenticate the
human decision maker and keep the native port private. Task approval, a
session grant and a model response confer no authority to answer.

1. Use a new Codex binding, an experimental peer and explicit
   `user` reviewer, `untrusted` approval policy and `read-only` sandbox.
   Missing or mismatched native confirmation prevents the first turn.
2. `NewCommandReviews` requires the dedicated producer. The original principal
   needs `ReviewCommand` as well as read and turn authority. Call its
   `RunTextTurn` for ordinal 1 only. Within that turn's 30-second limit,
   `Read` can display one full live command and directory. They never enter
   the review receipt. Require an explicit human choice of `accept` or
   `decline` for that exact version and digest. There is no default choice.
3. `Decide` durably consumes the review before the only possible queue
   admission on the original process and connection. Repeating the same
   authorized request returns the original receipt. A lost callback cannot
   be restored by starting another process. Unanswered reviews expire.
   The recorded choice remains `delivery_unknown` even after native resolution.
   Observe turn and process outcomes separately. Neither proves command
   execution.

Run the offline path with
`python3 scripts/test-go.py -- -race -run '^TestCommandReview' ./internal/agent/appserver ./internal/runtime ./internal/runtimecodex`.
It uses SQLite and supervised test processes. The fixtures exchange protocol
frames without executing the displayed command or starting a model.

### Owner audit readback

When the trial and the Center share a store, an authenticated local Owner
can open **设置 → 审计记录** and follow **核对命令回执**. Paste the full
`review_…` ID in the same search field to look beyond the 150 recent events.
The link reads `GET /api/v1/audit/command-reviews/{id}` and returns only the
redacted audit rows already available to that Owner. A request alone does
not establish that a response is possible. A recorded decision establishes
neither its direction nor delivery or execution. Expiry is not process-stop
evidence. Rechecking only reads the original events.

The ordinary paired Runner uses a separate execution path. No automatic
import from a local `runtime.db`, credential translation or answer action
is available. The offline integration test supplies a shared test store
explicitly. A production handoff still requires an authorized mapping from
the original Runner and binding to the correct Center and human principal.

## Local Run result readback

For a new local ledger, add `--authorize-result-reader` to the existing
`runtime-session` invocation and supply an independently generated
32–512 byte token on stdin, with EOF immediately after the token. This
creates a separate `local-results` grant with read authority for the local
application and target. The receipt includes `run_generation` alongside the
existing Task and Run IDs.

```sh
coordica runtime-session results --data /absolute/runtime-data \
  --principal local-results --task TASK_ID --run RUN_ID --run-generation GENERATION \
  < /absolute/private/result-token
```

The query opens an existing SQLite ledger in read-only mode and checks current
read authority for the exact Task, Run and generation in one snapshot. It
returns at most two ordinal/status entries and includes answer text only on
completed turns. The query performs no native calls or schema setup.

T3 Code scopes read requests before taking a bounded projection snapshot.
Its tests exercise concurrent writes and denied reads. Coordica adopts
the single scoped read transaction and uses the local grant instead of
adding HTTP or pagination.
[Read source](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/server/src/orchestration-v2/http.ts#L251-L317) · [Snapshot test](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/server/src/orchestration-v2/ProjectionStore.test.ts#L334-L389) · [Read authority test](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/server/src/orchestration-v2/http.test.ts#L345-L353) · [MIT license](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/LICENSE)

Orca ADE selects a run with its automation ID and optional expected owner.
Its journal verifies that a successful reply belongs to the completed turn
and tests bounded output. Coordica uses exact logical identifiers and
projects the complete stored answer for each completed local ordinal.
Orca's host selection, pagination and history hydration serve its broader
read surface. Both fixed sources were read as design references without
copying source or tests.
[Run source](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/main/runtime/rpc/methods/automations/automations.ts#L171-L205) · [Reply ownership source](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/main/native-chat/agent-session-wire/publication/history/agent-read-journal-page.ts#L89-L113) · [Output bounds test](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/main/native-chat/agent-session-wire/publication/history/testing/agent-session-history-byte-limits.test.ts#L29-L125) · [MIT license](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/LICENSE)

## Local DSH session startup and resume

Use an isolated Linux test environment with only loopback network access and a
synthetic endpoint. Provision a trusted, fixed DSH launcher and an existing
workspace with no `.env`. The offline fixture uses the
official DSH `0.2.3-alpha.3` ACP profile against a scripted local model endpoint.
The local OS user is the operator. Protect the absolute data directory with
mode `0700` and its `dsh-host.json` manifest with mode `0600`.

```json
{
  "version": 1,
  "role": "local-dsh-loopback",
  "executable": "/opt/dsh-test/launcher",
  "workspace": "/state/workspace",
  "model": "deepseek-v4-flash",
  "loopback_url": "http://127.0.0.1:4000/v1"
}
```

```sh
coordica runtime-session dsh start --data /state/experiment --title "Local DSH resume"
coordica runtime-session dsh resume --data /state/experiment --release "$release_id"
```

Start reserves fresh local state. Each command closes its own process and
prints a receipt on success. Set the shell variable `release_id` to the value
printed by start before invoking resume. The command reuses
the durable Task, Run, Binding and native session ID, and advances the binding
generation. The port measures the executable, workspace device and inode, and
the original JSONL storage root and identity marker. It verifies the measured
identity at launch and before the session RPC. Missing storage is left absent.
It requests native close and waits for clean natural process-tree exit before
recording release. Keep the data, workspace, storage and launcher in place
between commands. If acknowledgement is lost, the ledger retains the unknown
outcome and a retry sends no request.

The host provides process and network isolation. The adapter accepts a literal
IPv4 loopback URL and supplies a synthetic credential and a private per-launch
home.

To test a first turn and a continuation, create two regular files with one
nonempty UTF-8 prompt each. Supply `--input-file` on start to authorize explicit
turns for this experiment. The second file is a separate input after the
original session has been resumed.

```sh
coordica runtime-session dsh start --data /state/experiment --title "Two DSH turns" --input-file /state/first.txt
coordica runtime-session dsh results --data /state/experiment
coordica runtime-session dsh resume --data /state/experiment --release "$release_id" --input-file /state/second.txt
coordica runtime-session dsh results --data /state/experiment
```

The first and second turns each run once, in distinct binding generations. Set
`release_id` from the first invocation. A plain resume sends no prompt. The
read-only results command uses the scoped local grant to return each generation's
ordinal, RPC request ID, outcome, and any retained answer or stop reference.
An absent terminal response leaves an unknown result, which blocks a further
resume. Paired Runner, Workbench, and cross-host continuation need separate
integration and acceptance.


### Read paired DSH receipts from the local Runner

A new DSH experiment can pin the pairing of a Linux Runner. Pass the absolute
path to the existing Runner data directory as `--paired-runner-data` on
`runtime-session dsh start` and on each explicit resume of that experiment.
Before native I/O, the CLI verifies the Runner credential against its Center.
It binds the Node ID and Center origin and CA configuration at start. A
different pairing cannot adopt a binding. The native operation continues to
use the recorded instance, workspace and JSONL storage identity.

To inspect that experiment from the paired Runner, start it with
`coordica runner --data "$runner_data" --dsh-results-data "$dsh_data"` and
open `/api/v1/local/dsh-results` on its loopback console. This opt-in endpoint
uses the configured pairing and queries the local ledger read-only. It
reports the exact binding and Run, its state and outcome, and each turn's
ordinal, generation, opening and release commands, and connection-local
request ID. The request ID can repeat in another generation. Answer text,
host paths and native session identifiers are absent from this local
console response. The scoped CLI results command remains available to the
host operator for answers.

The source is the selected experiment, with no browser-supplied path or
binding selector. The endpoint requires the original, currently authorized
node and validates the durable receipt. An `unknown` result is a persisted
outcome. Connection failure and invalid or mismatched receipts return an
HTTP error. Standalone experiments are outside the paired view. There is
no Center Task mapping or Workbench resume action in this slice.
