package ports

import (
	"context"

	"github.com/techgodhq/creed/internal/domain"
)

// EmittedFile represents a single file to be written to a target output location.
type EmittedFile struct {
	// Path is the relative path where the file should be written,
	// relative to the target's output directory.
	Path string
	// Content is the raw file content to write.
	Content []byte
}

// EmitResult captures the outcome of emitting a single file.
type EmitResult struct {
	// Path is the file path that was emitted.
	Path string
	// Status is the emit status: "written", "skipped", or "error".
	Status string
	// Error holds any error that occurred, or nil on success.
	Error error
}

// Emit status constants used in EmitResult.Status.
const (
	EmitStatusWritten = "written"
	EmitStatusSkipped = "skipped"
	EmitStatusError   = "error"
)

// TargetEmitter is the port for writing synced files to a target's output location.
// Implementations MUST NOT expose filesystem or network internals to callers —
// only the domain-level abstractions defined here.
type TargetEmitter interface {
	// Emit writes the given files to the target's output directory.
	// Files whose content matches the existing file on disk are skipped.
	// Returns per-file results indicating written/skipped/error status.
	Emit(ctx context.Context, target domain.Target, files []EmittedFile) ([]EmitResult, error)

	// Clean removes all files and directories associated with the target
	// from the output location.
	Clean(ctx context.Context, target domain.Target) error
}

// ExistingFile is a generated output currently owned by a target.
type ExistingFile struct {
	Path    string
	Content []byte
}

// OutputInventory is an optional read-only capability used to read candidate
// outputs and identify stale generated output. Candidates must be included even
// if no prior ownership record exists, so pre-existing matching output is clean.
type OutputInventory interface {
	ExistingFiles(ctx context.Context, target domain.Target, candidates []EmittedFile) ([]ExistingFile, error)
}

// OwnershipRecord is one prior successful ownership record: the target that
// emitted the files and the recorded outputs that still exist on disk.
type OwnershipRecord struct {
	// Target is the canonical target name that owns the record.
	Target string
	// Files contains recorded output paths that still exist on disk, with their
	// current content. Missing recorded paths are omitted.
	Files []ExistingFile
}

// OwnershipInventory is an optional read-only capability used to enumerate
// ownership records for targets that may no longer be enabled. Implementations
// must never write, delete or prune while enumerating.
type OwnershipInventory interface {
	OwnershipRecords(ctx context.Context) ([]OwnershipRecord, error)
}

// GeneratedAttributeManager optionally produces the Creed-owned portion of a
// repository's .gitattributes file for a target's rendered outputs. The
// returned file preserves user-authored attributes and is included by both sync
// and diff so their metadata view cannot drift.
type GeneratedAttributeManager interface {
	GeneratedAttributes(ctx context.Context, target domain.Target, files []EmittedFile) (*EmittedFile, error)
}
