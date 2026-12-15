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

- [x] T1 — Establish Go module and safe local workspace boundary; S1, S4; route: inline; Risk: item 2 (private workspace holds secret-bearing intermediate files); evidence: RED `go test ./internal/workspace` failed because `New` was missing; GREEN focused and full `go test ./...` passed; commit: `fbcdfeb`.
- [x] T2 — Implement literal history scan and sanitized report; S2, S4; route: inline; Risk: item 2 (scans secret-bearing Git objects and prevents value disclosure); evidence: RED `go test ./internal/scanner` failed because `Scan` was missing; GREEN focused, full suite, and `go vet ./...` passed; commit: pending.
- [ ] T3 — Implement isolated local rewrite and post-rewrite verification; S1, S3; route: inline; status: blocked pending user authorization/decision on obtaining or requiring the rewriter dependency; commit: pending.
- [ ] T4 — Run full checks, review scope and update the README MVP boundary; S1-S4; route: inline; commit: pending.

## Log

- L1 — User request (verbatim): “si quiero que revises el README y terminemos de definir el MVP y nos pongamos a ello”
- L2 — User selected “Local primero” when asked whether to begin with local-only cleanup or include remote publication. Remote force-push is excluded from this initial MVP.
- L3 — Repository inspection found a proposal-only scaffold: README.md is the product brief; no Go source, tests, module manifest, or declared dependencies exist yet. Existing README references: proposed local Go CLI (lines 130–165), scan/rewrite/verify/publish flow (lines 28–98), and roadmap MVP (lines 209–213).
- L4 — Start implementation on `feature/local-first-mvp`; keep the pre-existing untracked `.atl/` state untouched. Estimated changed-line forecast: unknown until implementation shape and tests are established.
- L5 — T1 implemented a standard-library workspace helper that creates private (`0700`) temp directories and removes them idempotently; `git filter-repo` is not installed in the current environment, so rewrite integration needs to fail closed or be skipped when unavailable.
- L6 — T1 verification: initial `go test ./internal/workspace` failed to compile (`undefined: New`); after implementation, `go test ./internal/workspace` and `go test ./...` passed. Commit: `fbcdfeb`.
- L7 — Next: implement T2, observing a failing test before behavior changes where a meaningful deterministic test applies, then proceed task by task and record observed checks here.
- L8 — Independent verification of T1 found it is a foundation-only partial against S1/S4; repository-copy preservation and cleanup across workflow errors/cancellation remain for later tasks. The expected runtime `_shared/verify-method.md` was unavailable. Native RDD assessment was unsuccessful because the pre-existing untracked `.atl/` tree requires explicit inventory; record missing assessment proof and do not infer a review transition.
- L9 — User follow-up (verbatim): “continua, se podria empaquetar la dependencia git-filter-repo? o habria siempre que instalarla a parte? si es asi buscame una alternativa nativa en go”
- L10 — Dependency research: upstream `git-filter-repo` is a single-file Python script that can be bundled so users need not separately install its executable; Git and Python runtimes remain required. `go-git` is pure Go but exposes plumbing rather than a drop-in history filter and does not provide `git fsck`; recommendation is to retain the upstream rewriter for safety and consider bundling its script, pending source acquisition and packaging.
- L11 — T2 implements literal scanning of objects reachable from refs and detached HEAD, secret-free JSON findings, `--secret-stdin`, and explicit incomplete/unsupported reporting. Git traversal disables replacement refs, lazy fetch, and optional locks; shallow and promisor repositories are marked incomplete. Current limits (64 MiB per object, 1 GiB total scanned object content, 128 MiB tree index, 250,000 objects, and 64 MiB per Git command output) fail closed. The CLI currently accepts local repository paths only.
- L12 — T2 verification: RED `go test ./internal/scanner` failed because `Scan` was missing; GREEN `go test ./internal/scanner -count=1`, `go test ./... -count=1`, and `go vet ./...` passed. Independent verification and targeted rechecks confirmed oversized-object termination, cancellation, incomplete exit behavior, output redaction, shallow/replace/promisor handling; the expected shared `_shared/verify-method.md` remains unavailable.
- L13 — README now distinguishes implemented scan from proposed functionality, documents stdin-only scanning and exit codes, excludes remote publication from the initial local MVP, and records the dependency tradeoff: upstream script bundling is possible but retains Git/Python requirements; go-git is not a drop-in rewriter.
- L14 — T3 remains blocked until the user decides whether to authorize retrieving the upstream script for bundling, require users to install `git-filter-repo`, or accept a custom native-Go rewrite. No dependency source or Go module has been downloaded.
