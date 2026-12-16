// Package usecase implements the application-layer use cases for creed.
// The SyncEngine orchestrates source-to-target synchronization by reading
// from a SourceReader, preparing files per target, and emitting via a
// TargetEmitter.
package usecase

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/techgodhq/creed/internal/domain"
	"github.com/techgodhq/creed/internal/ports"
	"github.com/techgodhq/creed/internal/skillmeta"
)

// previewEmitter is an optional emitter capability for dry-run diff previews.
// Implementations return EmitStatusWritten for files that would be written and
// EmitStatusSkipped for files that are already identical.
type previewEmitter interface {
	Preview(ctx context.Context, target domain.Target, files []ports.EmittedFile) ([]ports.EmitResult, error)
}

// SyncEngine orchestrates synchronization from a source to one or more targets.
// It is the core use case of creed: read context from the source, resolve
// emit paths for each target, and write files through the emitter.
type SyncEngine struct {
	source  ports.SourceReader
	emitter ports.TargetEmitter
}

// NewSyncEngine creates a SyncEngine with the given source reader and emitter.
func NewSyncEngine(source ports.SourceReader, emitter ports.TargetEmitter) *SyncEngine {
	return &SyncEngine{
		source:  source,
		emitter: emitter,
	}
}

// Sync performs a synchronization from the source to all applicable targets
// as determined by the manifest and the provided options.
//
// The operation is idempotent: running Sync twice with the same source
// produces identical file content, and the second run reports all files
// as skipped (unless Force is set).
//
// Partial failures do not abort the entire operation: if one target fails,
// remaining targets are still processed and their results are reported.
func (e *SyncEngine) Sync(ctx context.Context, opts SyncOptions) (*SyncResult, error) {
	// Read the manifest to discover targets, skills, and configs.
	manifest, err := e.source.ReadManifest(ctx)
	if err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}

	// Resolve which targets to sync based on manifest state and options.
	targetConfigs, err := resolveTargets(manifest, opts)
	if err != nil {
		return nil, err
	}

	// Read all skills and configs referenced in the manifest.
	skills, err := readAllSkills(ctx, e.source, manifest)
	if err != nil {
		return nil, fmt.Errorf("read skills: %w", err)
	}
	configs, err := readAllConfigs(ctx, e.source, manifest)
	if err != nil {
		return nil, fmt.Errorf("read configs: %w", err)
	}

	// Sync each target independently. A failure on one target does not
	// prevent the others from being processed.
	result := &SyncResult{Targets: make([]TargetResult, 0, len(targetConfigs))}
	for _, config := range targetConfigs {
		// Respect context cancellation between targets.
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
		result.Targets = append(result.Targets, e.syncTarget(ctx, config, skills, configs, opts))
	}

	// Report retained orphaned outputs owned by disabled or absent targets.
	// This summary is nonfatal: a detection failure never fails the sync, and
	// sync never deletes, moves, renames or rewrites these outputs.
	if opts.Target == "" {
		enabled := make(map[string]struct{}, len(manifest.Targets))
		for _, config := range manifest.Targets {
			if config.Enabled {
				enabled[config.Name] = struct{}{}
			}
		}
		if desired, err := e.desiredOutputUnion(ctx, manifest, skills, configs); err == nil {
			if orphans, err := e.orphanedOutputs(ctx, enabled, desired); err == nil {
				result.OrphanedOutputs = make([]OrphanedOutput, 0, len(orphans))
				for _, orphan := range orphans {
					result.OrphanedOutputs = append(result.OrphanedOutputs, OrphanedOutput{Target: orphan.target, Path: orphan.path})
				}
			}
		}
	}

	return result, nil
}

