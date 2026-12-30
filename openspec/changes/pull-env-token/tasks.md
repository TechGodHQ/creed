# Implementation tasks

- [x] Add the cmd service wrapper that delegates all operations to a token-free base service.
- [x] Read `CREED_GIT_TOKEN` at Pull time and pass it to a separate `WithGitToken` service.
- [x] Wire the wrapper into CLI generated commands and the MCP serve command.
- [x] Add offline fake-transport tests for CLI Pull and MCP Pull with unset, empty and synthetic non-empty environments.
- [x] Prove non-Pull operations before and after Pull carry no bootstrap token.
- [x] Prove the synthetic token does not leak into URLs, project files, errors or command output.
- [x] Document the Pull-only token behavior in README.
- [x] Scope the token to a chosen host: `WithGitTokenHost` with a `github.com` default and `CREED_GIT_TOKEN_HOST` override.
- [x] Prove with a two-host manifest through the controlled local transport, for CLI pull and MCP pull, that only the chosen host receives the token and the other host's connection carries no credential.
- [x] Document the chosen host mechanism and the host that receives the token in README and this OpenSpec change.
- [x] Run build, race tests, vet, gofmt, generated-surface checks and diff checks.
