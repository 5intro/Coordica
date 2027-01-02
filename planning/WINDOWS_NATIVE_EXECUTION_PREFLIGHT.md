# Windows Codex native execution preflight (P0/P1)

Full candidate base: 0fe83a1a2ec31f34b935dccd641e83bfb0e9b33d. The separately merged emergency P2.1 compatibility hotfix (base 46d276a5320b557ab7a3ad681d0511020d0505fb; main d9faf426d4270d96229ce46d0932f5990f997bf5) retains the old claim protocol and only tests the actual workdir after claim. This full candidate supersedes that limitation with the role-specific preclaim API and unchanged mandatory actual-workdir probe; it preserves the hotfix fixed local diagnostics and stop evidence. Owner report 2026-12-31 18:04 (China time): version/model discovery succeeded but development returned command approval failure with CLI exit zero, whereas an explicitly installed native sandbox allowed controlled workspace writes. Existing code supplied windows.sandbox to Leader only.

Implementation: Codex development, review and Leader now pin one supported local mode (elevated or unelevated; existing default elevated retained), use the existing role-specific workspace-write/read-only and approval=never templates, and reject custom launch templates that are not provably the same approved policy. No setup/privilege elevation/firewall command is called and no unsandboxed fallback exists. The Windows-only preclaim API receives a caller-owned disposable workdir, and Execute repeats the check at the actual workdir. Both capture the role-specific process env unchanged. Probe uses the documented explicit native permission profile, :workspace or :read-only, preserving managed configuration, and a fixed ASCII CRLF script. A random input file must be read, new output and an existing sentinel must be written/read back for development, or both writes denied with preserved originals for review/Leader. Only proxy-key presence is compared, never proxy values. Probe receipt/status must match independently inspected files; zero exit alone is insufficient. Unknown tree lifetime fences new work; cleanup occurs only after known stop.

Evidence limits: the standalone sandbox command and model exec are different documented entry points, so the probe cannot certify the native CLI's entire effective configuration or model/network authentication. They share the exact selected Windows mode, role permission profile, cwd, and captured process environment, and actual exec independently validates model options. An explicit structured error envelope can classify approval failure even on zero top-level exit; command output (including failed/nonzero commands) and model prose never establish host or approval failure. Plain stderr can refine only an independently failed CLI/protocol. A recovered reconnect notice does not fail a completed turn. Caller cancellation/deadline is interruption, not an environment failure; the probe's own timeout is an environment failure. Unknown tree state always remains fenced; stopped canceled admission probes publish no negative capability on a fresh caller context. Raw CLI/command output is not included in the new classification text.

The standalone native sandbox command may perform the installed implementation's own ACL reconciliation; neither release invokes setup or changes OS configuration itself. Real verification requires a dedicated authorized test host.

References checked: official OpenAI Codex rust-v0.180.0 codex-rs/cli/src/lib.rs (WindowsCommand: explicit named profile, include-managed-config), codex-rs/cli/src/debug_sandbox.rs (native Windows session receives cwd, permission profile, env, includes managed config; :workspace example). T3 Code fixed 66cc44d75b95b76933443b6864054a5354d52c27 apps/server/src/orchestration-v2/Adapters/CodexAdapterV2.ts (distinct approval/sandbox runtime policy); Orca ADE 387ffc7012111f829e79d22b80f17fad5786cdc5 src/main/codex/app-server/shared-servers/codex-shared-server-writer-stop.ts (bounded terminal/stop proof). No external code copied. No real model, credentials readout, firewall changes, or actual user installation touched.

Tests: synthetic random marker/overwrite/create/read-only negative controls, proxy missing/redaction, zero-exit structured approval failure. Native Windows synthetic EXE/CMD fixtures exercise argv and receipt handling; synthetic Runner completion and asynchronous cancellation verify original task and stop fences; cross-compilation is not Windows execution proof. Real installed native Codex sandbox and actual integration under the user's Windows policies remain distinct acceptance gates.

## P1-15 follow-up: effective approval and immutable network snapshot

Pinned official Codex rust-v0.180.0-alpha.5.1 source identifies a concrete
launch-contract issue: in `cli/src/main.rs` (Exec dispatch), root interactive
approval is not forwarded with the shared exec options; root config overrides
are forwarded. In `exec/src/lib.rs`, explicit CLI config is used by
ConfigBuilder. Therefore the old root `--ask-for-approval never` may be accepted
yet not become the formal execution policy. The Windows adapter now retains the
compatibility flag and pins the same existing noninteractive intent explicitly
as `approval_policy="never"` in its shared native configuration args. This is
not a mechanism for disabling managed approvals: `core/src/config/mod.rs`
(`apply_requirement_constrained_value`) constrains the value and falls back to
the required policy if the requested value is disallowed. Existing observed
policy mismatch handling must still reject a non-never effective policy.
No policy files, UAC, ACLs, firewall, authentication, or proxy endpoints are
altered. The sandbox role modes remain workspace-write/read-only.

The basic standalone command still keeps `--include-managed-config`: it is
not equivalent to formal `--ignore-user-config`, which ignores user config but
retains managed requirements. Neither flag is removed. Named profile and legacy
formal sandbox selection are distinct upstream runtime paths; identical config
arguments alone do not prove their effective policy or helper initialization is
identical. A fresh formal diagnostic remains necessary, and helper launch
cancelled/1223 or initialization exit 1 cannot be attributed to one specific
upstream cause from this source comparison alone.

A second local bug was model-profile re-resolution after capture of the actual
child environment. The same validated model profile now supplies both the
child environment and the computed shell proxy overrides, with the separately
selected sandbox profile fixed for the paired probe/formal launch. Invalid
profile aborts before launch. No proxy values, environment dumps or credential
data are added to diagnostics.

Official version-pinned source references:
- https://github.com/openai/codex/blob/rust-v0.180.0-alpha.5.1/codex-rs/cli/src/main.rs
- https://github.com/openai/codex/blob/rust-v0.180.0-alpha.5.1/codex-rs/exec/src/lib.rs
- https://github.com/openai/codex/blob/rust-v0.180.0-alpha.5.1/codex-rs/core/src/config/mod.rs
- https://github.com/openai/codex/blob/rust-v0.180.0-alpha.5.1/codex-rs/cli/src/debug_sandbox.rs

Synthetic tests cover captured profile drift, independent updater/Git/model/
sandbox profile, approval and explicit sandbox argv, direct shell exclusion,
and rejection of credential-bearing shell override. The Windows native
synthetic command fixture now requires the explicit approval override. This
does not test real UAC/helper initialization, desktop package updates,
system-managed proxy selection, nor actual model-backed Codex commands.
