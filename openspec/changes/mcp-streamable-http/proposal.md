# Proposal: MCP Streamable HTTP transport

## Problem

`creed mcp serve` exposes the generated Creed MCP tools over stdio only. The
tools are already registered once on a single `*MCPServer` in `internal/mcp`, but
a remote MCP client cannot reach them: there is no HTTP entry point, so every
client must launch a local process.

## Proposal

Add a bounded optional transport to the existing command. `creed mcp serve`
keeps stdio as its default and unchanged behavior. When `--http <addr>` is
provided (for example `127.0.0.1:8080`), the same registered
`*MCPServer` is served over MCP Streamable HTTP at `/mcp` using the pinned
`github.com/mark3labs/mcp-go` streamable server. There is one tool registration
path for both transports.

Because the HTTP transport can be reached by browser-originated requests, the
server rejects any request that presents an `Origin` header unless that exact
origin is listed with the repeatable `--allow-origin` flag. With no allowlist the
secure default rejects every presented `Origin`; clients that send no `Origin`
header are unaffected.

## Acceptance

- `creed mcp serve --root <tmp> --http 127.0.0.1:<port>` answers an MCP
  `initialize` handshake and `tools/list` at `/mcp` with exactly the same tool
  name set as the stdio surface (18 tools at the implementation base
  `22959aa`, where `Import` has landed; the count is asserted as parity, not a
  literal).
- `tools/call` for `list_skills` and `validate` succeeds over HTTP against a
  temp project root.
- A request presenting an `Origin` header receives `403` by default, and an
  allowlisted origin is accepted.
- Existing stdio behavior and the full race test suite stay green.

## Out of scope

- Changing tool semantics or adding tools.
- Git token handling for pull/push over HTTP (CREED-12).
- Deployment, gateway or Funnel exposure.
- Release, publication, credentials or consumer repins.
