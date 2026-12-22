# Tasks — credential-scan-and-push-refusal

## Goal

Add the opt-in local credential scan and the scanned publish path across the
canonical Service contract and generated CLI/MCP/HTTP surfaces, preserving the
legacy no-scan Push contract.

## Tasks

### 1) Service contract and capture

- [x] **T1: Add Scan/PushScanned DTOs and Service methods**
  - **Files:** `internal/service/service.go`, `internal/service/scan.go`,
    `internal/service/pushscan.go`
  - **Do:** add `ScanOptions`, `ScanResult`, `ScanFinding`, `PushScanOptions`,
    `PushScanResult`, and documented `Scan`/`PushScanned` methods.
  - **Verify:** generator accepts only primitive JSON-tagged option fields.

- [x] **T2: Implement anchored capture and finite corpus**
  - **Files:** `internal/service/scan.go`
  - **Do:** capture `.creed/` through `os.Root` no-follow traversal; implement
    `api_key_shape`, `bot_token_shape`, `pem_private_key_block` with exact
    boundaries, placeholders, CRLF handling, dedup and deterministic sorting.
  - **Verify:** corpus/boundary/placeholder/PEM/CRLF/dedup tests pass.

- [x] **T3: Include-output selection and fail-closed metadata**
  - **Files:** `internal/service/scan.go`
  - **Do:** read enabled-target non-directory descriptors and contained owned
    paths, skipping missing outputs and rejecting escaping/symlink/nonregular
    metadata.
  - **Verify:** output inclusion, directory non-adoption, escape and symlink
    tests pass.

### 2) Scanned publish

- [x] **T4: Extract one private shared push helper**
  - **Files:** `internal/service/impl.go`
  - **Do:** extract the clone/materialize/add/diff/commit/branch/push sequence;
    keep legacy Push behavior and live materializer unchanged.
  - **Verify:** legacy Push regression test passes with a recording git stub.

- [x] **T5: Implement PushScanned refusal and sealed materialization**
  - **Files:** `internal/service/pushscan.go`, `internal/service/scan.go`
  - **Do:** reject layered sources, resolve the frozen remote, scan the sealed
    capture, refuse with zero git on hits, check cancellation before the helper,
    and materialize captured bytes/modes after clone.
  - **Verify:** zero-command refusal, exactly-one clean delegation, clone-seam
    mutation/symlink exclusion, cancellation at capture/post-scan/clone, and
    materialization cancellation tests pass.

### 3) Generated surfaces

- [x] **T6: Generate Scan/PushScanned CLI, MCP, HTTP and descriptors**
  - **Files:** `internal/codegen/main.go`, `cmd/gen/**`,
    `internal/mcp/gen/**`, `internal/httpapi/gen/**`, `internal/ops/gen/**`
  - **Do:** generate dedicated JSON-result CLI handlers with exit status 1,
    silence Cobra duplication for these operations, and leave legacy Push
    schema unchanged.
  - **Verify:** codegen tests assert generated handlers, runtime status,
    descriptors and routes.

- [x] **T7: Prove command exit contract and transport envelopes**
  - **Files:** `internal/integration/scan_cli_test.go`,
    `internal/mcp/server_test.go`, `internal/httpapi/handler_test.go`
  - **Do:** build the CLI and assert clean/hit/error exit 0/1/2 with exact JSON;
    assert MCP/HTTP clean/hit/error envelopes.
  - **Verify:** those tests pass.

### 4) Documentation and full gates

- [x] **T8: Update README and additive OpenSpec artifacts**
  - **Files:** `README.md`, `openspec/changes/credential-scan-and-push-refusal/**`
  - **Do:** document capture semantics, redaction, exit codes, no-bypass rule,
    and generated surfaces.

- [x] **T9: Run complete repository gates in the task worktree**
  - **Do:** `go test -race -count=1 ./internal/service -run 'TestScan|TestPushScan'`,
    `go build ./...`, `go test -race -count=1 ./...`, `go vet ./...`,
    `gofmt -l .`, `go generate ./...`, `scripts/check-generated.sh`,
    `git diff --check`.
  - **Verify:** all commands exit 0 and generated output is idempotent.
