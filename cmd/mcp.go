package cmd

import (
	"github.com/spf13/cobra"

	mcpserver "github.com/techgodhq/creed/internal/mcp"
	"github.com/techgodhq/creed/internal/service"
)

type mcpServeFunc func(*mcpserver.Server) error

func newMCPCommand(defaultRoot string, serve mcpServeFunc) *cobra.Command {
	mcpCmd := &cobra.Command{
		Use:   "mcp",
		Short: "Run Creed MCP tooling",
		Long:  "Run Creed's Model Context Protocol (MCP) tooling for agent clients.",
	}

	root := defaultRoot
	var httpAddr string
	var allowOrigins []string
	serveCmd := &cobra.Command{
		Use:   "serve",
		Short: "Serve generated Creed MCP tools over stdio or Streamable HTTP",
		Long:  "Serve generated Creed MCP tools over stdio (default) or MCP Streamable HTTP at /mcp for MCP-compatible clients such as Claude Desktop and Cursor.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			server := mcpserver.NewServer(service.New(root))
			if httpAddr != "" {
				return server.ServeHTTP(httpAddr, allowOrigins)
			}
			return serve(server)
		},
	}
	serveCmd.Flags().StringVar(&root, "root", defaultRoot, "project root containing .creed")
	serveCmd.Flags().StringVar(&httpAddr, "http", "", "serve MCP Streamable HTTP at /mcp on this address instead of stdio (for example 127.0.0.1:8080)")
	serveCmd.Flags().StringArrayVar(&allowOrigins, "allow-origin", nil, "Origin allowed to call the HTTP transport (repeatable); every presented Origin is rejected when unset")

	mcpCmd.AddCommand(serveCmd)
	return mcpCmd
}

func serveMCPStdio(server *mcpserver.Server) error {
	return server.ServeStdio()
}
