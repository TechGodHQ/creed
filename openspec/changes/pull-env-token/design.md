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

## Token destination scope (amendment 2026-12-28Z)

The token is not applied to every HTTPS remote a manifest can name. The service
tracks a chosen token host: `WithGitTokenHost(host)` names it, and
`service.New` defaults it to `github.com`. `openGitSource` compares the opened
remote URL's hostname (case-insensitive; scheme, userinfo, path and port are
ignored) with the chosen host and passes `Token` to the git adapter only on an
exact host match. An empty chosen host matches nothing, so delivery fails
closed.

The CLI/MCP bootstrap reads `CREED_GIT_TOKEN_HOST` at Pull time, trims it, and
falls back to `github.com` when it is unset, empty or whitespace-only. The same
`WithGitToken`/`WithGitTokenHost` pair is used for the Pull call only; the base
service remains token-free. A manifest that lists another HTTPS host as a
remote or layer therefore opens that layer without the credential.

## Testing

The cmd tests install a controlled go-git transport for the `https` scheme. It
records the endpoint and `transport.AuthMethod` passed by the service. For the
two-host manifest tests the recorded session is served from a local bare
repository through go-git's file transport, so both layers actually open while
every credential selection is recorded before any byte is read; no socket or
external remote is involved. Tests cover CLI and MCP Pull with the environment
unset, empty, whitespace-only and synthetic non-empty, the github.com default,
a manifest-only host receiving no token, a two-host manifest scoped to the
chosen host for both surfaces, non-Pull operations before and after Pull, and a
token-leak scan of the disposable project tree and output. No real credential or
private remote is involved.
