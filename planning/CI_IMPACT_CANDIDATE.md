# Targeted CI candidate (not published)

The existing check jobs retain their exact names: `verify (ubuntu-latest)`,
`verify (macos-latest)`, and `verify (windows-latest)`. No branch-protection
changes or conditional whole-job skips are needed.

## Measured bottleneck

PR #140 workflow 52949635619, successful Windows job 163935800129, log UTC
2026-12-31: initialization 10:44:55; first race batch 10:49:08. A–F 11m12s,
G–M 7m49s, N–S 14m18s, remainder 3m47s, post-job cleanup began 11:26:14.
Total about 41m19s, of which race batches consumed 37m06s. The three operating
systems are already parallel; Windows batches are serial.

## Candidate integration

1. Keep each existing verify job and checkout/setup/quality steps. Always
   perform schema generation/diff, vet, application build and provenance/CLI
   verification. Keep signed-release verification separate and unconditional.
2. After checkout, run `python scripts/ci-impact.py --base <sha> --head <sha>`
   on each operating system, against the checked-out exact PR merge commit
   (`github.sha`), with PR base SHA. For push use event before SHA, not the
   previous commit blindly. Manual full verification invokes `--full`.
   The planner returns full for non-ancestor/missing/shallow bases, invalid
   paths, errors, unrecognized source/fixtures and shared core/build changes.
   The complete JSON plan should be printed in the job log.
3. Do not change the four complementary race filters or supervised test-go.py
   guard. Execute each with the exact package argv list in scoped mode; run
   with ./... in full mode. Preserve the Go compilation cache but pass
   `-count=1` so selected tests run against the new HEAD. An isolated Git/Go
   fixture confirmed that an unchanged test package invoking a child Git
   command returned cached success after the external input changed;
   `-count=1` exposed the new failure. Pass an exact Python argument list
   directly to the existing supervisor entry point in the same process,
   rather than interpolating paths into shell code or introducing an extra
   interrupt-hiding parent. If any planned test
   command fails, the existing verify job fails. Never report skipped jobs as
   successful replacements for required checks.
4. Keep npm ci + build because the Go binary embeds web/dist. For source
   changes under web, run the complete frontend suite and embed/CLI tests.
   Full plans retain Python, example, frontend and Go tests; scoped plans run
   corresponding package test batches. Python/example suites remain unconditional; their fastest verified regression path is unchanged.
5. The current test_ci_batches.py assertions verify the same four filters and actual argv use. Retain its real
   synthetic example/fuzz/subtest union and failure tests. Add an actual
   subprocess command-construction test detecting a missing or failed batch.
   The synthetic wrapper tests verify nonzero failures propagate and malformed plans fall back. Test the changed workflow via an independent draft PR, confirm all three
   required check identities and no skipped required checks, then compare
   matched small-change durations. No changes to production branch protection,
   signing keys or authorization.
6. Preserve full CI as manually requested/cross-cutting verification and
   optional separate scheduled workflow; do not automatically force whole
   repo tests for each tiny release when unchanged signed release gates and
   impact tests suffice. Keep explicit full validation for changes to the
   planner, workflow, release or signing scheme.

## Why not split the batches into parallel jobs now?

A naïve four Windows job split could reduce 37 minutes of serial tests to
the slowest batch (~14m18s on the observed run) plus setup, if hosts are
immediately available. But it multiplies checkout, Go/cache/setup and runner
minute consumption and may queue when hosted capacity is constrained. It also
changes the required check identity or introduces an aggregator needing
explicit verification of skipped/cancelled/failure states. Running several
batches in parallel on the same host is not appropriate: existing disk and
process ownership safeguards intentionally bound concurrent test roots.
Impact-based selection within the existing verify job is a smaller initial
change. No timing improvement is claimed before actual CI measures it.

## Current candidate evidence

Local synthetic mapping tests cover production and test import reverse
closures, web embedding, single-package test changes, explicit core/shared
and unknown full fallback, malformed inventory and exact changed-pair checks.
The local current Linux inventory contains 39 packages. A Windows sandbox
probe change plus Runner test selected 12 packages; a web source change
selects web and cmd/coordica, plus the native binary lifecycle tests in
internal/selfupdate. Those tests build the current command from the exact
checked-out source, an explicit test-only dependency not in Go's import
metadata. A Runner test-only change selects Runner. The Python/example
suites are always listed as enabled, matching their unconditional jobs.
Per-OS inventories may differ; Windows/macOS await actual CI verification.

The candidate workflow YAML parses; the existing three verify identities and
unconditional quality, Python, example, build, contract, vet and provenance
steps are retained. Eight planner/argv/fallback unit tests passed locally.
The actual supervisor invocation correctly returned nonzero and refused to
start with only 4.9 GiB free in the Cloud /tmp (workspace free 2.2 GiB), below
the unchanged 8 GiB safety floor. For the same reason the real subprocess
union/failure regression fixture could not execute here; the existing
supervisor/disk protections were not weakened. Native Windows/macOS CI and
a measured post-change run remain required before claiming speedup.
