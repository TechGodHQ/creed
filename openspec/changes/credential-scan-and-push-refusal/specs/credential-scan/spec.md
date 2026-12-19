# Spec — credential-scan

## ADDED Requirements

### Requirement: Finite local credential scan

Creed SHALL expose a `Scan` Service operation that inspects only the local
canonical `.creed/` tree with the finite `api_key_shape`, `bot_token_shape`, and
`pem_private_key_block` rules.

#### Scenario: redacted findings only

- **Given** a local `.creed/` fixture containing a synthetic credential-shaped
  marker
- **When** Scan runs
- **Then** each finding SHALL contain only `rule_id`, slash-normalized
  project-relative `path`, and 1-based `line`
- **And** matched bytes, snippets, columns, and PEM bodies SHALL NOT appear in
  the result, errors, logs, or generated JSON
- **And** findings SHALL be deduplicated and sorted by rule ID, path, then line

#### Scenario: no writes, git, network, or scripts

- **Given** a local `.creed/` tree
- **When** Scan runs
- **Then** it SHALL NOT write files, mutate ownership metadata, invoke git,
  resolve remote sources, execute scripts, or read a private tree
- **And** the project tree SHALL be byte-identical before and after

#### Scenario: unsafe local input fails closed

- **Given** a `.creed/` tree containing a symlink, escaping output path,
  nonregular entry, malformed ownership metadata, or missing/malformed manifest
- **When** Scan runs
- **Then** it SHALL return an operational error
- **And** it SHALL NOT return a clean empty finding set

#### Scenario: finite corpus boundaries

- **Given** API-shaped and bot-token-shaped candidates at the documented length
  and boundary edges, CRLF lines, repeated same-line matches, and the exact
  placeholder values
- **When** Scan runs
- **Then** longer maximal candidates SHALL NOT produce truncated matches
- **And** placeholder suffixes and placeholder PEM bodies SHALL be negative
- **And** one finding SHALL be reported per distinct rule/path/line

### Requirement: Opt-in output inventory scanning

Creed SHALL support `IncludeOutputs` on Scan without recursively adopting
arbitrary files under directory-shaped outputs.

#### Scenario: descriptor and ownership selection

- **Given** enabled targets with non-directory descriptor paths and
  `.creed/.outputs/<target>.json` ownership records
- **When** Scan runs with `IncludeOutputs=true`
- **Then** it SHALL include existing descriptor files and contained owned files
- **And** it SHALL skip missing outputs
- **And** it SHALL NOT read arbitrary files under a directory descriptor

### Requirement: Scanned publish with sealed capture

Creed SHALL expose `PushScanned` as the opt-in scanned publish path, preserving
the legacy no-scan `Push(ctx, remoteURL string)` contract.

#### Scenario: refusal has zero git commands

- **Given** a captured `.creed/` tree containing a corpus finding
- **When** PushScanned runs
- **Then** it SHALL return `refused=true`, `pushed=false`, the redacted findings,
  and a nil operational error
- **And** it SHALL invoke zero git commands, allocations of a push workspace, or
  remote operations

#### Scenario: clean capture publishes only scanned bytes

- **Given** a clean captured `.creed/` tree
- **When** PushScanned runs
- **Then** it SHALL capture the source bytes and modes once before any git
  command
- **And** it SHALL reject layered sources and use the explicit remote override
  or captured manifest remote
- **And** it SHALL scan the exact captured buffers before the publish helper
- **And** it SHALL delegate exactly once to the shared publish helper with a
  materializer that writes only the sealed capture

#### Scenario: later edits are excluded

- **Given** a clean capture followed by source, manifest, remote, or symlink
  changes at the clone seam
- **When** publication materializes
- **Then** only the captured inventory, bytes, and permission bits SHALL be
  staged
- **And** later edits or substituted symlinks SHALL NOT be read or published
- **And** the operation-local capture SHALL NOT be described as a transactional
  filesystem snapshot or as scanning later edits

#### Scenario: layered sources remain non-publishable

- **Given** a manifest with a layered source or any declared layers
- **When** PushScanned runs
- **Then** it SHALL reject the operation before scanning or any git command

### Requirement: Generated surface exit and envelope contract

Creed SHALL generate `scan` and `push_scanned` CLI, MCP, and HTTP surfaces from
the canonical Service contract, with no hand-wired per-surface behavior.

#### Scenario: CLI JSON and exit codes

- **Given** a project fixture
- **When** `creed scan` runs clean, with findings, or with an operational error
- **Then** it SHALL print one canonical JSON object to stdout with a trailing
  newline and exit 0, 1, or 2 respectively
- **And** a refused `creed push_scanned` SHALL print
  `{"findings":[...],"pushed":false,"refused":true}` and exit 1
- **And** operational errors SHALL NOT print partial findings

#### Scenario: MCP and HTTP success/error envelopes

- **Given** the generated MCP `scan`/`push_scanned` tools or the HTTP
  `POST /v1/operations/scan`/`push_scanned` operations
- **When** the service returns findings or a refusal
- **Then** the existing success envelope SHALL be `ok=true` with the redacted
  canonical result (HTTP 200)
- **And** an operational error SHALL use the existing error envelope
  (`ok=false`, HTTP 400, MCP `IsError=true`)

#### Scenario: legacy surface compatibility

- **Given** the existing `creed push [remote-url]` command, MCP `push` tool, and
  `POST /v1/operations/push` route
- **When** this change lands
- **Then** their signatures, schemas, and no-scan behavior SHALL remain unchanged
- **And** no scan bypass, force, skip, token-content, or custom-pattern option
  SHALL be added
