# Windows Codex formal execution diagnostics (P1-15 supplement)

## Failure and evidence

A successful `codex sandbox` probe validates the sample file/isolation only.
The actual task starts a separate `codex exec --json` invocation through
Registry.Execute, with the configured native profile, model, reasoning effort
and component proxy settings. A process can exit 0 while the internal command
reports a negative exit status. A native helper startup/cancellation tag
refines this classification; a normal positive test exit or quoted output is
not a host failure. A later successful command clears the recoverable internal
failure. If CLI actually supplies a structured turn-context approval policy
that contradicts never, the adapter stops rather than changing permissions.
CLI versions that do not emit that observation display “not reported”; no
approval policy is inferred from argv.

## Recovery

On the original Windows machine open Agent Management → 正式 Codex 执行诊断.
Choose the affected role. Keep original failed model/effort, or explicitly use
the configured model for an initial check. This is an operator-initiated
bounded model turn on a synthetic Git workspace under the existing data root;
it does not charge a business task repair, modify sandbox or firewall,
automatically elevate, or alter a real task. It creates a random input file,
executes a fixed sample path through the normal adapter and validates the actual
command receipt and file state. Read-only and workspace-write are separate.
If the recorded proxy/effective configuration changes during the check the
proof is rejected. A prior positive basic probe cannot clear a confirmed
formal execution hold. Failure is held per original role across process restart;
the other role retains normal admission. After a witnessed approval-policy mismatch, a probe that does not report the actual policy cannot clear the hold even if its file evidence passes. A passing repeat clears that role's
hold and refreshes the normal basic admission proof. Original tasks remain
subject to their existing recovery authorization and evidence rules.

Runner reports its running version, commit, platform, executable digest and
size separately from claim negotiation. Center matches the reported hash to
the official signed exact-tag manifest; unavailable/invalid/mismatching
manifest is not a verified match. This is not remote machine attestation.
The new optional telemetry call is advertised by a header on a successful authenticated
presence response without changing its legacy JSON body. Old Centers receive no extra
calls; an old relay may reject supplemental telemetry without affecting presence or
claim. Old Runner does not send it. Nonrelease build labels do not cause network
manifest lookup.
No credentials, full environment, proxy endpoint or filesystem path enters
these receipts. An intentional model turn requires a local authenticated
console action. Background basic checks do not make model calls.

## Verification notes

Synthetic protocol fixture reproduces internal exit -1 plus helper error
with outer exit 0, actual-policy mismatch, ordinary failures and recovery;
formal diagnostics require real file changes and a command receipt, not
model assertions. Native Windows acceptance should use the affected
installed Codex CLI 0.180 alpha with elevated sandbox in a synthetic data root
and compare first bare sandbox and then formal diagnostic; check local
system approval interaction and proxy changes without turning off isolation.
Actual owner CLI, UAC interaction and saved sandbox proxy state have not been
verified by these synthetic fixtures.