// resolveTargets determines the set of target configs to sync.
func resolveTargets(manifest *domain.Manifest, opts SyncOptions) ([]domain.TargetConfig, error) {
	if opts.Target != "" {
		// A specific target was requested. It must exist in the manifest.
		for _, tc := range manifest.Targets {
			if tc.Name == opts.Target {
				config := normalizeTargetConfig(tc)
				if err := validateTargetConfig(config); err != nil {
					return nil, err
				}
				return []domain.TargetConfig{config}, nil
			}
		}
		return nil, fmt.Errorf("target %q not found in manifest", opts.Target)
	}

	// No specific target: sync all enabled targets, sorted for determinism.
	configs := make([]domain.TargetConfig, 0, len(manifest.Targets))
	for _, tc := range manifest.Targets {
		if tc.Enabled {
			config := normalizeTargetConfig(tc)
			if err := validateTargetConfig(config); err != nil {
				return nil, err
			}
			configs = append(configs, config)
		}
	}
	sort.Slice(configs, func(i, j int) bool { return configs[i].Name < configs[j].Name })
	return configs, nil

}

// normalizeTargetConfig applies manifest defaults to a target config.
func normalizeTargetConfig(config domain.TargetConfig) domain.TargetConfig {
	if config.OutputDir == "" {
		config.OutputDir = "."
	}
	return config
}

func validateTargetConfig(config domain.TargetConfig) error {
	if config.OutputDir == "" || config.OutputDir == "." {
		return nil
	}
	if filepath.IsAbs(config.OutputDir) {
		return fmt.Errorf("target %q output_dir must be relative: %s", config.Name, config.OutputDir)
	}
	clean := filepath.Clean(config.OutputDir)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return fmt.Errorf("target %q output_dir escapes project root: %s", config.Name, config.OutputDir)
	}
	return nil
}

// syncTarget syncs a single target and returns its result.
func (e *SyncEngine) syncTarget(
	ctx context.Context,
	config domain.TargetConfig,
	skills []domain.Skill,
	configs []domain.ConfigFile,
	opts SyncOptions,
) TargetResult {
	start := time.Now()
	name := config.Name
	tr := TargetResult{Target: name}

	// Look up the target definition from the domain registry.
	target, err := domain.LookupTarget(name)
	if err != nil {
		tr.Error = fmt.Errorf("unknown target %q: %w", name, err)
		tr.Duration = time.Since(start)
		return tr
	}

	// Prepare the files to emit for this target.
	target = targetWithOutputDir(target, config.OutputDir)
	files, err := prepareFiles(target, skills, configs)
	if err != nil {
		tr.Error = fmt.Errorf("prepare target %q: %w", name, err)
		tr.Duration = time.Since(start)
		return tr
	}
	files, err = e.withGeneratedAttributes(ctx, *target, files)
	if err != nil {
		tr.Error = fmt.Errorf("prepare generated attributes for target %q: %w", name, err)
		tr.Duration = time.Since(start)
		return tr
	}

	// Dry-run: report what would change without writing. Emitters that can
	// inspect their destination should report skipped for files that are already
	// identical; generic emitters fall back to reporting the candidate set.
	if opts.DryRun {
		tr = e.previewTarget(ctx, tr, target, files)
		tr.Duration = time.Since(start)
		return tr
	}

	// Force mode: clean existing files first so everything rewrites.
	if opts.Force {
		if err := e.emitter.Clean(ctx, *target); err != nil {
			tr.Error = fmt.Errorf("clean target %q: %w", name, err)
			tr.Duration = time.Since(start)
			return tr
		}
	}

	// Emit content files, then update metadata separately so normal sync output
	// continues to describe only the requested target artifacts.
	contentFiles, attributeFiles := splitAttributeFile(files)
	emitResults, err := e.emitter.Emit(ctx, *target, contentFiles)
	if err != nil {
		tr.Error = fmt.Errorf("emit to target %q: %w", name, err)
		tr.Duration = time.Since(start)
		return tr
	}
	// Do not claim a file is generated unless every content artifact was
	// successfully emitted. LocalFS may return per-file failures without an
	// aggregate error.
	for _, emitResult := range emitResults {
		if emitResult.Status == ports.EmitStatusError {
			tr.Error = fmt.Errorf("emit to target %q: %w", name, emitResult.Error)
			tr.Duration = time.Since(start)
			return tr
		}
	}
	if len(attributeFiles) > 0 {
		attributeResults, err := e.emitter.Emit(ctx, *target, attributeFiles)
		if err != nil {
			tr.Error = fmt.Errorf("emit generated attributes for target %q: %w", name, err)
			tr.Duration = time.Since(start)
			return tr
		}
		for _, attributeResult := range attributeResults {
			if attributeResult.Status == ports.EmitStatusError {
				tr.Error = fmt.Errorf("emit generated attributes for target %q: %w", name, attributeResult.Error)
				tr.Duration = time.Since(start)
				return tr
			}
		}
	}

	// Map emitter results to use-case file results and aggregate counts.
	for _, er := range emitResults {
		status := er.Status
		if status == ports.EmitStatusError {
			status = StatusFailed
		}
		fr := FileResult{Path: er.Path, Status: status, Error: er.Error}
		tr.Files = append(tr.Files, fr)

		switch status {
		case StatusWritten:
			tr.FilesWritten++
		case StatusSkipped:
			tr.FilesSkipped++
		case StatusFailed:
			tr.FilesFailed++
		}
	}

	tr.Duration = time.Since(start)
	return tr
}

