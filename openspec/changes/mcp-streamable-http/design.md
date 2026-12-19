# Design: MCP Streamable HTTP transport

## Transport wiring

`internal/mcp.Server` already owns the concrete `*serverlib.MCPServer` and the
single `registerGeneratedTools` path. Two new methods reuse it:

- `HTTPHandler(allowOrigins []string) http.Handler` builds one
  `serverlib.NewStreamableHTTPServer(s.mcpServer)` (default endpoint path
  `/mcp`), mounts it on a private `http.ServeMux` at `/mcp`, and wraps the mux in
  the origin policy middleware.
- `ServeHTTP(addr string, allowOrigins []string) error` binds a `net.Listen`
  listener exactly once, reports the actual bound address on stderr (stdout
  stays protocol-clean), and serves the handler through `http.Server`.

`cmd/mcp.go` keeps the existing stdio seam. It adds `--http` (string; an
explicit listen address such as `127.0.0.1:8080`, where port `0` lets the OS
assign one) and repeatable `--allow-origin` (string array). When `--http` is
empty the command calls the unchanged stdio seam; otherwise it calls
`ServeHTTP`. No second handler set or per-tool wiring is introduced.

## Origin policy

mcp-go v0.55.1's streamable server does not itself reject a presented `Origin`
unless CORS is configured (and CORS configuration emits headers rather than
refusing requests), so the policy is an explicit middleware around the mux:

- If the request carries no `Origin`, dispatch normally (non-browser MCP
  clients).
- If it carries an `Origin` that exactly matches an allowlisted value, dispatch
  normally. Allowlist entries are trimmed; empty entries are ignored.
- Otherwise answer `403 Forbidden` with a JSON-RPC error envelope
  (`code -32600`, `message "origin not allowed"`) before the transport sees the
  request.

This mirrors the secure default of rejecting a presented origin while keeping an
explicit opt-in for browser-based clients. No wildcard entries are supported.

## Tests

`internal/mcp/http_test.go` drives a real `service.Implementation` over an
initialized `t.TempDir()` project and an `httptest.NewServer`, so the HTTP path
exercises the same generated handlers as stdio:

- `initialize` handshake with `Mcp-Session-Id` capture,
  `notifications/initialized`, then `tools/list` name-set equality with
  `ToolNames()` (18 tools at base `22959aa`).
- `tools/call` for `list_skills` and `validate`.
- default `Origin` rejection, allowlisted-origin acceptance, and rejection of an
  unlisted origin on an allowlisted handler.
- non-`/mcp` paths return 404.
