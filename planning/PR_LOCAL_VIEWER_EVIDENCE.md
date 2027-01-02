# PR local authenticated viewer (Windows-first)

The Runner's existing read-only patrol uses the explicitly configured private
PR inspection credential (or existing same-repository delivery credential).
After a fixed PR observation succeeds, and only on negotiated Center support,
it performs one bounded GET of GitHub's own `/user` route. Only a positive
numeric User ID is reported. The request is read-only, redirects remain disabled,
and missing, rejected, non-user or malformed results leave the viewer unknown
without invalidating the PR observation. Credentials, local paths, login,
email, response content, launch environment and proxy details are not sent.

Center stores the observation with its already authenticated node, exact
repository/PR/head/base, authorization and patrol grant identity. It is a
node-reported local viewer observation, not independent cryptographic proof
of who executed a Git change, a human identity, a permission check, or a
formal approval. A matching positive numeric ID flags a shared observed account
even on separate machines; different numeric IDs do not prove independence.
Missing or invalid IDs are unknown. Existing formal review requirements,
execution identity and explicit authorization are unchanged; these
observations must not be used alone to satisfy the independent-review policy.

The separate response header keeps prior strict observation decoders
compatible. Old Center receives the original payload, while a new observation
can preserve an optional numeric ID. A previously persisted extended receipt
is not rewritten during downgrade: the outbox keeps it until compatible Center
support is advertised again. This preserves idempotency and no re-polling.
Old Runner may continue sending receipts without the field.

Tests use simulated local HTTP endpoints only. No live GitHub account, remote
write, approval, code execution or cross-host credential was exercised.

## UI and freshness
Runner only shows a viewer ID from its own current scoped observation;
a failed, expired, paused, superseded or unsupported observation becomes unknown.
The Owner card displays the latest matching scope flagged by Center and identifies
shared IDs between distinct nodes in the bounded returned page of history.
Historical observations are explicitly labeled; they're not claims about current
credentials. The timestamp is Center's receipt time, not authentication freshness.
No foreign Owner history is read by Runner. These are local observations only.
