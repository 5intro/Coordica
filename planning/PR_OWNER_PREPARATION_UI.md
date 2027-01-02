# Owner PR preparation UI source supplement

This change adds only Owner-facing forms, no new backend capability. The material
form shows the current full changed-file list (1–16 exact paths), complete
head/base IDs, card/project/policy/config versions and requires a fresh explicit
checkbox confirmation. Its result is metadata (complete or partial with per-file
failure/digest), not a workspace, check, review, approval, or grant. Scope changes
reset pending confirmation and result. Server remains authoritative for sensitive
or protected paths and version fences. A timed-out response is unconfirmed: the
same manifest request is deterministic server-side and may be retried explicitly.

The principal form uses the current owner ledger, positive numeric viewer ID,
receipt ID, project/repo/policy/config/record versions, and explicit confirmation,
reason and bounded lifetime. It can revoke an existing record without a current
observation; previous known primary-node history is selectable for revocation,
not confirmation. Unknown/mismatched/expired observations cannot confirm. The
form regards account observation and Owner association only as advisory evidence,
never a cryptographic proof of execution identity or independent approval.
No code dispatch, push, merge, permission change or model invocation is initiated.

This source-only patch was prepared through the GitHub object connector while
the execution environment was explicitly read-only. No local frontend tests,
typecheck, build, native Windows or generated assets were run/updated. It must
not be published as a tested client. The six synthetic frontend tests are
provided for later execution: exact material payload and partial result, scope
reset and unsupported scope, wrong receipt; exact principal confirm, stale
observation revoke, malformed independence assertion. Once writable, run
`cd web && npm test -- --run src/features/PROwnerPreparation.test.tsx src/features/PRInspection.test.tsx src/features/PRViewerAdvisory.test.tsx && npm run build`
and verify regenerated dist against the committed source.
