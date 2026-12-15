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
- Check local ref names as well as object contents; matches in ref names must be reported as unsupported rename-required findings, not silently missed.
- Check symbolic `HEAD` targets even in unborn repositories; a secret-bearing target name must not be reported as a clean scan.
- Acceptance: tests cover historical content, ref coverage, and secret-free output.
- Checks: focused Go tests and `go test ./...`.

### S3 — Local rewrite and verification
- Offer the user a choice to replace a supplied literal secret with a replacement string or remove a specified file from history.
- Write committed history to a required new bare-repository output path outside the source; never mutate the input repository or contact a remote. Uncommitted working-tree changes are not copied.
- Rewrite all applicable local refs in the isolated output using the selected native Go route based on `go-git`; only SHA-1 repositories are supported by this build.
- Verify the rewritten history contains no supported residual matches, has no unreachable old objects, and passes repository integrity checks before reporting success.
- Report invalidated commit/tag signatures and fail closed for unsupported notes/replace refs, merge tags, ref names, shallow/partial history, unsupported object modes, and other metadata that cannot be safely rewritten.
- Do not publish in the initial local-only MVP. If required capabilities are unavailable or input is unsupported, fail closed with a safe diagnostic.
- Acceptance: local integration tests prove successful removal, no residual match, source preservation, and failure handling.
- Checks: focused Go tests and `go test ./...`.

### S4 — Safe reporting and secret handling
- Do not accept secrets as command-line arguments; do not emit secrets in logs, reports, or errors. Use a sanitized machine-readable or human-readable result.
- Keep temporary files private and clean them on success, error, and cancellation where feasible.
- Acceptance: tests assert secret values are absent from output and temporary workspace cleanup is handled.
- Checks: focused Go tests and `go test ./...`.

## Tasks

