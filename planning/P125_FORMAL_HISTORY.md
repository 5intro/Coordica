# P1-25 Windows formal history split

The Runner's per-role refusal/hold remains separate from display and diagnostic
history. Task failure history records only typed host failure from the actual
original Codex Run; ordinary inner positive command failure, caller cancellation
and business failure do not create a role hold. Latest formal diagnostic records
are stored independently per role, survive restart, and are not task receipts.
Successful or failed diagnostics never overwrite the original Run failure or
change its budget. Existing original Run completion history is unchanged.

The optional `X-Coordica-Formal-History` response header negotiates a supplemental
runtime report field. It carries finite stage/source/code, timestamps, optional
numeric exits, original Run ID, approval observation, and stop/command proof
observations, not process output, paths, credentials or arbitrary error text.
Center checks role/node/Run/tool and preserves records on missing or older
telemetry. Unknown evidence stays unknown. An explicit successful actual
formal diagnostic can include the exact failed Run ID from the original local
hold; it does not by itself authorize scheduling or establish remote stop.
Other roles' histories and holds are independent; existing global unknown-stop
or unsaved-hold fences remain intact. Installed earlier hold records without a
Run ID remain fail-closed for any exact-ID Center recovery gate.

Source-only connector patch prepared while the local execution environment is
read-only. Agent evidence field patch and Center admission gate are coordinated
separate slices, and generated schema/UI are handled during integration.
Tests have not been run in this environment. After integration, run
`go test -race ./internal/runner ./internal/app -run 'TestFormalHistory|TestRuntimeIdentityNegotiation|TestFormalExecutionHold|TestFormalPolicyMismatch' -count=1`
plus the corresponding Windows test cross-build/native fixture, contract and
frontend checks. This is not a tested release.

## Integrated Windows maintenance candidate and on-machine acceptance

Reference reproduction: official P3.15, commit bdf37ba, Codex CLI
0.180.0-alpha.5.1, elevated native sandbox, model/sandbox proxy inheritance,
reported helper initialization failure before the first command. The observed
offline firewall port-set difference is evidence, not a verified cause.
The pinned upstream CLI dispatch ignores the root approval flag for exec;
the candidate explicitly passes the existing intended policy through the
managed-constraint-aware CLI config. It also resolves the child model
environment and shell proxy options from a single captured profile.
If an effective managed policy differs, the candidate refuses the run; it
does not alter requirements, UAC, ACLs, or the firewall.

The Center now settles the recognized finite formal failure codes with
existing stop evidence and a role-specific gate; no business repair count is
spent simply to repair an environment. A later generic diagnostic cannot
erase the prior failed task observation. A success record must be durable and
match the original Run and role before the Runner removes its refusal marker.
The Center independently checks a fresh, appropriate preflight and existing
fixed-input/authority/stop fences. A legacy hold without exact Run identity
is not silently upgraded to an authorization. The other role stays separate;
unknown stop, manual pause, or missing fixed input still prevent replay.

Operator acceptance after obtaining the signed candidate on an isolated
Windows test node (no live business repository, no changes to OS security):
1. Verify the signed manifest and actual program version; record CLI version
   and trusted installation source only. Preserve the existing identity and
   data for an authorized test node. Pause any synthetic project first.
2. Open Agent management as its local Owner. For each affected role, record
   basic preflight and formal verification separately. Re-read status first:
   GET must not invoke the model. Simulate 403/404, timeout and missing
   response on an isolated fixture; the entry and the last observed result
   must remain visible and must not authorize a launch.
3. Keep the native sandbox mode and existing model choice. For each authorized
   model/sandbox proxy mode (inherit, explicit, direct), run an explicit
   formal diagnostic once only if the operator authorizes its model usage.
   The diagnostic uses disposable random marker files and actual readback
   or read-only denial, and records stop and observed approval evidence.
   Do not print environmental proxy values or credentials. No-model version
   discovery or a standalone sandbox probe is not equivalent to this step.
4. If a diagnostic fails before the command starts, record sanitized role,
   date, stage, typed code, inner/outer exit, and stop status. Keep the
   original failure record. Do not accept an outer exit 0 as proof. If a
   helper/UAC/security prompt occurs, stop: no bypass, configuration change,
   or privilege expansion. One failed diagnostic must not imply its cause.
5. After the operator-confirmed environment has recovered, repeat the
   diagnostic with the authorized same-role policy. A real readback and
   confirmed stop are required; otherwise keep the gate. Change proxy mode
   only via the normal product configuration and only on the test node,
   then verify stale positive evidence cannot admit work. Restart with the
   same identity; the prior failure and recent diagnostic remain distinct.
6. Create an isolated, explicitly approved test task with a fixed candidate
   and an original role stop receipt. Verify original-node recovery once,
   a different node cannot claim, the unchanged role remains eligible, and
   repairing the environment doesn't consume business repair quota. Unknown
   stop/no fixed input/manual pause must remain blocked. Cross-version
   heartbeats may omit the new history field; absence is not verification.

The connected Windows host inspection could not locate the Codex CLI from
the execution account (AppX query denied, writable isolation unavailable).
The automated native Windows fixture tests and cross-compiled executable
are not proof of a real installed-model execution or of helper recovery.
The formal model-backed matrix above is a separate acceptance step; if
the exact equivalent independent Codex invocation fails, submit an upstream
report with the sanitized finite evidence, not the full native sandbox log.
