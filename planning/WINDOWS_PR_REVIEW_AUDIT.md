# Windows P1-24: Center PR review audit projection (partial)

This extension combines the observation-only Center scanner and fixed-round
review policy. The existing scanner writes one stable thread-metadata record
per canonical root in its Center transaction, emits a versioned event only
when observed metadata changes, and never treats replies as a new finding.
Missing parents or cycles are retained in raw observation history but do not
create a new unverified issue. Missing threads are not treated as resolved.
Changes to Head/Base cause old issue observations to show "待逐项复核";
the preview of a repair reservation key remains stable across changes, but
**no actual reservation or repair is created**. SQLite reopen retains records.

Owner-only review audit exposes the current fresh comparison, exact fixed
candidate where the original binding and candidate authority match, existing
stopped immutable review receipt, actual App/report evidence on current Head
only, raw observed GitHub approvals versus verified formal approvals, and issue
history. The current schema cannot establish independent execution account
identity or the base actually reviewed by external provider v1, and ordinary
GitHub review records do not independently establish reviewed base / present
permissions; none of those observations become a false positive. Existing
enrolled actor/App/check/report and monotonic receipt checks are reused for
head-only evidence. The original project publication policy remains unchanged.

The Owner can record an internal human review request for a fresh, exact,
non-draft comparison. Stable request key incorporates card + Head/Base; version
and current observation are revalidated before recording. This request is
**recorded only**, not sent on GitHub, not sent to a model and not an execution
authorization. It cannot clear a review issue, consume budget, assign a task,
change candidate material, push, merge or resolve a thread.

Existing candidate review, fixed-input handoff, budget, scope, stop, actual
check and publication gates remain the only authorities. This slice does not
replace them. See PR_REVIEW_POLICY_SLICE.md for the future strict integration
contract. No real dual-end Runner review/repair was executed; user identity,
formal approval, review/base provenance, actual issue resolution/reopen,
authorized automatic dispatch, and real Windows integration remain to verify.
Old clients have no dependency on these additive Owner routes.