// previewTarget reports dry-run results without writing files.
func (e *SyncEngine) previewTarget(
	ctx context.Context,
	tr TargetResult,
	target *domain.Target,
	files []ports.EmittedFile,
) TargetResult {
	previewer, ok := e.emitter.(previewEmitter)
	if !ok {
		for _, f := range files {
			tr.Files = append(tr.Files, FileResult{Path: f.Path, Status: StatusWouldWrite})
			tr.FilesWouldWrite++
		}
		return tr
	}

	previewResults, err := previewer.Preview(ctx, *target, files)
	if err != nil {
		tr.Error = fmt.Errorf("preview target %q: %w", target.Name, err)
		return tr
	}
	for _, er := range previewResults {
		status := er.Status
		if status == ports.EmitStatusWritten {
			status = StatusWouldWrite
		} else if status == ports.EmitStatusError {
			status = StatusFailed
		}
		tr.Files = append(tr.Files, FileResult{Path: er.Path, Status: status, Error: er.Error})
		switch status {
		case StatusWouldWrite:
			tr.FilesWouldWrite++
		case StatusSkipped:
			tr.FilesSkipped++
		case StatusFailed:
			tr.FilesFailed++
		}
	}
	return tr
}

// targetWithOutputDir returns a target whose emit paths are rooted under the
// manifest-configured output directory.
func targetWithOutputDir(target *domain.Target, outputDir string) *domain.Target {
	if outputDir == "" || outputDir == "." {
		return target
	}
	copy := *target
	if target.Outputs != nil {
		copy.Outputs = func(projectName string) []domain.TargetOutput {
			outputs := target.Outputs(projectName)
			prefixed := make([]domain.TargetOutput, 0, len(outputs))
			for _, output := range outputs {
				path := prefixOutputPath(outputDir, output.Path)
				prefixed = append(prefixed, domain.TargetOutput{
					Path:   path,
					Kind:   output.Kind,
					Format: output.Format,
				})
			}
			return prefixed
		}
	}
	copy.EmitPaths = func(projectName string) []string {
		paths := target.EmitPaths(projectName)
		prefixed := make([]string, 0, len(paths))
		for _, path := range paths {
			prefixed = append(prefixed, prefixOutputPath(outputDir, path))
		}
		return prefixed
	}
	return &copy
}

func prefixOutputPath(outputDir, path string) string {
	joined := filepath.ToSlash(filepath.Join(outputDir, path))
	if isDirPath(path) && !isDirPath(joined) {
		joined += "/"
	}
	return joined
}

func splitAttributeFile(files []ports.EmittedFile) (content, attributes []ports.EmittedFile) {
	for _, file := range files {
		if file.Path == ".gitattributes" {
			attributes = append(attributes, file)
			continue
		}
		content = append(content, file)
	}
	return content, attributes
}

