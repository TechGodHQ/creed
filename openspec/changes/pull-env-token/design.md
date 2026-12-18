# Design: Pull-only HTTPS token bootstrap

## Service bootstrap

`cmd/root.go` and `cmd/mcp.go` now build their service through
`newEnvTokenService(root)`. The wrapper embeds the canonical `service.Service`
interface so every operation delegates to a token-free base service without
duplicating method implementations.

## Pull-only scope

`envTokenService.Pull` is the only override. It reads `CREED_GIT_TOKEN` at call
time, trims surrounding whitespace, and:

- when the result is empty, delegates to the base service, preserving SSH and
  public-HTTPS behavior;
- when the result is non-empty, creates a fresh
  `service.New(root, service.WithGitToken(token))` and runs only that Pull call
  against it.

The base service is never mutated. A long-lived MCP process can therefore run
any number of Pull calls without reconfiguring the service used by concurrent
or subsequent non-Pull operations. Reading the environment at call time also
keeps the wrapper honest for tests and for processes that resolve their
environment after command construction.

## Boundaries

The token is not added to `PullOptions`, cobra flags, MCP tool schemas, the
manifest, the remote URL, the clone cache, or any report. Push remains on its
existing credential path and is not expanded. Credential-bearing remote URLs
continue to be rejected, and go-git auth remains the only credential transport.

## Testing

The cmd tests install a controlled go-git transport for the `https` scheme. It
records the endpoint and `transport.AuthMethod` passed by the service and fails
immediately without opening a socket. Tests cover CLI and MCP Pull with the
environment unset, empty, whitespace-only and synthetic non-empty, plus
non-Pull operations before and after Pull, and scan the disposable project tree
for token leakage. No real credential or private remote is involved.
