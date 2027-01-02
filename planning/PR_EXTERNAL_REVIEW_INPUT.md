# Ordinary PR independent read-only review input (Windows-first preview)

The managed candidate review path requires a task, frozen production Run,
candidate and authorization. An imported ordinary/member PR may have none of
these. Binding a PR to a node is observation attribution, not a source grant.

Owner-only `POST /api/v1/pr-inspection/{id}/independent-review-preview` accepts
expected card version, repository ID, head repository ID, full head and base
OIDs, selected review node and tool, and optional explicit draft intent.
It is a read-only projection. It will **never start an agent or authorize a Run**.
It checks the current project identity, target branch, PR state, explicit
development attribution, approved baseline / current goal scope, known
read-only review role and observed node readiness/slots. Distinct machines
do not establish independent reviewer identities.

The plan's enumerated exact filenames are prospective only, not a byte
manifest or material authorization. Protected/sensitive/ambiguous entries
are excluded and not echoed as paths. No comments, PR description, patch
content, local credentials, worktree or commands are read by this route.
Older clients remain unaffected; this endpoint is not advertised as an
existing Runner capability.

Before building a separate ordinary-PR review assignment:
1. Verify repository stable ID and exact PR head/base/head-repo via the trusted
   read adapter, including target branch and current author account.
2. Resolve a verified reviewer account/principal for the selected node (do not
   accept a self-reported username, model, or branch name as identity). Distinct
   identity from author and development principal is required; same/unknown
   identity permits only a clearly designated self-check or manual review.
3. Acquire immutable base/head tree IDs and enumerate complete repository
   changes with both source/destination paths for renames/deletions. Independently
   validate exact byte/blob identity and bounded size, scope and private path
   filters, reject symlinks/submodules/special or ambiguous Windows paths.
   Fork material must have separate verified source permission; this preview
   explicitly reports it as unsupported.
4. Build a minimal immutable, digest-bound review input using only required
   regular blobs, no repository scripts or untrusted tool instructions, and
   an isolated read-only environment. Do not expose a Git index/worktree,
   repository credentials, unrelated tasks or broader source trees.
5. Owner confirms the fixed plan with exact authorization versions, selected
   identity/role and expiry. Atomically recheck all facts at claim. A separate
   review-only receipt cannot create a write task, push, resolve comments,
   satisfy external formal approval, or approve merge. New head/base invalidates
   eligibility; historical evidence must remain.

This slice adds the preview/diagnostic boundary only. Verified identity
enrollment, immutable material producer/consumer, one-use authorization,
independent execution and return receipts remain unimplemented. Until those
exist the response is always `preview_only`, `executable=false`,
`material_verified=false`, and `independent_identity_verified=false`.
Manual human review and existing managed fixed candidate review remain separate.
