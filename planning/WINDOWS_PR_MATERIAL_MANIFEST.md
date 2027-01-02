# P1-24 fixed PR changed-file material preparation (Windows-first)

This is a bounded Owner-only preparation step, distinct from any reviewer
authorization. It does not create a Run, issue a node grant, run code, approve,
push, or merge. Existing cards, candidates and permissions are unchanged.
A complete manifest is metadata, not a workspace or an independent review.

The Owner submits the current card version, full head/base OIDs and the exact
entire currently observed changed-file list (1–16 files). The service verifies
scope against protected-path policy and sensitive-path filters before reading.
Each file is freshly fetched through the existing GET-only immutable file
preview adapter. The current head must be from the same stable repository.
Regular text head blobs are verified against their full Git blob OID. Complete
patch bytes are checked by the adapter, and digests are of the raw, non-redacted
preview bytes; any redaction, incomplete content, unsupported source kind,
missing evidence or digest mismatch prevents a complete manifest. The manifest
does not prove that the patch was independently reconstructed from the merge
base, nor that a complete repository checkout can be reconstructed from it.
Removed, copied and renamed changes are deliberately incomplete until prior
tree material can be safely verified. No raw content is retained.

The whole operation is limited to 45 seconds, 16 files, and the existing
128 KiB per source/patch limits. A final complete remote observation verifies the
same pair and file set; the SQLite write rechecks project rule/config/card
versions and scope. Identical requests and results have identical IDs; failed
file states are recorded separately without providing raw data. Remote pair
staleness or changed protection prevents persistence. No existing record is
mutated. This does not create any agent instruction. A future authorized local
read-only review must freshly verify both material and scope, and must not treat
a digest as proof of access rights or claim that secrets have been exhaustively
detected.

Endpoint: `registerPRMaterial` is registered on the Owner listener only;
`POST /api/v1/pr-inspection/{id}/material` accepts `expected_version`, `head`,
`base`, `paths`. There is no Runner wire protocol change and no new UI in this slice.

Tests use a synthetic host and temporary SQLite: Owner vs node, exact path list,
duplicate, traversal, glob, sensitive paths, complete metadata-only storage,
same-result dedup, incomplete and redacted data, unsupported change type,
remote pair drift and late scope change. Windows native dual-node acceptance,
prior-tree/rename material, reviewer invocation and authorized local consumption
are not implemented or evidenced here.
