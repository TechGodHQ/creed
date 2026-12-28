# Pull-only authentication specification

## Requirements

### Requirement: Pull selects the environment token
The CLI and MCP stdio surfaces SHALL read `CREED_GIT_TOKEN` when `pull` runs and
SHALL pass a non-empty value to the existing `WithGitToken` service option.

#### Scenario: Private HTTPS pull with a token
- Given `CREED_GIT_TOKEN` contains a non-empty synthetic value
- When `creed pull` opens an HTTPS remote
- Then the git transport receives HTTP basic auth with that token

#### Scenario: Unset or empty token keeps prior behavior
- Given `CREED_GIT_TOKEN` is unset, empty or whitespace-only
- When `creed pull` opens an HTTPS remote
- Then no token auth is selected and the existing SSH/public fallback applies

### Requirement: The token is Pull-only
No operation other than `pull` SHALL receive or use `CREED_GIT_TOKEN`.

#### Scenario: Non-Pull operations after a token pull
- Given a process has performed a Pull with `CREED_GIT_TOKEN` set
- When `sync`, `diff`, `validate`, `doctor`, `push`, `watch`, list or manifest
  operations run in the same process
- Then their git reads carry no bootstrap token

### Requirement: The token is delivered only to the chosen host
The CLI and MCP surfaces SHALL read `CREED_GIT_TOKEN_HOST` and SHALL deliver
`CREED_GIT_TOKEN` only to a remote whose hostname equals that chosen host.
When the variable is unset or empty, the chosen host SHALL be `github.com`.
Every other HTTPS remote or layer named by the same manifest SHALL be opened
without the token.

#### Scenario: Two-host manifest with a chosen host
- Given a manifest declares git layers on `chosen.invalid` and `other.invalid`
- And `CREED_GIT_TOKEN` contains a synthetic value
- And `CREED_GIT_TOKEN_HOST` is `chosen.invalid`
- When CLI `pull` or the MCP `pull` tool opens both layers through the
  controlled local transport
- Then the `chosen.invalid` connection carries HTTP basic auth with that token
- And the `other.invalid` connection carries no credential

#### Scenario: Manifest-only host with the default host
- Given `CREED_GIT_TOKEN` is set and `CREED_GIT_TOKEN_HOST` is unset
- When `pull` opens an HTTPS remote on a host other than `github.com`
- Then that connection carries no credential
- And an HTTPS remote on `github.com` would receive the token

### Requirement: The chosen host is documented
README SHALL state which host receives the token and how the person running
Creed chooses a different one.

#### Scenario: README documents the mechanism
- Given a reader checks the Pull-only HTTPS token section
- Then the default `github.com` host and the `CREED_GIT_TOKEN_HOST` override are
  both described

### Requirement: The token is never persisted or exposed
The token SHALL NOT appear in command-line arguments, remote URLs, manifests,
caches, reports, errors, generated schemas or synced output.

#### Scenario: Synthetic token leakage scan
- Given a synthetic token value
- When Pull and non-Pull operations exercise the service
- Then the recorded endpoint, output, error envelope and disposable project tree
  contain no copy of that value
