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

### Requirement: The token is never persisted or exposed
The token SHALL NOT appear in command-line arguments, remote URLs, manifests,
caches, reports, errors, generated schemas or synced output.

#### Scenario: Synthetic token leakage scan
- Given a synthetic token value
- When Pull and non-Pull operations exercise the service
- Then the recorded endpoint, output, error envelope and disposable project tree
  contain no copy of that value
