# MCP transport specification

## Requirements

### Requirement: HTTP transport serves the same tools as stdio
`creed mcp serve --http <addr>` SHALL serve the same registered MCP tool set over
MCP Streamable HTTP at `/mcp` as the stdio transport, from one registration path.

#### Scenario: Tool parity over HTTP
- Given an initialized Creed project and `creed mcp serve --http 127.0.0.1:<port>`
- When a client performs the MCP `initialize` handshake and calls `tools/list`
- Then the returned tool names equal the stdio tool name set exactly

### Requirement: stdio remains the default
`creed mcp serve` without `--http` SHALL keep serving over stdio with unchanged
behavior; stdio tests SHALL remain green.

#### Scenario: Default transport unchanged
- Given a client launches `creed mcp serve --root <project>`
- When it speaks MCP over stdio
- Then the generated tools answer exactly as before this change

### Requirement: Origin-presented requests are rejected unless allowlisted
The HTTP transport SHALL reject any request that presents an `Origin` header with
`403 Forbidden` unless the exact origin value is listed via `--allow-origin`.

#### Scenario: Cross-origin request refused by default
- Given the HTTP transport started without `--allow-origin`
- When a request presents `Origin: https://evil.example`
- Then the server answers 403 and the MCP handler is not invoked

#### Scenario: Allowlisted origin accepted
- Given the HTTP transport started with `--allow-origin https://allowed.example`
- When a request presents `Origin: https://allowed.example`
- Then the MCP handshake proceeds normally