- [x] T1 — Establish Go module and safe local workspace boundary; S1, S4; route: inline; Risk: item 2 (private workspace holds secret-bearing intermediate files); evidence: RED `go test ./internal/workspace` failed because `New` was missing; GREEN focused and full `go test ./...` passed; commit: `fbcdfeb`.
- [x] T2 — Implement literal history scan and sanitized report; S2, S4; route: inline; Risk: item 2 (scans secret-bearing Git objects and prevents value disclosure); evidence: RED `go test ./internal/scanner` failed because `Scan` was missing; GREEN focused, full suite, and `go vet ./...` passed; commit: `c06c0a6`.
- [x] T2b — Detect secret-bearing ref names and keep them out of Git subprocess arguments; S2, S4; route: inline; Risk: item 2 (secret-bearing ref metadata and process argument exposure); evidence: RED ref-name test failed before implementation; GREEN focused scanner test, full suite, and `go vet ./...` passed; commit: `31c0b91`.
- [x] T2c — Detect secret-bearing symbolic `HEAD` targets with no refs; S2, S4; route: inline; Risk: item 2 (secret-bearing local ref metadata); evidence: RED `TestScanFindsSecretInUnbornSymbolicHeadTarget` failed before implementation; GREEN focused and full scanner tests plus `go vet ./...` passed; commit: `9ea0910`.
- [x] T3 — Implement isolated rewrite and post-rewrite verification with the selected Go-native route; S1, S3; route: inline; Risk: item 2 (rewrites secret-bearing Git object graphs); evidence: RED compile failure before `Rewrite`; GREEN `go test ./... -count=1`, `go vet ./...`, Windows compile-only, and `go mod verify` passed; independent T3 review corrections were rechecked; commit: `9ea0910`.
- [ ] T4 — Complete native review handoff; S1-S4; route: inline; status: blocked on schema-bound intended-untracked selection for RDD review; MVP implementation and README commits are on local `main`.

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
- L10 — Initial dependency research found upstream `git-filter-repo` can be bundled as a single Python script, while `go-git` is only a low-level library and lacks `git fsck`; the preliminary recommendation was superseded by the user's explicit Go-native choice in L14.
- L11 — T2 implements literal scanning of objects reachable from refs and detached HEAD, secret-free JSON findings, `--secret-stdin`, and explicit incomplete/unsupported reporting. Git traversal disables replacement refs, lazy fetch, and optional locks; shallow and promisor repositories are marked incomplete. Current limits (64 MiB per object, 1 GiB total scanned object content, 128 MiB tree index, 250,000 objects, and 64 MiB per Git command output) fail closed. The CLI currently accepts local repository paths only.
- L12 — T2 verification: RED `go test ./internal/scanner` failed because `Scan` was missing; GREEN `go test ./internal/scanner -count=1`, `go test ./... -count=1`, and `go vet ./...` passed. Independent verification and targeted rechecks confirmed oversized-object termination, cancellation, incomplete exit behavior, output redaction, shallow/replace/promisor handling; the expected shared `_shared/verify-method.md` remains unavailable. Commit: `c06c0a6`.
- L13 — README now distinguishes implemented scan from proposed functionality, documents stdin-only scanning and exit codes, excludes remote publication from the initial local MVP, and records the dependency tradeoff: upstream script bundling is possible but retains Git/Python requirements; go-git is not a drop-in rewriter.
- L14 — User selected “Ir con Go-git” from the dependency choices. At that time, T3 targeted a Go-native rewriter but no module source had been downloaded; the later authorization and fetch are recorded in L19-L20.
- L15 — Native RDD is on by default. Assessment reported `high_risk` and offered a status transition. The subsequent status call returned `invalid_request` because lens-selection flags were appended while the native next transition was collecting untracked-scope selection. No review START or reviewer was launched; do not infer approval or retry from prose. Review proof is missing for commit `c06c0a6`.
- L16 — User's workflow description (verbatim): “prefiero algo mas manual, quiero decir el programa detecta los secretos, el usuario hace lo que tenga que hacer reescribir o eliminar, el programa hace todo lo necesario en las ramas de github para quitar este secreto del repo y todas sus referencias; el propio programa podria dar la opcion al usuario de reescribir el secreto con otra string o eliminarlo directamente (si es un fichero por ejemplo)” The user later clarified that they meant the local Git branch; remote GitHub mutation remains out of scope.
- L17 — User clarification (verbatim): “me referia en la rama local de git”. Keep the agreed local-only MVP boundary. The user selected “Ir con Go-git” for a native Go rewrite and wants the operator to choose secret replacement or file-history removal.
- L18 — Initial cache check found no `go-git` module. It was later fetched only after the explicit authorization recorded in L19.
- L19 — User explicitly authorized downloading `github.com/go-git/go-git/v5` and its transitive dependencies from `proxy.golang.org`, verifying checksums with `sum.golang.org`, without credentials and without fallback to GitHub.
- L20 — Retrieved go-git v5.19.4 and transitive modules only through the authorized Go proxy/checksum endpoints. The release requires Go 1.26.0 and upgraded the module's `go` directive from 1.22 to 1.26.0; account for this compatibility tradeoff in the implementation/docs.
- L21 — T2 follow-up: scanner originally missed values found only in local ref names and passed ref names to Git argv. T2b now scans ref names, reports them redacted with explicit rename-required guidance, traverses by object ID, and runs Git with `Cmd.Dir` instead of `-C <path>`.
- L22 — T2b verification: RED `TestScanFindsSecretOnlyInLocalRefName` failed before implementation; GREEN focused scanner test, `go test ./... -count=1`, and `go vet ./...` passed. Independent targeted recheck confirmed rename guidance and redaction; shared `_shared/verify-method.md` remains unavailable. Commit: `31c0b91`.
- L23 — T3 implementation: `clean` creates a fresh bare output repository with go-git objects, rewrites supported local refs, handles replace-secret and remove-file actions, rejects unsupported/shallow/SHA-256/notes/replace-ref histories, runs a residual scan and Git integrity check, and only then renames output into place. Input refs, worktree content, and status are tested as unchanged.
- L24 — Independent T3 verification identified gaps around notes refs, cleanup errors/cancellation, and secret-bearing unborn symbolic `HEAD`. T3 now fails closed for notes refs, checks/propagates workspace cleanup errors, checks cancellation during graph traversal, and tests source preservation and cleanup. T2c detects and redacts secret-bearing unborn HEAD targets.
- L25 — T3 verification: tests cover literal replacement in blobs/commit/tag messages, branch/tag/merge-parent rewriting, file deletion across history, no residual secret in any output object, source-ref/content/status preservation, unsupported binary/ref/notes inputs, cleanup failure, and cancellation cleanup. `go test ./... -count=1`, `go vet ./...`, Windows compile-only, and `go mod verify` passed. Independent targeted rechecks confirmed corrections for notes refs, cleanup, source preservation, and unborn HEAD; the shared verification method remains unavailable.
- L26 — T2c verification: RED `TestScanFindsSecretInUnbornSymbolicHeadTarget` failed before implementation; GREEN focused test, `go test ./... -count=1`, `go vet ./...`, and Windows compile-only checks passed. Independent targeted recheck confirmed the scan reports the target redacted as unsupported/rename-required.
- L27 — First Windows cross-build command did not leave a verifiable result because zsh rejected a read-only variable name during temporary-directory cleanup; rerunning with a distinct variable completed Windows compile-only checks for all packages successfully, and the scratch directory was removed.
- L28 — T2c and T3 committed together as `9ea0910` (`feat: add local secret history rewrite`). Native RDD assessment/review for the committed candidate remains to be completed.
- L29 — User request (verbatim): “incluye una guia con algun ejemplo de usos”. Added a Bash quick-start showing hidden secret entry through stdin, scan exit codes, replacement, file removal, and local output inspection. The guide explicitly warns against shell tracing and confirms that no remote push occurs.
- L30 — The usage guide was committed as `a0f2774` (`docs: add local usage guide`). T4 remains blocked: native STATUS requires a schema-bound intended-untracked selection for the pre-existing `.atl` files; the active interface did not provide a safe way to capture or encode that value, so no RDD START or reviewer was launched.
- L31 — User asked whether `git-filter-repo` is used. Verified the dependency and rewriter source: history rewriting uses `go-git`; Git CLI remains for scanning and `git fsck`. Corrected stale proposed-flow text in README to label remote cloning/publishing as future work and state that `git-filter-repo` is not used.
- L32 — User requested a complete README consistency review and that all work be on `main`. Mapped the complete README against code/tests, split shipped MVP capabilities from future remote/acceptance/security claims, clarified that `go-git` is used and `git-filter-repo` is not, and documented implementation/test/platform limits. The branch was fast-forwarded to local `main` at `3460ae4`; it is seven commits ahead of `origin/main` and has not been pushed. Native review remains pending because its intended-untracked selection schema is unavailable.
- L33 — User request (verbatim): “pues revisa el README completo para que no quede nada y deja todo comiteado en main para que lo pueda revisar”.
- L34 — Audited the complete README against implementation and tests. Current vs planned behavior, go-git vs git-filter-repo, local-only scope, report limits, security claims, platform evidence, and acceptance coverage are explicitly separated. Structural readback and `git diff --check` passed; the final clarification is included in `3460ae4`.
- L35 — The user asked that all work be on `main`; the feature history was fast-forwarded to local `main` through `3460ae4`, then the final README audit handoff was committed directly on `main` as `4a9c31e`. No push was performed.
- L36 — The pre-existing `.atl/` tree remains untracked and untouched. Native RDD review remains unstarted because STATUS is awaiting schema-bound intended-untracked selection for those files; no approval is claimed.
