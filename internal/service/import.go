package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/techgodhq/creed/internal/domain"
	"github.com/techgodhq/creed/internal/ports"
	"github.com/techgodhq/creed/internal/usecase"
)

const (
	// importDefaultFrom is the source file used when ImportOptions.From is empty.
	importDefaultFrom = "AGENTS.md"
	// importedConfigPath is the manifest-relative destination of the imported bytes.
	importedConfigPath = "config/imported.md"
	// importedConfigName is the manifest name of the imported config entry.
	importedConfigName = "imported"
	// importedTarget is the only target enabled by an import manifest.
	importedTarget = "agents"
)

// ImportResult reports the byte-parity outcome of an import operation.
type ImportResult struct {
	// InputBytes is the byte count of the adopted source file.
	InputBytes int `json:"input_bytes"`
	// InputSHA256 is the lowercase hex SHA-256 of the adopted source bytes.
	InputSHA256 string `json:"input_sha256"`
	// RenderedBytes is the byte count the agents target renders from the
	// imported config through the normal sync renderer.
	RenderedBytes int `json:"rendered_bytes"`
	// RenderedSHA256 is the lowercase hex SHA-256 of the rendered bytes.
	RenderedSHA256 string `json:"rendered_sha256"`
	// Equal reports whether the rendered bytes are byte-identical to the input.
	Equal bool `json:"equal"`
}

