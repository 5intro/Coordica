# P1-24 PR inspection: fixed-round review and repair policy

This change establishes a **deterministic, read-only policy component** in
`internal/prreview`. It does not yet start a scanner, run a reviewer, import
GitHub comments, schedule a repair, move a branch, or allow a merge.
The policy is usable by a future authenticated Center adapter and is
intentionally separate from credentials, web UI, network, and model processes.

## Authority and source boundaries

- A review round is `(repository stable numeric ID, PR number, exact head OID,
  exact base OID)`. Repository name is only a current validated presentation
  and link context. A changed head **or** base requires reassessing evidence;
  a successful GET alone is not evidence that an earlier review covered the
  new base. A complete, fresh observation is mandatory.
- Keep each source typed: GitHub **formal human** review, internal human
  opinion, verified stopped read-only node review, enrolled App/check/report.
  Only current formal GitHub approval counts toward GitHub approval count.
  Comments, bot messages, absent comments and CI results cannot count.
- Account and execution principal identities must be independently verified
  opaque bindings, not login text, branch prefixes or node claims. A node with
  the same author node, GitHub account or execution principal is self-check.
  Missing account/principal proof is explicitly unknown, not independent.
- Select cloud, node, human, required independent source, specific reviewer,
  and combinations through policy. Reuse the existing
  `domain.ExternalReviewPolicy`/`ExternalReviewVerdict` currently supported
  enrollment. This slice does not add a new provider or infer paid quota.
  Existing trusted check and matching current structured report are both
  necessary. A current independent formal human review can meet human mode
  but must not be confused with internal human review.
- Preserve historical receipts; repeated exact IDs are idempotent.
  Conflicting duplicates cannot produce a green verdict. Old unresolved
  formal changes requested and durable blocking issues remain blockers; a
  new head, new review receipt or same-thread reply does not resolve them.
  A closed/draft PR and read failure keep the history while withholding a
  positive decision. A draft may have previously gathered evidence, but the
  policy does not treat it as mergeable.
- A finding's opaque stable ID and episode form a durable repair reservation
  key with repository/PR only. A new head, repeated observation or reply
  must not change that key. Explicit reopening advances the episode; durable
  reservation and finding state transitions must be committed transactionally.

## Required integration with existing owners of authority

The scanner/inspection implementation should map its **verified** immutable
PR observation into `prreview.Snapshot`; when any required page fails,
current repository/head/base cannot be verified, or history is incomplete,
set Complete false. Do not deserialize arbitrary API/model/comment bodies
into the verifier-only flags. Keep an authenticated remote observation
receipt with actual source ID, commit, base binding, identity, timestamps
and required pages. A raw GitHub review's `commit_id` does not establish
the base the reviewer saw; if the current round is not proven, preserve the
record as history and require a new verified review. Do not invent that
provenance during a later scan.

Use `internal/github/facts.go` `Inspect`, current
`domain.PullRequestSpec`, `internal/github/review_checks.go`
and `internal/app/review_external_receipts.go` for the existing trusted App
and receipt fence rather than inventing trust. Formal approval counts must
come from independently authenticated numeric actors and actual permission
checks. The current legacy `RemoteReview.Author` login is not enough.
Node review should reuse the read-only role selection, preflight, immutable
review assignment/receipt and stop verification used by
`internal/app/review_context.go`, `review_application.go`,
`review_receipts.go` and `review_evidence.go`. Do not give the model a
publication token or treat a review result as an instruction.

For an externally observed finding, evaluate against fresh snapshot, explicit
versioned binding, authoritative task/issue record, actual fixed candidate
and original stopped Run, and the resolved development node.
`EvaluateRepair` only returns an advisory eligible decision with a stable
reservation identity. A transaction must re-validate all optimistic
task/binding/candidate/issue/source versions, the issue state, fixed material
and stop proof; atomically check/reserve the idempotency key and call the
existing authorized repair state machine. Reuse `developmentNode`,
`rejectedRepairSource`, `implementationRepairCandidate`, `validateTaskScope`,
`goalAuthority`, `requireQuiescence`, `taskTimeExhausted`,
`scopedProductDefect`, and the existing `queueRepair` / task claim gates.
The material proof is the exact current PR fixed input, not main or an
unrelated candidate. A selected PR without an existing candidate and source
stop proof is waiting for input rather than eligible to restart from main.
The no-unknown-publication gate here refers to the affected task/PR's previous
write intent; unrelated local/fixed candidate preparation uses its separate
integration gate.

Do not consume budget in previews or in the pure policy; quota reservation,
original-node targeting, immutable snapshots and actual Run creation stay
with the existing service transaction. Do not synthesize an Owner actor or
give a new host authority implicitly. User confirmation and existing migration
controls remain mandatory for a change of owner or privilege.

A positive `ReviewDecision.PolicyMet` is only one local review gate.
The existing final merge path (`internal/app/integration.go`,
`publication.go`, `node_center_final_merge.go`) still has to reconcile
latest main and head, run the actual check plan, inspect actual GitHub
branch protection and external approval requirements, check explicit actor
merge authority, and serialize writes. Do not call an external service to
merge, request review, resolve threads, push, or execute a model from this
pure package. Project publication mode remains unchanged.

## Reference and verification scope

Reviewed Orca's hosted-review documentation and
`src/main/github/client/create/submit-pr-review.ts` (exact reviewed commit
check before a formal verdict), and t3code's
`apps/mobile-nitro/src/features/pull-requests/pullRequestPermissions.ts`
(environment capability and viewer permission are intersected).
These are design references only; no source was transplanted.

Focused synthetic tests cover current/stale head and base, wrong repository or
PR, incomplete or stale observations, drafts, same actor on different nodes,
same execution principal, unknown identities, required independent role,
human/formal/cloud separation, missing/untrusted/incorrect report proofs,
duplicate/conflicting evidence, unresolved blocking issues, and original
fixed input repair authority/budget/scope/stop/material checks.
Windows test executable cross-compilation is a compile check only.
Real Windows dual-end scanning, durable reservation, node review execution,
owner-authorized repair dispatch, push, CI, re-review and merge, real account
identity mapping and persistence require the subsequent integration.
