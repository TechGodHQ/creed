package cmd

import (
	"context"
	"os"
	"strings"

	"github.com/techgodhq/creed/internal/service"
	"github.com/techgodhq/creed/internal/usecase"
)

// gitTokenEnvVar is the environment variable that supplies an optional
// Pull-only HTTPS token to the CLI and MCP surfaces.
const gitTokenEnvVar = "CREED_GIT_TOKEN"

// envTokenService keeps every operation on a token-free base service except
// Pull. Pull reads CREED_GIT_TOKEN at call time and performs the read against a
// separate token-scoped service, so a long-lived process never reconfigures the
// service used by Sync, Validate, Diff, Check, Push, Watch, Doctor or the
// manifest-management operations.
type envTokenService struct {
	service.Service
	root string
}

var _ service.Service = (*envTokenService)(nil)

// newEnvTokenService creates the CLI/MCP service wrapper for the given project
// root. The environment token is intentionally not read here; it is resolved
// per Pull call so long-lived MCP servers observe the current environment and
// non-Pull operations can never acquire it.
func newEnvTokenService(root string) service.Service {
	return &envTokenService{
		Service: service.New(root),
		root:    root,
	}
}

// Pull delegates to a token-scoped service only when CREED_GIT_TOKEN is
// non-empty. An unset or whitespace-only value preserves the existing
// token-free behavior, including SSH authentication.
func (s *envTokenService) Pull(ctx context.Context, opts usecase.PullOptions) (*usecase.SyncResult, error) {
	token := strings.TrimSpace(os.Getenv(gitTokenEnvVar))
	if token == "" {
		return s.Service.Pull(ctx, opts)
	}
	return service.New(s.root, service.WithGitToken(token)).Pull(ctx, opts)
}
