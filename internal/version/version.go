// Package version is the single source of truth for Creed's release version.
package version

// Version is the Creed release version reported by the CLI and the MCP server.
// It defaults to the current release and may be overridden at build time with:
//
//	go build -ldflags "-X github.com/techgodhq/creed/internal/version.Version=<version>" ./...
var Version = "0.5.0"