func (e *SyncEngine) withGeneratedAttributes(ctx context.Context, target domain.Target, files []ports.EmittedFile) ([]ports.EmittedFile, error) {
	manager, ok := e.emitter.(ports.GeneratedAttributeManager)
	if !ok {
		return files, nil
	}
	attributes, err := manager.GeneratedAttributes(ctx, target, files)
	if err != nil || attributes == nil {
		return files, err
	}
	return append(files, *attributes), nil
}

// prepareFiles builds the list of files to emit for a target based on
// its semantic output descriptors and the available skills and configs.
//
// Context outputs receive aggregated config content. Skill directory outputs
// receive one markdown file per skill. Config outputs receive target-specific
// generated configuration content.
func prepareFiles(target *domain.Target, skills []domain.Skill, configs []domain.ConfigFile) ([]ports.EmittedFile, error) {
	var files []ports.EmittedFile
	outputs := targetOutputs(target)
	renderers := targetOutputRenderers(target, outputs)

	for _, output := range outputs {
		renderer, ok := renderers[output.Kind]
		if !ok {
			return nil, fmt.Errorf("unknown output kind %q for path %q", output.Kind, output.Path)
		}
		rendered, err := renderer(output, renderInputs{skills: skills, configs: configs})
		if err != nil {
			return nil, fmt.Errorf("render output %q (%s): %w", output.Path, output.Kind, err)
		}
		files = append(files, rendered...)
	}

	return files, nil
}

type renderInputs struct {
	skills  []domain.Skill
	configs []domain.ConfigFile
}

type targetOutputRenderer func(domain.TargetOutput, renderInputs) ([]ports.EmittedFile, error)

func targetOutputRenderers(target *domain.Target, outputs []domain.TargetOutput) map[domain.OutputKind]targetOutputRenderer {
	renderers := map[domain.OutputKind]targetOutputRenderer{
		domain.OutputKindContext:  renderContextOutput,
		domain.OutputKindSkillDir: renderSkillDirOutput,
		domain.OutputKindConfig:   renderGenericConfigOutput,
	}
	if target.Name == "aider" {
		renderers[domain.OutputKindConfig] = renderAiderConfigOutput(outputs)
	}
	return renderers
}

func renderContextOutput(output domain.TargetOutput, inputs renderInputs) ([]ports.EmittedFile, error) {
	content := aggregateConfigs(inputs.configs)
	if len(content) == 0 {
		return nil, nil
	}
	return []ports.EmittedFile{{Path: output.Path, Content: content}}, nil
}

// skillFileName is the required markdown entrypoint of a directory-shaped
// skill; it must match localfs.skillFileName.
const skillFileName = "SKILL.md"

// checkSkillFrontmatter enforces the skill discovery contract at generation
// time: when a skill declares frontmatter, its name must match the manifest
// and it must carry a description. Missing frontmatter is not a render error
// (validate warns about it); broken or mismatched frontmatter is.
func checkSkillFrontmatter(skill domain.Skill) []skillmeta.Problem {
	fm, found, problems := skillmeta.Parse(skill.Content)
	if !found {
		return nil
	}
	if len(problems) > 0 {
		return problems
	}
	return skillmeta.Validate(skill.Name, fm)
}

func renderSkillDirOutput(output domain.TargetOutput, inputs renderInputs) ([]ports.EmittedFile, error) {
	files := make([]ports.EmittedFile, 0, len(inputs.skills))
	for _, skill := range inputs.skills {
		if err := validateSkillName(skill.Name); err != nil {
			return nil, fmt.Errorf("skill %q: %w", skill.Name, err)
		}
		if problems := checkSkillFrontmatter(skill); len(problems) > 0 {
			return nil, fmt.Errorf("skill %q (%s): %s", skill.Name, skill.Path, problems[0].Message)
		}
		if skill.IsDirectory() {
			files = append(files, ports.EmittedFile{
				Path:    output.Path + skill.Name + "/" + skillFileName,
				Content: skill.Content,
			})
			support := make([]string, 0, len(skill.Files))
			for rel := range skill.Files {
				support = append(support, rel)
			}
			sort.Strings(support)
			for _, rel := range support {
				files = append(files, ports.EmittedFile{
					Path:    output.Path + skill.Name + "/" + rel,
					Content: skill.Files[rel],
				})
			}
			continue
		}
		files = append(files, ports.EmittedFile{
			Path:    output.Path + skill.Name + ".md",
			Content: skill.Content,
		})
	}
	return files, nil
}

