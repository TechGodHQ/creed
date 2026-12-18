# Proposal: Pull-only HTTPS token bootstrap

## Problem

The CLI and MCP stdio surfaces construct a token-free service even though the
service API already exposes `WithGitToken` for reading private HTTPS remotes.
Users of those public surfaces must therefore rely on SSH, and any attempt to
make the environment token global would silently give `sync`, `diff`, `validate`,
`doctor`, `push`, `watch` and manifest operations credential capability they do
not need.

## Proposal

Bootstrap the CLI and MCP service wrapper so that every operation delegates to a
token-free base service, while `pull` alone reads `CREED_GIT_TOKEN` at call time
and performs the read against a separate token-scoped service created with the
existing `WithGitToken` option. An unset or whitespace-only value preserves the
current SSH fallback. The variable is never a command-line argument, manifest
field, persisted cache value, or operation parameter.

## Acceptance

- `creed pull` and the MCP `pull` tool select the environment token when it is
  non-empty, and behave exactly as before when it is unset or empty.
- `sync`, `diff`, `validate`, `doctor`, `push`, `watch`, list and manifest
  operations never receive or use the bootstrap token.
- The synthetic token never appears in argv, remote URLs, manifests, caches,
  reports, errors, generated schemas or synced output.
- Offline tests observe the selected auth method through a controlled local
  transport; no real credential or private/external remote is used.