// Import adopts one existing agent-context file into a fresh Creed project.
// It writes the file byte-for-byte to .creed/config/imported.md and a manifest
// registering exactly that one config with only the agents target enabled and
// no skills. It never calls Init and never writes init scaffold templates.
// It fails closed without writing when .creed already exists, when the
// destination exists, or when the source path is absolute, escaping, a
// symlink, a directory or otherwise not a regular text file.
func (s *Implementation) Import(ctx context.Context, opts usecase.ImportOptions) (ImportResult, error) {
	if err := ctx.Err(); err != nil {
		return ImportResult{}, err
	}
	from := strings.TrimSpace(opts.From)
	if from == "" {
		from = importDefaultFrom
	}
	rel, err := importRelPath(from)
	if err != nil {
		return ImportResult{}, err
	}
	inputPath, err := containedImportPath(s.root, rel)
	if err != nil {
		return ImportResult{}, err
	}
	info, err := os.Lstat(inputPath)
	if err != nil {
		return ImportResult{}, fmt.Errorf("stat import source %s: %w", rel, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return ImportResult{}, fmt.Errorf("import source %s must not be a symlink", rel)
	}
	if !info.Mode().IsRegular() {
		return ImportResult{}, fmt.Errorf("import source %s must be a regular file", rel)
	}
	data, err := os.ReadFile(inputPath)
	if err != nil {
		return ImportResult{}, fmt.Errorf("read import source %s: %w", rel, err)
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return ImportResult{}, fmt.Errorf("import source %s must be a text file", rel)
	}
	if _, err := os.Lstat(s.creedDir()); err == nil {
		return ImportResult{}, fmt.Errorf("creed project already exists at %s; import only populates a fresh project", s.creedDir())
	} else if !os.IsNotExist(err) {
		return ImportResult{}, fmt.Errorf("stat creed dir: %w", err)
	}
	configPath := filepath.Join(s.creedDir(), filepath.FromSlash(importedConfigPath))
	if _, err := os.Lstat(configPath); err == nil {
		return ImportResult{}, fmt.Errorf("import destination %s already exists", importedConfigPath)
	} else if !os.IsNotExist(err) {
		return ImportResult{}, fmt.Errorf("stat import destination: %w", err)
	}

	manifest := domain.NewManifest()
	manifest.Targets = []domain.TargetConfig{{Name: importedTarget, Enabled: true, OutputDir: "."}}
	manifest.Configs = []domain.ConfigEntry{{Name: importedConfigName, Path: importedConfigPath}}

	if err := os.MkdirAll(filepath.Dir(configPath), 0755); err != nil {
		return ImportResult{}, fmt.Errorf("create import config dir: %w", err)
	}
	cleanup := func() {
		_ = os.Remove(s.manifestPath())
		_ = os.Remove(configPath)
		_ = os.Remove(filepath.Dir(configPath))
		_ = os.Remove(s.creedDir())
	}
	file, err := os.OpenFile(configPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		cleanup()
		return ImportResult{}, fmt.Errorf("create import destination: %w", err)
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		cleanup()
		return ImportResult{}, fmt.Errorf("write import destination: %w", err)
	}
	if err := file.Close(); err != nil {
		cleanup()
		return ImportResult{}, fmt.Errorf("close import destination: %w", err)
	}
	if err := s.writeManifest(manifest); err != nil {
		cleanup()
		return ImportResult{}, fmt.Errorf("write import manifest: %w", err)
	}

	rendered, err := s.renderImportedAgents(ctx)
	if err != nil {
		cleanup()
		return ImportResult{}, err
	}
	result := ImportResult{
		InputBytes:     len(data),
		InputSHA256:    sha256Hex(data),
		RenderedBytes:  len(rendered),
		RenderedSHA256: sha256Hex(rendered),
		Equal:          bytes.Equal(data, rendered),
	}
	return result, nil
}

// renderImportedAgents renders the just-imported manifest through the normal
// sync render pipeline and returns the agents context bytes without writing
// any target output to disk.
func (s *Implementation) renderImportedAgents(ctx context.Context) ([]byte, error) {
	source, err := s.openSource(ctx)
	if err != nil {
		return nil, fmt.Errorf("open imported source: %w", err)
	}
	defer source.close()
	capture := &captureEmitter{files: map[string][]byte{}}
	engine := usecase.NewSyncEngine(source.reader, capture)
	result, err := engine.Sync(ctx, usecase.SyncOptions{Target: importedTarget})
	if err != nil {
		return nil, fmt.Errorf("render imported context: %w", err)
	}
	for _, target := range result.Targets {
		if target.Error != nil {
			return nil, fmt.Errorf("render imported context: %w", target.Error)
		}
	}
	content, ok := capture.files[importDefaultFrom]
	if !ok {
		return nil, fmt.Errorf("render imported context: agents target did not render %s", importDefaultFrom)
	}
	return content, nil
}

// captureEmitter is an in-memory ports.TargetEmitter that retains rendered
// file bytes instead of writing them.
type captureEmitter struct {
	files map[string][]byte
}

var _ ports.TargetEmitter = (*captureEmitter)(nil)

// Emit records the rendered files and reports them as written.
func (c *captureEmitter) Emit(ctx context.Context, _ domain.Target, files []ports.EmittedFile) ([]ports.EmitResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	results := make([]ports.EmitResult, 0, len(files))
	for _, file := range files {
		stored := make([]byte, len(file.Content))
		copy(stored, file.Content)
		c.files[file.Path] = stored
		results = append(results, ports.EmitResult{Path: file.Path, Status: ports.EmitStatusWritten})
	}
	return results, nil
}

// Clean is a no-op; the capture emitter owns no on-disk outputs.
func (c *captureEmitter) Clean(context.Context, domain.Target) error { return nil }

// importRelPath validates a slash-relative import path and returns it in
// filesystem form. Absolute paths and parent escapes are rejected.
func importRelPath(from string) (string, error) {
	if filepath.IsAbs(from) {
		return "", fmt.Errorf("import path must be relative: %s", from)
	}
	cleaned := filepath.Clean(filepath.FromSlash(from))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("import path must stay inside the project root: %s", from)
	}
	return cleaned, nil
}

// containedImportPath resolves rel inside root and rejects any path whose
// symlink-resolved form leaves the root.
func containedImportPath(root, rel string) (string, error) {
	inputPath := filepath.Join(root, rel)
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("resolve project root: %w", err)
	}
	resolvedInput, err := filepath.EvalSymlinks(inputPath)
	if err != nil {
		return "", fmt.Errorf("resolve import source %s: %w", rel, err)
	}
	contained, err := filepath.Rel(resolvedRoot, resolvedInput)
	if err != nil || contained == ".." || strings.HasPrefix(contained, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("import path must stay inside the project root: %s", rel)
	}
	return inputPath, nil
}

// sha256Hex returns the lowercase hex SHA-256 of data.
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