func renderGenericConfigOutput(domain.TargetOutput, renderInputs) ([]ports.EmittedFile, error) {
	return nil, nil
}

func renderAiderConfigOutput(outputs []domain.TargetOutput) targetOutputRenderer {
	return func(output domain.TargetOutput, inputs renderInputs) ([]ports.EmittedFile, error) {
		if len(aggregateConfigs(inputs.configs)) == 0 {
			return nil, nil
		}
		for _, candidate := range outputs {
			if candidate.Kind == domain.OutputKindContext {
				return []ports.EmittedFile{{
					Path:    output.Path,
					Content: []byte("read:\n  - " + candidate.Path + "\n"),
				}}, nil
			}
		}
		return nil, nil
	}
}

func targetOutputs(target *domain.Target) []domain.TargetOutput {
	if target.Outputs != nil {
		return target.Outputs("")
	}

	outputs := make([]domain.TargetOutput, 0, len(target.EmitPaths("")))
	filePathSeen := false
	for _, emitPath := range target.EmitPaths("") {
		kind := domain.OutputKindSkillDir
		if !isDirPath(emitPath) {
			if filePathSeen {
				continue
			}
			filePathSeen = true
			kind = domain.OutputKindContext
		}
		outputs = append(outputs, domain.TargetOutput{Path: emitPath, Kind: kind})
	}
	return outputs
}

// isDirPath returns true if the path represents a directory (ends with "/").
func isDirPath(path string) bool {
	return strings.HasSuffix(path, "/")
}

func validateSkillName(name string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("name is required")
	}
	if filepath.IsAbs(filepath.FromSlash(name)) || strings.ContainsAny(name, "/\\") {
		return fmt.Errorf("name must be a single relative path component")
	}
	clean := filepath.Clean(filepath.FromSlash(name))
	if clean == "." || clean == ".." || clean != filepath.FromSlash(name) {
		return fmt.Errorf("name must be a single relative path component")
	}
	return nil
}

// aggregateConfigs concatenates all config file contents, separated by
// a markdown horizontal rule for readability.
func aggregateConfigs(configs []domain.ConfigFile) []byte {
	if len(configs) == 0 {
		return nil
	}
	var buf bytes.Buffer
	for i, c := range configs {
		if i > 0 {
			buf.WriteString("\n---\n\n")
		}
		buf.Write(c.Content)
	}
	return buf.Bytes()
}

// readAllSkills reads the full content of every skill declared in the manifest.
func readAllSkills(ctx context.Context, source ports.SourceReader, manifest *domain.Manifest) ([]domain.Skill, error) {
	skills := make([]domain.Skill, 0, len(manifest.Skills))
	for _, entry := range manifest.Skills {
		skill, err := source.ReadSkill(ctx, entry.Name)
		if err != nil {
			return nil, fmt.Errorf("skill %q: %w", entry.Name, err)
		}
		if skill == nil {
			return nil, fmt.Errorf("skill %q: source returned nil", entry.Name)
		}
		skills = append(skills, *skill)
	}
	return skills, nil
}

// readAllConfigs reads the full content of every config declared in the manifest.
func readAllConfigs(ctx context.Context, source ports.SourceReader, manifest *domain.Manifest) ([]domain.ConfigFile, error) {
	configs := make([]domain.ConfigFile, 0, len(manifest.Configs))
	for _, entry := range manifest.Configs {
		config, err := source.ReadConfig(ctx, entry.Name)
		if err != nil {
			return nil, fmt.Errorf("config %q: %w", entry.Name, err)
		}
		if config == nil {
			return nil, fmt.Errorf("config %q: source returned nil", entry.Name)
		}
		configs = append(configs, *config)
	}
	return configs, nil
}
