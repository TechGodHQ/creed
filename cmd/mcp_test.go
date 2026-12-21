package cmd

import (
	"context"
	"errors"
	"testing"
	"time"

	mcpclient "github.com/mark3labs/mcp-go/client"
	mcplib "github.com/mark3labs/mcp-go/mcp"

	mcpserver "github.com/techgodhq/creed/internal/mcp"
	"github.com/techgodhq/creed/internal/service"
	"github.com/techgodhq/creed/internal/version"
)

func TestMCPCommandRegistersServeSubcommand(t *testing.T) {
	matches := 0
	for _, command := range rootCmd.Commands() {
		if command.Name() == "mcp" {
			matches++
			if _, _, err := command.Find([]string{"serve"}); err != nil {
				t.Fatalf("mcp command should register serve subcommand: %v", err)
			}
		}
	}
	if matches != 1 {
		t.Fatalf("expected exactly one mcp command, got %d", matches)
	}
}

func TestMCPServeCommandStartsGeneratedServer(t *testing.T) {
	called := false
	cmd := newMCPCommand(".", func(server *mcpserver.Server) error {
		called = true
		for _, want := range []string{"list_targets", "sync"} {
			if !containsString(server.ToolNames(), want) {
				t.Fatalf("serve command constructed MCP server without %q tool: %v", want, server.ToolNames())
			}
		}
		return nil
	})
	cmd.SetArgs([]string{"serve"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("mcp serve command failed: %v", err)
	}
	if !called {
		t.Fatal("mcp serve command did not start server")
	}
}

func TestMCPServeCommandReturnsServeError(t *testing.T) {
	wantErr := errors.New("stdio closed")
	cmd := newMCPCommand(".", func(server *mcpserver.Server) error {
		return wantErr
	})
	cmd.SetArgs([]string{"serve"})

	if err := cmd.Execute(); !errors.Is(err, wantErr) {
		t.Fatalf("mcp serve error = %v, want %v", err, wantErr)
	}
}

func TestCLIAndMCPReportSameVersion(t *testing.T) {
	if rootCmd.Version != version.Version {
		t.Fatalf("CLI version = %q, want %q", rootCmd.Version, version.Version)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	server := mcpserver.NewServer(service.New("."))
	client, err := mcpclient.NewInProcessClient(server.MCPServer())
	if err != nil {
		t.Fatalf("NewInProcessClient: %v", err)
	}
	if err := client.Start(ctx); err != nil {
		t.Fatalf("client.Start: %v", err)
	}
	defer client.Close()

	initRequest := mcplib.InitializeRequest{}
	initRequest.Params.ProtocolVersion = mcplib.LATEST_PROTOCOL_VERSION
	initRequest.Params.ClientInfo = mcplib.Implementation{Name: "creed-version-test", Version: "0.1.0"}
	result, err := client.Initialize(ctx, initRequest)
	if err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if result.ServerInfo.Version != rootCmd.Version {
		t.Fatalf("MCP serverInfo version = %q, want CLI version %q", result.ServerInfo.Version, rootCmd.Version)
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
