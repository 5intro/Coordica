# Windows P1-17 — publication reconciliation does not starve independent preparation

## Root cause

The direct integration scheduler previously treated accepted (not prepared) code material as a new publication whenever an unrelated publish intent was unresolved. Preparation itself imports the already delivered bundle, reads the latest target ref, checks scope, and builds in an isolated workspace. It does not push. The publication mutex and durable unresolved intent fence remain the sole direct-publication gate; preparation, validation and read-only review need not wait behind it.

The same explicitly recorded task dependencies used by dispatch must be integrated or verified before preparation/validation, and they are rechecked before publishing. A failed fresh target-ref fetch remains a repository dependency with durable backoff, not permission to assume cached main is current. Already-prepared candidates may still validate locally during a repository outage. When the target moves, the later publication gate invalidates any stale fixed candidate and its checks/review, requiring a rebuild; it never uses an earlier approval as permission to publish against changed main.

## Outcome and counters

* An intent whose Git push has provably not launched is closed as not applied.
* A Git porcelain rejection of the exact destination reference, together with a successful remote observation, distinguishes explicit lease refusal and remote rejection. A transport failure, unknown process stop or unchanged ref alone cannot establish rejection.
* An unresolved intent is recorded and periodically queried read-only. No new push/merge is created until the original publication is positively reconciled. A query returning the desired ref or a verified descendant establishes application; unchanged main does not.
* Direct intents persist a last successful observed ref and its time, last attempted reconciliation time, reconciliation-attempt count and known push-attempt count separately. A crash before the push-attempt receipt, or historic intent without that receipt, reports unknown rather than zero. A push-attempt count records that the client entered the push invocation, not proof of remote application.
* Center candidate and task detail show expected/desired/last observed refs, time and read-only retry schedule, count of reconciliations vs recorded push attempts, and linked affected candidates or explicit unmet task dependencies. No secrets or raw transports are displayed; only valid complete object IDs are rendered. Existing Center network recheck remains available in connection settings.

## Regression and upgrades

Targeted Go race tests exercise real local Git repositories and simulated durable lost-response boundaries, independent B preparation/validation/review, restart, stale approval invalidation when A lands, explicit dependency wait, ref-specific porcelain rejection, and an actual isolated bare repository pre-receive refusal. Frontend tests check the observation fields, links and old-record behavior; generated contracts and frontend distribution are rebuilt. No real production repository is used for writes and no remote host credentials are touched. Real Windows installed-client two-node execution, live network disruption, and external hosting providers remain to be verified. Optional persisted fields are additive; historic intent absence of observations stays unknown. No pairing or task-history migration is required.
