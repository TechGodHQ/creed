package usecase

// SyncOptions controls the behavior of a sync operation.
type SyncOptions struct {
	// Target filters the sync to a single target by name.
	// When empty, all enabled targets in the manifest are synced.
	// When non-empty, only the named target is synced (it must exist
	// in the manifest, regardless of its enabled state).
	Target string `json:"target,omitempty"`

	// DryRun, when true, reports the candidate file set that would be
	// emitted without writing anything to disk. Files are reported with
	// status "would_write". Note: dry-run reports all candidate files,
	// not the delta — files that are already up-to-date and would be
	// skipped on a real run are still reported as "would_write" in v1.
	// True delta reporting would require a preview/diff port method.
	DryRun bool `json:"dry_run,omitempty"`

	// Force, when true, causes identical files to be overwritten
	// instead of skipped. The target's existing files are cleaned
	// before emitting so all files are rewritten fresh.
	Force bool `json:"force,omitempty"`
}

// PullOptions controls the behavior of a pull operation.
type PullOptions struct {
	// RemoteURL optionally sets or updates the shared git layer. When empty,
	// pull uses the remote already configured in the manifest.
	RemoteURL string `json:"remote_url,omitempty"`

	// DryRun previews rendered outputs and never writes the manifest or target
	// files.
	DryRun bool `json:"dry_run,omitempty"`

	// Force permits pull to overwrite output drift that is different from both
	// the local and incoming renders.
	Force bool `json:"force,omitempty"`
}

// DiffOptions controls the behavior of a diff operation.
type DiffOptions struct {
	// Target filters the diff to one manifest target. When empty, all enabled
	// targets are compared; a named disabled target is still permitted.
	Target string `json:"target,omitempty"`
}

// ImportOptions controls a one-file import of an existing agent-context file.
type ImportOptions struct {
	// From is the relative path of the file to adopt. When empty, it defaults
	// to AGENTS.md. The path must resolve to a regular, non-symlink text file
	// inside the project root.
	From string `json:"from,omitempty"`
}

// PushOptions controls the behavior of a push operation.
type PushOptions struct {
	// RemoteURL optionally sets or updates the remote to publish to. When
	// empty, push uses the remote already configured in the manifest.
	RemoteURL string `json:"remote_url,omitempty"`

	// Author optionally overrides the commit author in "Name <email>" form.
	// When empty, the author is the executing repository's configured git
	// identity. The committer is always that configured identity; an explicit
	// author changes only the author.
	Author string `json:"author,omitempty"`
}
