# Implementation tasks

- [x] Add `HTTPHandler(allowOrigins)` serving the existing `*MCPServer` at `/mcp` via mcp-go Streamable HTTP.
- [x] Add `ServeHTTP(addr, allowOrigins)` with single `net.Listen`, stderr address report and `http.Server`.
- [x] Add `--http <addr>` (explicit listen address) and repeatable `--allow-origin` to `creed mcp serve`; stdio stays the default.
- [x] Enforce the Origin policy: presented origins rejected with 403 unless allowlisted.
- [x] Add HTTP tests: initialize, tools/list parity with stdio, tools/call list_skills and validate, Origin rejection/acceptance, /mcp-only routing.
- [x] Document the HTTP mode and Origin default in README.md.
- [x] Run `go build ./...`, `go vet ./...`, `go test -race -count=1 ./...`, `go generate ./... && git diff --exit-code`, `gofmt -l .`, `scripts/check-generated.sh`, `git diff --check` and a live loopback smoke.
