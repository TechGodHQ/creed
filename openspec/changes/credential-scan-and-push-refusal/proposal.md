# Proposal — credential-scan-and-push-refusal

## Why

Creed publishes `.creed/` source through `creed push` with no local check for
credential-shaped material. A user can accidentally stage an API-key-shaped or
bot-token-shaped value, or a private-key block, in a context file and publish it
before any review. The repository already runs gitleaks in CI, but CI is not a
user-local pre-push gate and does not inspect the exact bytes a user is about to
publish.

This change adds a bounded, opt-in local scan plus a scanned publish path. The
scope is deliberately synthetic-fixture based: it detects a finite set of
shapes, reports only redacted locations, and never claims provider completeness
or a real-world zero-false-positive guarantee.

## What changes

- Add generated `Service.Scan` with a finite three-rule corpus and redacted
  `rule_id`/path/line findings.
- Add generated `Service.PushScanned`, which captures the canonical `.creed/`
  source bytes once before any git command, scans that sealed capture, refuses
  with zero git commands on a hit, and otherwise publishes only the captured
  bytes and modes through the existing shared push business path.
- Preserve the legacy no-scan `Push(ctx, remoteURL string)` signature, schemas,
  and behavior.
- Generate dedicated CLI handlers for `scan` and `push_scanned` that print one
  canonical JSON result and exit 0 clean, 1 findings/refused, 2 operational
  error.
- Generate MCP tools `scan` and `push_scanned` and HTTP operations
  `POST /v1/operations/scan` and `POST /v1/operations/push_scanned` from the
  same Service contract.
- Add an additive OpenSpec change, README documentation, service tests, git-stub
  publication tests, generator tests, CLI process tests, and MCP/HTTP envelope
  tests.

## Capabilities

- `credential-scan`

## Impact

- Touches `internal/service/service.go`, new scan/pushscan service files, and
  the private push seam in `internal/service/impl.go`.
- Touches `internal/codegen/main.go`, generated CLI/MCP/HTTP/ops files, and
  codegen tests.
- Touches MCP/HTTP handler tests, CLI process tests, and README.
- No release, tag, publication, deployment, credential, identity, or consumer
  repin work is included.

## Non-goals

- No entropy detector, provider catalog, downloaded rules, custom user
  patterns, rule distribution, or remote scanning.
- No private-tree fixture, real credentials, remote validation, or
  zero-false-positive promise.
- No scan bypass/force flag, inherited Push force semantics, or token-content
  result fields.
- No change to legacy `Push`, Sync/Pull force semantics, git identity, CI
  gitleaks, or layered-source publication rules.
- No claim that a capture is a transactional filesystem snapshot or that files
  edited after capture are scanned.
