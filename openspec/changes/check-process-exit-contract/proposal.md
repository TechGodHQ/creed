# Proposal: Check process-exit contract regression coverage

## Problem

`cmd/sync_test.go` exercises the Cobra command tree in process and asserts only
error/no-error plus diff text; no test asserts the numeric process exits of the
real CLI. That leaves the documented `Check` contract — exit `0` for
synchronized output, exit `1` for drift, exit `2` for fatal setup errors —
unverified at the process boundary, and leaves Check's non-mutation property
(output files, path existence and `.creed/.outputs` ownership metadata) without
a subprocess-level regression guard.

`README.md` documents `creed check` as the CI drift gate and `creed diff` as the
interactive preview, but carries no numeric exit table, so the preview/gate
distinction is only implicit. COD-384's historical acceptance text says `creed
diff` exits `1` on differences, which contradicts the current generated
implementation (`runDiff` returns nil after printing the preview). That
discrepancy is preserved as history; this change documents the current behavior
without changing either Diff or Check semantics.

## Proposal

- Add `main_exit_test.go` in the root package. It builds the real CLI once into
  a test-owned temporary directory and runs it against isolated synthetic local
  manifest/config/output fixtures with a fixture HOME. Cases: synced output
  `check` exit `0`; modified output `check` exit `1`; removed expected output
  `check` exit `1`; missing and malformed manifest `check` exit `2`; and paired
  `diff` preview cases for changed and removed output at exit `0` with the same
  stable diff as `check`.
- Snapshot fixture bytes and path existence immediately before and after every
  `check`/`diff` invocation to prove the commands do not create output, repair
  drift, or create/update `.creed/.outputs` ownership records.
- Add a README exit-contract table covering Check `0/1/2` and Diff preview
  versus fatal errors, consistent with the Service-derived contract, and
  explicitly record the COD-384 historical discrepancy.
- No behavior change, no generated-code edit, no new dependency, no
  release/tag/publication, consumer repin, deploy or credential/security change.

## Acceptance

- `go test -race -count=1 . -run '^TestCLIProcessExitContract$' -v` reports the
  named test and every named case executing.
- `go build ./...`, full `go test -race -count=1 ./...`, `go vet ./...`, empty
  `gofmt -l .`, `scripts/check-generated.sh` and `git diff --check` all pass.
- The README table matches the observed generated implementation and the
  Service contract in `internal/service/service.go`.
