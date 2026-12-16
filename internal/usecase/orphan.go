package usecase

import (
	"context"
	"fmt"
	"sort"

	"github.com/techgodhq/creed/internal/domain"
	"github.com/techgodhq/creed/internal/ports"
)

// orphanedOutput is an existing recorded output whose owning target is no
// longer enabled and whose path is not desired by any enabled target.
type orphanedOutput struct {
	target  string
	path    string
	content []byte
}

// orphanedOutputs enumerates prior ownership records for targets that are not
// currently enabled and returns the recorded paths that still exist on disk and
// are not desired by any enabled target. Enumeration is strictly read-only:
// nothing is deleted, moved, renamed or rewritten.
//
// Shared paths are reported once, under the lexicographically first owning
// target, so deterministic target-then-path ordering is preserved even when
// several disabled targets recorded the same output.
func (e *SyncEngine) orphanedOutputs(ctx context.Context, enabled map[string]struct{}, desired map[string]struct{}) ([]orphanedOutput, error) {
	inventory, ok := e.emitter.(ports.OwnershipInventory)
	if !ok {
		return nil, nil
	}
	records, err := inventory.OwnershipRecords(ctx)
	if err != nil {
		return nil, err
	}
	candidates := make([]orphanedOutput, 0)
	for _, record := range records {
		if _, active := enabled[record.Target]; active {
			continue
		}
		for _, file := range record.Files {
			candidates = append(candidates, orphanedOutput{target: record.Target, path: file.Path, content: file.Content})
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].target != candidates[j].target {
			return candidates[i].target < candidates[j].target
		}
		return candidates[i].path < candidates[j].path
	})
	seen := make(map[string]struct{}, len(candidates))
	orphans := make([]orphanedOutput, 0, len(candidates))
	for _, candidate := range candidates {
		if _, wanted := desired[candidate.path]; wanted {
			continue
		}
		if _, duplicate := seen[candidate.path]; duplicate {
			continue
		}
		seen[candidate.path] = struct{}{}
		orphans = append(orphans, candidate)
	}
	return orphans, nil
}

// desiredOutputUnion renders every enabled manifest target and returns the
// union of project-relative output paths that any enabled target desires.
func (e *SyncEngine) desiredOutputUnion(ctx context.Context, manifest *domain.Manifest, skills []domain.Skill, configs []domain.ConfigFile) (map[string]struct{}, error) {
	union := make(map[string]struct{})
	for _, entry := range manifest.Targets {
		if !entry.Enabled {
			continue
		}
		config := normalizeTargetConfig(entry)
		if err := validateTargetConfig(config); err != nil {
			return nil, err
		}
		target, err := domain.LookupTarget(config.Name)
		if err != nil {
			return nil, err
		}
		target = targetWithOutputDir(target, config.OutputDir)
		files, err := prepareFiles(target, skills, configs)
		if err != nil {
			return nil, fmt.Errorf("render target %q: %w", config.Name, err)
		}
		files, err = e.withGeneratedAttributes(ctx, *target, files)
		if err != nil {
			return nil, fmt.Errorf("render generated attributes for target %q: %w", config.Name, err)
		}
		for _, file := range files {
			union[file.Path] = struct{}{}
		}
	}
	return union, nil
}
