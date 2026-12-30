---
type: adr
status: accepted
date: 2026-11-20
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0390: A gate that tests the commit, and a ref that names the last green main

## Context

CI in this repository runs on release tags and manual workflow dispatch, and
deliberately avoids push and pull-request triggers
([`doc/ENGINEERING_PRACTICES.md`](../ENGINEERING_PRACTICES.md) §1, §10).
Development is trunk-based and AI-assisted, so running the CI scripts locally
serves as the working gate. Keeping hosted runner costs low means recurring
verification belongs on developer workstations.

Three gaps undercut that setup:

- **Local runs tested the working tree instead of a commit.** Because
  concurrent sessions share the working tree, it is rarely clean. A green run
  vouched only for whatever happened to be on disk, and a red run could stem
  from another session's edits.
- **Nothing tested `main` between releases.** A consumer pinning an untagged
  commit had no signal showing which commits had passed verification.
- **Several checks existed without blocking regressions.** Generated-code drift
  checks ran only inside workflow YAML. `staticcheck` and `errcheck` covered
  only `public/` and warned without failing, hiding new findings inside old
  ones. Neither the integration lane, the fuzz lane, nor benchmark smoke ran on
  a schedule, and several generators lacked drift assertions.

## Decision

1. **Run the gate, nightly verification, and weekly fuzzing as local scripts
   that test a single commit.** Each script checks the target commit out into a
   detached worktree under `$TMPDIR` via
   [`scripts/ci/commit_worktree.sh`](../../scripts/ci/commit_worktree.sh).
   Using one stable worktree path per script, repository, and user keeps the Go
   build cache warm across runs, and cleanup removes only the worktree that the
   script created.

   - [`scripts/ci/gate.sh`](../../scripts/ci/gate.sh) `[<rev>]`: pre-push check
     running module tidiness and verification, full build, `gofmt` on changed
     files, `go vet` and `go test -race -short` over changed packages plus
     their direct importers, and the drift check. When the diff touches the
     egui2 IDL or Rust host trees, it also runs the IDL, Rust crate, and
     browser-host digest checks. An opt-in
     [`scripts/dev/hooks/pre-push`](../../scripts/dev/hooks/pre-push) hook
     invokes it via `core.hooksPath`.
   - [`scripts/ci/nightly.sh`](../../scripts/ci/nightly.sh): daily verification
     of `origin/main` running the test lanes with coverage, the Go lint steps
     (including `contracts` and `idl-check`), the integration lane against a
     ClickHouse server, benchmark smoke, and the watermark crate.
   - [`scripts/ci/fuzz_weekly.sh`](../../scripts/ci/fuzz_weekly.sh): runs every
     Go fuzz target for a bounded duration each.

   Scheduling stays on the workstation. Example idle-priority systemd user
   units live under [`scripts/dev/systemd/`](../../scripts/dev/systemd/) and
   are installed manually.

2. **Advance `last-green` locally and publish it manually.** When a full
   nightly run passes every step, it fast-forwards the local
   `refs/heads/last-green` ref to the tested commit (never forced and never
   moving backwards) and prints the `git push` command. Any run with a failed,
   skipped, or unstarted step leaves `last-green` unchanged.

3. **Keep GitHub Actions workflows as tag-time checks or manual wrappers.**
   Three workflows reporting to GitHub itself keep their weekly schedules:
   CodeQL, code statistics, and OpenSSF Scorecard. No scheduled workflows are
   added for tests, lint, integration, coverage, benchmarks, or fuzzing;
   manually dispatching the existing tag-time workflows provides a
   clean-machine run whenever needed.

4. **Ratchet `staticcheck` and `errcheck` across the whole module against
   committed baselines.** Findings are checked against
   [`scripts/ci/staticcheck-baseline.txt`](../../scripts/ci/staticcheck-baseline.txt)
   and
   [`scripts/ci/errcheck-baseline.txt`](../../scripts/ci/errcheck-baseline.txt),
   excluding only `widgets/componentview` where `staticcheck` aborts (with the
   reason documented in the script). Any finding outside the baseline fails the
   step, and resolved baseline entries are reported so each baseline only
   shrinks. Entries are keyed by file path and message without line numbers.

5. **Gate releases with a local script while keeping tagging manual.**
   [`scripts/ci/release.sh`](../../scripts/ci/release.sh) runs the full release
   gate sequence in a detached worktree of the candidate commit, fails if any
   step skips work, and prints the signed-tag commands without executing them.
   Contract snapshot comparison
   ([ADR-0388](./0388-contract-snapshots-what-is-compared-against-the-last-release.md)) runs as a blocking step inside
   [`scripts/ci/lint.sh`](../../scripts/ci/lint.sh), so both `release.sh` and
   `nightly.sh` (`lint_steps`) enforce it automatically. Both scripts share the
   `gate()` step wrapper in
   [`scripts/ci/gate_lib.sh`](../../scripts/ci/gate_lib.sh).

