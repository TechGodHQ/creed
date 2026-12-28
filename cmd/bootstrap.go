package cmd

import (
	"context"
	"os"
	"strings"

	"github.com/techgodhq/creed/internal/service"
	"github.com/techgodhq/creed/internal/usecase"
)

const (
	// gitTokenEnvVar is the environment variable that supplies an optional
	// Pull-only HTTPS token to the CLI and MCP surfaces.
	gitTokenEnvVar = "CREED_GIT_TOKEN"
	// gitTokenHostEnvVar names the only host allowed to receive that token.
	// When unset or empty the github.com default applies.
	gitTokenHostEnvVar  = "CREED_GIT_TOKEN_HOST"
	defaultGitTokenHost = "github.com"
)

// envTokenService keeps every operation on a token-free base service except
// Pull. Pull reads CREED_GIT_TOKEN at call time and performs the read against a
// separate token-scoped service, so a long-lived process never reconfigures the
// service used by Sync, Validate, Diff, Check, Push, Watch, Doctor or the
// manifest-management operations. CREED_GIT_TOKEN_HOST optionally names the
// only host that may receive the token; other HTTPS hosts never receive it.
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
// token-free behavior, including SSH authentication. The token is delivered
// only to the host named by CREED_GIT_TOKEN_HOST, or to github.com when that
// variable is unset or empty; every other HTTPS host is opened without it.
func (s *envTokenService) Pull(ctx context.Context, opts usecase.PullOptions) (*usecase.SyncResult, error) {
	token := strings.TrimSpace(os.Getenv(gitTokenEnvVar))
	if token == "" {
		return s.Service.Pull(ctx, opts)
	}
	host := strings.TrimSpace(os.Getenv(gitTokenHostEnvVar))
	if host == "" {
		host = defaultGitTokenHost
	}
	return service.New(s.root, service.WithGitToken(token), service.WithGitTokenHost(host)).Pull(ctx, opts)
}
