# Design — credential-scan-and-push-refusal

## Current state

`internal/service/impl.go` owns `Push`: it reads the manifest through the
localfs adapter, rejects layered sources, resolves the remote, clones with the
system git executable, replaces the cloned `.creed/` subtree through `copyDir`,
and runs add/diff/commit/branch/push. The cloned publication reads the live
source tree again at the post-clone materialization seam, so a pre-check hash
alone could not bind the bytes that are later published.

`internal/service/service.go` is the canonical Service contract. `internal/codegen`
parses it and generates CLI, MCP, HTTP, and operation descriptors; generated
handlers already special-case Diff/Check for stable exit statuses.

## Approach

### Finite corpus (corpus v1)

Only three rule IDs exist. Rules inspect original captured bytes; LF delimits
lines and a CR immediately before LF is ignored for line comparison. One
finding is reported per distinct `(rule_id, path, line)`, sorted lexicographically
by rule ID, slash-normalized project-relative path, then ascending 1-based line.
No token, snippet, column, or PEM body is ever returned.

- `api_key_shape`: a maximal token beginning literal `sk-`, with a
  non-`[A-Za-z0-9_-]` boundary before it, followed by 20 through 80 ASCII
  `[A-Za-z0-9_-]` suffix bytes and a non-token boundary/end after it. Longer
  maximal tokens do not yield a truncated match.
- `bot_token_shape`: a maximal token of 6 through 12 ASCII digits, literal `:`,
  then 30 through 50 ASCII token bytes, with non-token boundaries at both ends.
  Leading zero identifiers are allowed. Longer candidates are not truncated.
- `pem_private_key_block`: a full line exactly a `BEGIN` marker whose label is
  one of `PRIVATE KEY`, `RSA PRIVATE KEY`, `EC PRIVATE KEY`, or
  `OPENSSH PRIVATE KEY`, followed later by the exactly corresponding `END` line.
  At least one nonblank body line is required; the finding line is `BEGIN`. An
  unmatched `BEGIN` is a finding at `BEGIN` unless its entire subsequent
  nonblank body through EOF is one exact placeholder. A matched block whose
  body after blank-line removal is one exact placeholder is excluded.

Placeholder precedence is candidate-local and case-sensitive. For API or bot
suffixes, the exact values `REDACTED`, `REPLACE_ME`, `YOUR_API_KEY`,
`YOUR_BOT_TOKEN`, `[REDACTED]`, `<REDACTED>`, and `***` are negatives. For PEM,
the entire nonblank body must be exactly `REDACTED`, `[REDACTED]`,
`<REDACTED>`, or `***`. There are no whole-file or neighboring-word exemptions.

Synthetic fixtures are invented invalid markers. They are never obtained from a
credential source and no private tree is a fixture. The corpus makes no provider
completeness or real-world zero-false-positive claim.

### Local enumeration and output inclusion

`ScanOptions` contains only `IncludeOutputs bool` (`include_outputs,omitempty`).
Sources are always selected by enumerating the local canonical `.creed/` tree,
including manifest, config, skills, support and metadata regular files, and
skipping `.git` directories exactly as the Push copy path does. No remote
resolution, layer rendering, cache lookup, shell, or script execution occurs.
An explicit local-control manifest read is required; missing or malformed
manifests fail safely.

`IncludeOutputs=true` additionally reads only enabled-target non-directory
descriptor paths (with the target `output_dir` prefix) and contained
already-owned paths from `.creed/.outputs/<target>.json`. Directory descriptors
are never recursively adopted. Missing outputs are skipped. Malformed ownership
metadata, escaping paths, symlink components, nonregular entries, or unreadable
files fail closed. Output bytes contribute findings only and never enter the
publication bundle.

### Immutable capture and shared publish helper

`PushScanned` captures the canonical `.creed/` tree before any git command,
using a directory-handle-relative, component-by-component no-follow traversal
anchored at the verified project root. It captures regular-file bytes,
permission bits, directory inventory (including empty directories), and the
manifest bytes once. The captured manifest determines layered rejection, target
inventory, and effective remote; `RemoteURL` wins over the captured manifest
remote, with the existing required-remote behavior.

Scanning runs over the exact frozen buffers. A hit returns
`refused=true, pushed=false` with a nil operational error and zero git commands.
On a clean capture, `PushScanned` checks cancellation after scan and immediately
before the publish helper. It then delegates once to a private shared helper
that owns the clone/remove/materialize/add/diff/commit/branch/push sequence.

The helper's materializer is selected privately: legacy `Push` supplies its
existing live `copyDir` materializer and keeps its public signature, manifest/
layer checks, generated schemas, and no-scan behavior. `PushScanned` supplies
only a materializer that recreates the sealed capture with captured bytes and
modes into fresh contained destination directories. It never calls public
`Push`, never rereads the live tree, and offers no public materializer option.
Materialization failure or cancellation stops before add/commit/push.

Later local edits, new/deleted files, mode changes, symlink substitution, and
manifest/remote changes after capture are intentionally excluded from that
invocation. This is an operation-local capture, not a transactional filesystem
snapshot; a later edit requires another invocation. No extra approval prompt or
bypass is added.

### Canonical results and generated status

`ScanResult` JSON is `{"findings":[]}`. `PushScanResult` JSON is
`{"findings":[],"pushed":false,"refused":false}`. Findings contain only
`rule_id`, `path`, `line`. Hits are successful computed outcomes, not
operational errors. Operational errors return a non-nil error and no misleading
successful result.

The generator emits dedicated CLI handlers for `Scan` and `PushScanned`:
operational error first, then one JSON encoding with a trailing newline, then a
generated findings exit status (`ExitCode()=1`) when findings exist or
`refused=true`. Generated runtime command construction silences Cobra usage and
error duplication for these operations, following the Diff/Check precedent.
Operational errors remain generic CLI exit 2 via `main.go`.

Generated names: `scan` (CLI `scan [--include-outputs]`, MCP `scan`, HTTP
`POST /v1/operations/scan`); `push_scanned` (CLI
`push_scanned [--remote-url VALUE] [--include-outputs]`, MCP `push_scanned`,
HTTP `POST /v1/operations/push_scanned`). Legacy `push` keeps its existing
`[remote-url]` argument and no-scan behavior. MCP/HTTP keep their existing
envelopes: hits/refusal are `ok=true` with the redacted result (HTTP 200);
runtime errors are the existing `ok=false`/error envelope (HTTP 400, MCP
`IsError=true`).

## Verification

The task worktree must run:

```bash
go test -race -count=1 ./internal/service -run 'TestScan|TestPushScan'
go build ./...
go test -race -count=1 ./...
go vet ./...
gofmt -l .
go generate ./...
scripts/check-generated.sh
git diff --check
```

Focused coverage includes the finite corpus, boundaries, placeholders, all four
PEM labels, CRLF, dedup and deterministic ordering, symlink/escape/nonregular
rejection, binary files, cancellation at each seam, output inclusion and
nonpublication, recording git stubs with zero commands on refusal and exactly
one shared delegation on clean capture, clone-seam source/manifest mutation and
symlink substitution exclusion, legacy Push no-scan regression, CLI exit
codes/JSON, and MCP/HTTP clean/hit/error envelopes.

## Non-goals

- No entropy detector, provider catalog, downloaded rules, user patterns, or
  rule distribution.
- No private-tree scanning, real credentials, remote scans, or zero-false-
  positive acceptance.
- No bypass/force/skip option, token-content result field, or inherited Push
  force semantics.
- No release, tag, publication, deployment, credential widening, consumer
  repin, or CI gitleaks replacement.