6. **Run nightly and release integration checks against a dedicated throwaway
   ClickHouse server.** Before any test runs, `gate_lib.sh` points
   `CLICKHOUSE_ENDPOINT` and `CLICKHOUSE_URL` at free `127.0.0.1` ports away
   from ClickHouse's defaults (8123 and 9000) and clears override variables
   that could redirect clients elsewhere.
   [`scripts/ci/clickhouse_server.sh`](../../scripts/ci/clickhouse_server.sh)
   starts the pinned static server under the run's state directory, creates the
   empty marker database `boxer_throwaway_server` (which destructive live tests
   check before touching runtime table names), and stops the server on exit.

   `gate_lib.sh` provisions the server with `keelsonddl --with-id-tables`,
   installs the leeway SQL read surface, and creates a populated `gate.rows`
   table for read-only server tests. Reusing an already-running server on port
   8123 requires passing `--use-running-clickhouse` explicitly. The integration
   lane runs with `--strict-skips`: any skipped test absent from
   [`scripts/ci/integration-skips-baseline.txt`](../../scripts/ci/integration-skips-baseline.txt)
   prints a `skipped:` line that `gate_lib.sh`'s `gate()` wrapper detects and
   treats as a step failure.

## Alternatives

- **Run nightly and weekly fuzz workflows on GitHub Actions cron and advance
  `last-green` via the GitHub refs API.** Rejected: scheduled cloud runs incur
  recurring runner cost for work the workstation performs locally, and
  advancing a ref from CI requires granting `contents: write` to a scheduled
  job.
- **Add a manual-dispatch workflow wrapping `nightly.sh`.** Rejected: it adds
  no coverage beyond dispatching `test.yaml`, `lint.yaml`, and
  `watermark.yaml`, while duplicating their toolchain setup.
- **Enable push and pull-request triggers.** Rejected for the reasons in
  [`doc/ENGINEERING_PRACTICES.md`](../ENGINEERING_PRACTICES.md) §10: the
  repository uses direct-to-`main` development, and a red post-push run reports
  after the fact what the local gate catches beforehand.
- **Test the working tree directly and refuse dirty checkouts.** Rejected: a
  shared multi-session tree is almost always dirty, so refusing dirty trees
  would encourage contributors to bypass the gate.
- **Create a fresh random worktree directory per run.** Rejected: the Go build
  cache keys on absolute package directory paths, so a new path would force a
  full module rebuild every run.
- **Use a moving git tag for `last-green`.** Rejected: moving tags violates the
  expectation that tags are immutable and shares a namespace with release tags.
- **Default to an already-running ClickHouse server on port 8123.** Rejected: a
  workstation's default server holds real databases, while test lanes create
  and drop scratch databases and read `system.query_log`. A release check also
  must control the exact server version and configuration it tests against.
- **Isolate lanes in a dedicated Linux network namespace where port 8123 is
  free.** Rejected: unprivileged user and network namespaces are restricted on
  some distributions, and isolating the network would complicate tool downloads
  inside the run.
- **Fail the integration step on every skipped test.** Rejected: many tests
  skip intentionally (diagnostics, fuzz-seed tests, tag-gated suites, and
  opt-in checks), so a zero-skip rule could never pass.
- **Track static analysis with warn-only counts or fail on all existing
  findings immediately.** Rejected: aggregate counts hide which finding is new,
  and fixing every pre-existing finding across `apps/` is unrelated work.

## Consequences

### Positive

- A green local run vouches for a specific commit that any reviewer or consumer
  can check out.
- Consumers can track `last-green` once published.
- Recurring verification uses zero hosted runner minutes.
- New `staticcheck` and `errcheck` findings block immediately, while existing
  debt stays enumerated by file and message.

### Negative

- `main` is verified nightly only when a workstation runs the timer, and
  `last-green` reflects the latest manual push; GitHub does not report missed
  runs.
- Starting a dedicated ClickHouse server downloads the pinned static binary on
  first run, and parallel test binaries in `release.sh` share that throwaway
  instance. Outside these scripts, probe-and-skip tests still contact whatever
  server the environment configures (defaulting to `localhost:8123`).
- A live-server test that dials a hard-coded address bypasses the throwaway
  server; only review and grep catch that mistake.
- `gate.sh` pays one full module build on its first run at a new worktree path,
  and drops `-race` when the affected package count exceeds `--race-cap`.
- Static-analysis and integration-skip baselines must be maintained as debt
  shrinks.

### Neutral

- Earlier tags remain lightweight and unsigned; the signed-tag procedure
  applies from the next release onward.

