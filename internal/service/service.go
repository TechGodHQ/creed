// Package service defines Creed's canonical application API.
//
// The Service interface is the single contract that generated interaction
// surfaces (CLI, MCP, and HTTP) wrap. Keeping all user-visible operations here
// prevents surface drift as capabilities grow.
package service

import (
	"context"

	"github.com/techgodhq/creed/internal/domain"
	"github.com/techgodhq/creed/internal/usecase"
)

// Service is the canonical Creed API surface shared by CLI, MCP, and HTTP
// wrappers.
type Service interface {
	// Init bootstraps a Creed project at the service root.
	Init(ctx context.Context, projectName string) error
	// Sync syncs configured Creed context to one or more targets.
	Sync(ctx context.Context, opts usecase.SyncOptions) (*usecase.SyncResult, error)
	// Validate checks the manifest and its referenced Creed source files without
	// writing outputs. Validation errors are returned in the result so generated
	// CLI, MCP, and HTTP callers receive the same structured diagnostics.
	Validate(ctx context.Context) (ValidationResult, error)
	// Diff previews line-level changes between rendered target output and disk.
	Diff(ctx context.Context, opts usecase.DiffOptions) (*usecase.DiffResult, error)
	// Check is the CI-oriented drift gate. It is non-mutating and returns the
	// same stable diff as Diff; generated CLI surfaces exit 1 when drift exists.
	Check(ctx context.Context, opts usecase.DiffOptions) (*usecase.DiffResult, error)
	// AddSkill registers a skill file in the manifest.
	AddSkill(ctx context.Context, name, sourcePath string) error
	// RemoveSkill removes a skill registration from the manifest.
	RemoveSkill(ctx context.Context, name string) error
	// ListSkills returns all registered skills.
	ListSkills(ctx context.Context) ([]domain.SkillInfo, error)
	// AddConfig registers a configuration file in the manifest.
	AddConfig(ctx context.Context, name, sourcePath string) error
	// RemoveConfig removes a configuration file registration from the manifest.
	RemoveConfig(ctx context.Context, name string) error
	// ListConfigs returns all registered configuration files.
	ListConfigs(ctx context.Context) ([]domain.ConfigInfo, error)
	// ListTargets returns all known targets with manifest enablement metadata.
	ListTargets(ctx context.Context) ([]domain.TargetInfo, error)
	// EnableTarget enables a target in the manifest, creating it if needed.
	EnableTarget(ctx context.Context, name string) error
	// DisableTarget disables a target in the manifest, creating it if needed.
	DisableTarget(ctx context.Context, name string) error
	// Pull syncs from a git remote source into the service root.
	Pull(ctx context.Context, opts usecase.PullOptions) (*usecase.SyncResult, error)
	// Import adopts one existing local agent-context file into a fresh Creed
	// project: it copies the file byte-for-byte to .creed/config/imported.md,
	// writes a one-config, no-skills manifest enabling only the agents target,
	// and reports the input and rendered byte counts, their SHA-256 hashes and
	// a byte-equality flag. It never calls Init, never writes init scaffold
	// files, and fails closed without writing when .creed or the destination
	// already exists or the source path is unsafe. Generated CLI callers exit
	// nonzero when parity fails.
	Import(ctx context.Context, opts usecase.ImportOptions) (ImportResult, error)

	// Push publishes local source changes to the configured remote.
	Push(ctx context.Context, remoteURL string) error
	// PushWithOptions publishes local source changes using the executing
	// repository's configured git identity. The committer always resolves from
	// that configuration; an explicit author overrides only the commit author.
	// Missing configured identity fails closed before any clone, commit or
	// remote operation.
	PushWithOptions(ctx context.Context, opts usecase.PushOptions) error
	// Scan inspects only the local canonical .creed source tree with the finite
	// redacted rule corpus. It performs no writes, git or network operations,
	// and returns deterministic rule/path/line findings.
	Scan(ctx context.Context, opts ScanOptions) (ScanResult, error)
	// PushScanned is the opt-in scanned publish path. It captures the exact
	// local source bytes once, refuses on findings with zero git commands, and
	// otherwise publishes only that sealed capture. The legacy no-scan Push
	// contract is unchanged.
	PushScanned(ctx context.Context, opts PushScanOptions) (PushScanResult, error)
	// Watch registers a Watcher on the project's canonical .creed/
	// sources and runs a debounced sync for each stable change until
	// ctx is cancelled. This is a blocking operation; callers must
	// provide a cancellable context.
	Watch(ctx context.Context, opts usecase.WatchOptions, sink usecase.WatchSink) error
	// Doctor produces a diagnostic report covering the project root,
	// manifest and source presence, validation summary, configured targets,
	// git availability, and generated-output drift. It is non-mutating and
	// never exposes sensitive values. Generated CLI, MCP, and HTTP callers
	// receive the same structured report.
	Doctor(ctx context.Context) (DoctorReport, error)
}
