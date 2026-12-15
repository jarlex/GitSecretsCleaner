# Local-first Git Secret Cleaner MVP
Objective: deliver a local CLI workflow for scanning, rewriting, and verifying Git history without publishing to a remote.
Branch: `feature/local-first-mvp` | Delivery: `ask-on-risk` | Test runner: `go test ./...`

## Specs

### S1 — Local, isolated operation
- The user's request was: “si quiero que revises el README y terminemos de definir el MVP y nos pongamos a ello”. The selected scope was “Local primero”.
- The first MVP must not publish, push, or otherwise mutate a remote repository. A local rewrite is performed only on an isolated working copy; preserve the input repository.
- Acceptance: tests use temporary local repositories and prove the source repository and its refs remain unchanged.
- Checks: focused Go tests and `go test ./...`.

### S2 — Literal secret scanning
- Scan Git-reachable history and report exact, case-sensitive literal matches without displaying secret values.
- Report affected refs, paths, commits, and bounded counts when available; flag unsupported or incomplete coverage instead of claiming a clean result.
- Acceptance: tests cover historical content, ref coverage, and secret-free output.
- Checks: focused Go tests and `go test ./...`.

### S3 — Local rewrite and verification
- Rewrite only a disposable isolated copy, using `git-filter-repo` rather than implementing Git object rewriting from scratch.
- Verify the rewritten history has no supported residual matches and that repository integrity checks pass before reporting success.
- Do not publish. If the required rewrite tool is unavailable or input is unsupported, fail closed with a safe diagnostic.
- Acceptance: local integration tests prove successful removal, no residual match, source preservation, and failure handling.
- Checks: focused Go tests and `go test ./...`.

### S4 — Safe reporting and secret handling
- Do not accept secrets as command-line arguments; do not emit secrets in logs, reports, or errors. Use a sanitized machine-readable or human-readable result.
- Keep temporary files private and clean them on success, error, and cancellation where feasible.
- Acceptance: tests assert secret values are absent from output and temporary workspace cleanup is handled.
- Checks: focused Go tests and `go test ./...`.

## Tasks

- [x] T1 — Establish Go module and safe local workspace boundary; S1, S4; route: inline; evidence: RED `go test ./internal/workspace` failed because `New` was missing; GREEN focused and full `go test ./...` passed; commit: pending.
- [ ] T2 — Implement literal history scan and sanitized report; S2, S4; route: inline; status: in progress; commit: pending.
- [ ] T3 — Implement isolated local rewrite and post-rewrite verification; S1, S3; route: inline; commit: pending.
- [ ] T4 — Run full checks, review scope and update the README MVP boundary; S1-S4; route: inline; commit: pending.

## Log

- L1 — User request (verbatim): “si quiero que revises el README y terminemos de definir el MVP y nos pongamos a ello”
- L2 — User selected “Local primero” when asked whether to begin with local-only cleanup or include remote publication. Remote force-push is excluded from this initial MVP.
- L3 — Repository inspection found a proposal-only scaffold: README.md is the product brief; no Go source, tests, module manifest, or declared dependencies exist yet. Existing README references: proposed local Go CLI (lines 130–165), scan/rewrite/verify/publish flow (lines 28–98), and roadmap MVP (lines 209–213).
- L4 — Start implementation on `feature/local-first-mvp`; keep the pre-existing untracked `.atl/` state untouched. Estimated changed-line forecast: unknown until implementation shape and tests are established.
- L5 — T1 implemented a standard-library workspace helper that creates private (`0700`) temp directories and removes them idempotently; `git filter-repo` is not installed in the current environment, so rewrite integration needs to fail closed or be skipped when unavailable.
- L6 — T1 verification: initial `go test ./internal/workspace` failed to compile (`undefined: New`); after implementation, `go test ./internal/workspace` and `go test ./...` passed.
- L7 — Next: implement T2, observing a failing test before behavior changes where a meaningful deterministic test applies, then proceed task by task and record observed checks here.