## Verification plan — Tier 1

- **Lane.** `gate.sh` before pushes; `nightly.sh` and `fuzz_weekly.sh` under
  local user timers; `staticcheck`, `errcheck`, and `contracts` inside
  `lint.sh`; `release.sh` before tagging a release.
- **What would fail.** Tests that dirty generated files fail `gate.sh` and
  `nightly.sh`. New `staticcheck` or `errcheck` findings fail `lint.sh`. Any
  failed, skipped, or unstarted step in `nightly.sh` leaves `last-green`
  unchanged and exits non-zero so the systemd timer records failure. An
  integration lane whose ClickHouse server fails to start prints unbaselined
  `skipped:` lines and fails.
- **Gap.** Absent workstation timers go unreported. A test dialing a hard-coded
  ClickHouse address instead of `CLICKHOUSE_ENDPOINT` / `CLICKHOUSE_URL` is not
  blocked mechanically.

## Choices for review

- `nightly.sh` fails whenever any step reports a skipped part or fails to
  start, including an unreachable ClickHouse server; `last-green` advances only
  when every step runs and passes.

- Both `nightly.sh` and `release.sh` launch a dedicated throwaway ClickHouse
  server by default and never fall back silently to port 8123. Using an
  existing server requires `--use-running-clickhouse`, whose help warns that
  lanes create scratch databases there. `nightly.sh` keeps `--start-clickhouse`
  as a no-op flag for existing unit files.

- `release.sh` starts ClickHouse before the default test lane so both test
  lanes run against it. `nightly.sh` starts it only for the integration step,
  leaving the initial default-lane pass pointed at an unbound port to verify
  no-server behaviour.

- `--strict-skips` causes `gotest-integration.sh` to emit `skipped:` lines for
  any skipped test absent from
  [`scripts/ci/integration-skips-baseline.txt`](../../scripts/ci/integration-skips-baseline.txt)
  and reports listed skips that actually ran, so `gate_lib.sh`'s `gate()`
  wrapper fails the step. Named groups cover skips by design and optional
  external corpora or hosts; deleting a group turns that omission into a
  failure. ClickHouse-server tests are never baselined, so an unreachable
  server always fails.

- Provisioning prepares the throwaway server like a host's first run
  (`keelsonddl --with-id-tables`, the leeway SQL read surface from the commit
  under test, `gate.rows`, the `boxer_throwaway_server` marker database, and
  `asynchronous_metric_log`). Optional stores such as lading, the data catalog,
  and the anchor demo table are left unprovisioned and tracked in the skip
  baseline.

- `last-green` is a branch ref moved only by `nightly.sh` on a full green run.

- Example timer schedules, concurrency and priority limits, and per-target fuzz
  durations are defined in [`scripts/dev/systemd/`](../../scripts/dev/systemd/).

- The throwaway server is pinned to a 26.8 LTS static build past a five-day
  release cooldown, matching the dependency cooldown policy of
  [ADR-0362](./0362-dependency-updates-land-as-gated-local-commits.md).

- An internal abort in `staticcheck` fails the step instead of downgrading to a
  warning.

- `gate.sh` diffs against the merge-base with `origin/main` and omits `-race`
  when the affected package count exceeds `--race-cap`.

## Status

Accepted 2026-12-26. Implemented in
[`scripts/ci/gate.sh`](../../scripts/ci/gate.sh),
[`scripts/ci/nightly.sh`](../../scripts/ci/nightly.sh),
[`scripts/ci/fuzz_weekly.sh`](../../scripts/ci/fuzz_weekly.sh),
[`scripts/ci/release.sh`](../../scripts/ci/release.sh),
[`scripts/ci/gate_lib.sh`](../../scripts/ci/gate_lib.sh),
[`scripts/ci/commit_worktree.sh`](../../scripts/ci/commit_worktree.sh),
[`scripts/ci/clickhouse_server.sh`](../../scripts/ci/clickhouse_server.sh),
[`scripts/dev/hooks/pre-push`](../../scripts/dev/hooks/pre-push),
[`scripts/dev/systemd/`](../../scripts/dev/systemd/), and the committed
static-analysis and skip baselines.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## References

- [`doc/ENGINEERING_PRACTICES.md`](../ENGINEERING_PRACTICES.md) §1, §2, §4, §6, §10.
- [ADR-0362](./0362-dependency-updates-land-as-gated-local-commits.md): the
  gated local commit pattern that `release.sh` and the server cooldown follow.
- [ADR-0388](./0388-contract-snapshots-what-is-compared-against-the-last-release.md):
  contract snapshots enforced by `lint.sh` during nightly and release runs.
- [How to sign and verify boxer releases](../howto/release-signing.md).
