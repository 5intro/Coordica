# Node-owned delivery: integration contract

The December 31 Windows requirement adds a project-level delivery choice without
changing the default Center-managed publication. Work-share binding is mandatory
for node-owned delivery. A task's display node name is never authorization.

## Implemented isolated layer

`internal/nodedelivery` owns a node-local journal and concrete check/GitHub
adapter. An immutable grant contains project, task, stable paired node ID,
implementation Run and candidate IDs, generation, authorization/policy versions,
repository, target and dedicated working branch, source and target SHAs, exact
previous branch head and approved checks. Local credentials are bound to their
configured repository; grants never carry credentials. The process environment
of checks uses a positive allowlist. This is not same-user credential isolation.

The journal records test intent and success/failure before publication, prevents
a second in-process or cross-process delivery of a task, preserves fixed local
evidence, persists phase transitions before remote operations, reconciles a lost
branch/PR/merge response against the original identity, and reports success
only after observing the exact merged PR. A self-review is recorded only as
local evidence and cannot post a GitHub approval or a successful review status.
The adapter uses the repository's ordinary guarded merge path, not admin override,
force-merging, or policy mutation.

The production candidate now includes the exclusive project mode, authenticated four-operation node route, relay allowlist, Runner local credential/configuration and polling worker, fixed candidate bundle, receipts, independent Center observation and landing intent. Linux synthetic real Git + mocked host integration is verified; native Windows and real GitHub authorization remain unverified.

## Production wiring invariants

1. Persist project delivery choice using the existing paused/quiet, optimistic
   project version gate. Legacy empty choice remains Center-managed.
2. Add a node capability protocol version and a Center-owned exclusive delivery
   grant ledger. In the same transaction, verify the authenticated paired stable
   ID, confirmed work-share binding, candidate authority, exact implementation
   Run, project policy, and no outstanding prior generation or publication
   intent. A missing, revoked, offline or incompatible node remains waiting;
   neither Center nor another node may claim its mutating delivery operations.
3. Existing Center candidate preparation may construct a different SHA than the
   original implementation. Transfer the **actual fixed candidate** to the node
   in an authenticated, bounded snapshot; never test/publish the source Run SHA
   as a substitute. Reuse Git snapshot validation. Reserve a dedicated delivery
   workspace and test plan; no access to a different project's inputs.
4. Node tests and self-review return factual, redacted receipts. Center checks
   exact grant and candidate identity and records those results, without
   promoting self-review to independent review. Center must still verify actual
   GitHub observations and apply independent candidate-review, protected-path,
   external-review, blocking-test and version gates. The existing
   `coordica/review` check may only be published by the existing independent
   approval mechanism, not by the node's self-review.
5. Before each branch/PR/merge mutation, issue a bounded, single-operation
   authorization through existing authenticated direct/relay transport. Persist
   prospective effects; revalidate node and candidate on every operation and
   receipt. Merge authorization must reuse the exact transactional landing
   fences (including check-run, protected-path and review evidence) and record
   an intent owned by the designated node. If a revocation races an external
   write already in flight, retain unresolved intent and stop new delivery until
   reconciled. Do not imply revocation can undo an applied GitHub operation.
6. Uncertain node effects reconcile before reassignment, cancel/retry, or
   changing publication mode. For merge success, independently fetch the exact
   merge commit and verify its ancestry and actual target through the existing
   Center reconciliation path. Never accept a node receipt alone as integration.
7. Runner loop receives the original grant, persists receipts before sending,
   reconnects using existing identity and routes, and exposes project-scoped
   status without displaying credential values. Keep local credentials entirely
   outside project/API receipts. An unavailable local credential is actionable
   waiting, not fallback to Center credentials or another node.

## References consulted

Actual upstream source: T3 Code `apps/server/src/git/linkCreatedPullRequest.ts`
and `refreshPushedPullRequests.ts` distinguish created/existing PR identity and
refresh observations after a push. Orca ADE
`src/main/github/client/merge/merge-pr.ts` fences merge to expected head SHA,
checks review/merge blockers and invalidates observations after mutation.
Coordica retains its stricter existing fixed candidate and authorization
semantics; no source is copied.

## Candidate evidence

Linux real Git and supervised local check test in a Chinese/space workspace,
negative dirty tree and check failure. Mock host tests cover lost responses,
same-task concurrent replay, wrong node, revoked authorization, missing
independent merge authorization, changed grant, failed local tests and
unexpected branch head. Windows amd64 test executable cross-compiled, not
executed. No GitHub credentials or external model used; no real PR created.
