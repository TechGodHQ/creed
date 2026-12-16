package integration

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/techgodhq/creed/internal/adapters/gitremote"
	"github.com/techgodhq/creed/internal/adapters/localfs"
	"github.com/techgodhq/creed/internal/service"
	"github.com/techgodhq/creed/internal/testutil/gitfixture"
	"github.com/techgodhq/creed/internal/usecase"
)

func TestServiceSyncEndToEndLocalSource(t *testing.T) {
	root := newFixtureProject(t)

	result, err := service.New(root).Sync(context.Background(), usecase.SyncOptions{Target: "claude"})
	if err != nil {
		t.Fatalf("sync claude: %v", err)
	}
	if result.HasErrors() {
		t.Fatalf("sync returned target errors: %#v", result.Targets)
	}
	claude := onlyTarget(t, result, "claude")
	if claude.FilesWritten != 3 {
		t.Fatalf("claude files written = %d, want 3", claude.FilesWritten)
	}

	assertFileContains(t, filepath.Join(root, "CLAUDE.md"), "# Project Context")
	assertFileContains(t, filepath.Join(root, ".claude", "skills", "review.md"), "# Review")
	assertFileContains(t, filepath.Join(root, ".claude", "skills", "testing.md"), "# Testing")
}

func TestServiceSyncEndToEndAllTargetsAndIdempotent(t *testing.T) {
	root := newFixtureProject(t)

	first, err := service.New(root).Sync(context.Background(), usecase.SyncOptions{})
	if err != nil {
		t.Fatalf("first sync: %v", err)
	}
	if first.HasErrors() {
		t.Fatalf("first sync returned target errors: %#v", first.Targets)
	}
	if first.TotalFilesWritten() == 0 {
		t.Fatal("first sync should write target files")
	}
	assertAllEnabledTargetFiles(t, root)

	second, err := service.New(root).Sync(context.Background(), usecase.SyncOptions{})
	if err != nil {
		t.Fatalf("second sync: %v", err)
	}
	if second.TotalFilesWritten() != 0 {
		t.Fatalf("second sync wrote %d files, want 0", second.TotalFilesWritten())
	}
	if second.TotalFilesSkipped() == 0 {
		t.Fatal("second sync should skip unchanged files")
	}
}

func TestServiceSyncEndToEndDryRunReportsDiffWithoutWriting(t *testing.T) {
	root := newFixtureProject(t)

	fresh, err := service.New(root).Sync(context.Background(), usecase.SyncOptions{Target: "claude", DryRun: true})
	if err != nil {
		t.Fatalf("fresh dry-run sync: %v", err)
	}
	freshClaude := onlyTarget(t, fresh, "claude")
	if len(freshClaude.Files) != 4 {
		t.Fatalf("fresh dry-run reported %d files, want 4", len(freshClaude.Files))
	}
	for _, file := range freshClaude.Files {
		if file.Status != usecase.StatusWouldWrite {
			t.Fatalf("fresh dry-run file %s status = %s, want %s", file.Path, file.Status, usecase.StatusWouldWrite)
		}
	}
	assertFileMissing(t, filepath.Join(root, "CLAUDE.md"))
	assertFileMissing(t, filepath.Join(root, ".claude", "skills", "review.md"))

	if _, err := service.New(root).Sync(context.Background(), usecase.SyncOptions{Target: "claude"}); err != nil {
		t.Fatalf("write before idempotent dry-run: %v", err)
	}
	idempotent, err := service.New(root).Sync(context.Background(), usecase.SyncOptions{Target: "claude", DryRun: true})
	if err != nil {
		t.Fatalf("idempotent dry-run sync: %v", err)
	}
	idempotentClaude := onlyTarget(t, idempotent, "claude")
	if idempotentClaude.FilesSkipped != 4 {
		t.Fatalf("idempotent dry-run skipped = %d, want 4", idempotentClaude.FilesSkipped)
	}
	for _, file := range idempotentClaude.Files {
		if file.Status != usecase.StatusSkipped {
			t.Fatalf("idempotent dry-run file %s status = %s, want %s", file.Path, file.Status, usecase.StatusSkipped)
		}
	}
}

func TestServiceSyncEndToEndForceRewritesIdenticalFiles(t *testing.T) {
	root := newFixtureProject(t)

	if _, err := service.New(root).Sync(context.Background(), usecase.SyncOptions{Target: "claude"}); err != nil {
		t.Fatalf("first sync: %v", err)
	}
	forced, err := service.New(root).Sync(context.Background(), usecase.SyncOptions{Target: "claude", Force: true})
	if err != nil {
		t.Fatalf("force sync: %v", err)
	}
	claude := onlyTarget(t, forced, "claude")
	if claude.FilesWritten != 3 {
		t.Fatalf("force sync files written = %d, want 3", claude.FilesWritten)
	}
}

func TestGitRemoteSourceEndToEndSyncAllTargets(t *testing.T) {
	remoteWorktree := newFixtureProject(t)
	initGitRepo(t, remoteWorktree)

	root := t.TempDir()
	source := gitremote.NewSource(remoteWorktree, "")
	defer source.Cleanup()
	engine := usecase.NewSyncEngine(source, localfs.NewEmitter(root))

	result, err := engine.Sync(context.Background(), usecase.SyncOptions{})
	if err != nil {
		t.Fatalf("git remote sync: %v", err)
	}
	if result.HasErrors() {
		t.Fatalf("git remote sync returned target errors: %#v", result.Targets)
	}
	assertAllEnabledTargetFiles(t, root)
}

func TestSyncGitFixtureIgnoresAmbientHookPath(t *testing.T) {
	sentinel, marker := gitfixture.SentinelHooks(t)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.hooksPath")
	t.Setenv("GIT_CONFIG_VALUE_0", sentinel)

	root := newFixtureProject(t)
	initGitRepo(t, root)

	if _, err := os.Stat(marker); err == nil {
		t.Fatal("ambient core.hooksPath hook was invoked by the sync git fixture helper")
	}
}

func newFixtureProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, root, ".creed/manifest.yaml", `version: 1
source:
  type: local
  path: .creed
targets:
  - name: claude
    enabled: true
    output_dir: .
  - name: cursor
    enabled: true
    output_dir: .
  - name: codex
    enabled: true
    output_dir: .
  - name: agents
    enabled: true
    output_dir: .
  - name: windsurf
    enabled: true
    output_dir: .
  - name: aider
    enabled: true
    output_dir: .
skills:
  - name: review
    path: skills/review.md
  - name: testing
    path: skills/testing.md
config:
  - name: project
    path: config/project.md
`)
	writeFile(t, root, ".creed/skills/review.md", "# Review\n\nReview the diff against the task goal.\n")
	writeFile(t, root, ".creed/skills/testing.md", "# Testing\n\nRun the smallest meaningful test first.\n")
	writeFile(t, root, ".creed/config/project.md", "# Project Context\n\nThis context is shared across tools.\n")
	return root
}

func TestGeneratedAttributesPreserveUserRulesAndAreIdempotent(t *testing.T) {
	root := newFixtureProject(t)
	writeFile(t, root, ".gitattributes", "*.lock binary\n")

	first, err := service.New(root).Sync(context.Background(), usecase.SyncOptions{Target: "claude"})
	if err != nil || first.HasErrors() {
		t.Fatalf("first sync: result=%#v err=%v", first, err)
	}
	attributes := filepath.Join(root, ".gitattributes")
	assertFileContains(t, attributes, "*.lock binary")
	assertFileContains(t, attributes, "# creed:generated claude begin")
	assertFileContains(t, attributes, "CLAUDE.md linguist-generated=true")
	assertFileContains(t, attributes, ".claude/skills/review.md linguist-generated=true")

	second, err := service.New(root).Sync(context.Background(), usecase.SyncOptions{Target: "claude"})
	if err != nil || second.HasErrors() || second.TotalFilesWritten() != 0 {
		t.Fatalf("idempotent sync: result=%#v err=%v", second, err)
	}
	diff, err := service.New(root).Diff(context.Background(), usecase.DiffOptions{Target: "claude"})
	if err != nil || diff.HasDifferences() {
		t.Fatalf("sync/diff disagreement: diff=%#v err=%v", diff, err)
	}

	// A CRLF checkout must not duplicate or rewrite Creed-owned blocks.
	contents, err := os.ReadFile(attributes)
	if err != nil {
		t.Fatalf("read attributes for CRLF test: %v", err)
	}
	if err := os.WriteFile(attributes, []byte(strings.ReplaceAll(string(contents), "\n", "\r\n")), 0644); err != nil {
		t.Fatalf("write CRLF attributes: %v", err)
	}
	crlf, err := service.New(root).Sync(context.Background(), usecase.SyncOptions{Target: "claude"})
	if err != nil || crlf.HasErrors() || crlf.TotalFilesWritten() != 0 {
		t.Fatalf("CRLF idempotent sync: result=%#v err=%v", crlf, err)
	}

	// Disabled targets retain Creed-owned attribution blocks, matching the
	// stale-output policy: Creed reports stale output rather than deleting
	// metadata that may now coexist with user-authored rules.
	manifest := filepath.Join(root, ".creed", "manifest.yaml")
	manifestContents, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	disabled := strings.Replace(string(manifestContents), "name: claude\n    enabled: true", "name: claude\n    enabled: false", 1)
	if disabled == string(manifestContents) {
		t.Fatal("fixture did not disable claude target")
	}
	if err := os.WriteFile(manifest, []byte(disabled), 0644); err != nil {
		t.Fatalf("disable claude target: %v", err)
	}
	if _, err := service.New(root).Sync(context.Background(), usecase.SyncOptions{}); err != nil {
		t.Fatalf("sync after disabling target: %v", err)
	}
	assertFileContains(t, attributes, "# creed:generated claude begin")
}

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func assertAllEnabledTargetFiles(t *testing.T, root string) {
	t.Helper()
	assertFileContains(t, filepath.Join(root, "CLAUDE.md"), "# Project Context")
	assertFileContains(t, filepath.Join(root, ".claude", "skills", "review.md"), "# Review")
	assertFileContains(t, filepath.Join(root, ".claude", "skills", "testing.md"), "# Testing")
	assertFileContains(t, filepath.Join(root, ".cursor", "rules", "review.md"), "# Review")
	assertFileContains(t, filepath.Join(root, ".cursor", "rules", "testing.md"), "# Testing")
	assertFileContains(t, filepath.Join(root, "AGENTS.md"), "# Project Context")
	assertFileContains(t, filepath.Join(root, ".windsurfrules"), "# Project Context")
	assertFileContains(t, filepath.Join(root, ".aider.conf.yml"), "CONVENTIONS.md")
	assertFileContains(t, filepath.Join(root, "CONVENTIONS.md"), "# Project Context")
}

func assertFileContains(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if !strings.Contains(string(data), want) {
		t.Fatalf("%s does not contain %q; got:\n%s", path, want, string(data))
	}
}

func assertFileMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("%s exists or stat returned non-ENOENT error: %v", path, err)
	}
}

func onlyTarget(t *testing.T, result *usecase.SyncResult, name string) usecase.TargetResult {
	t.Helper()
	for _, target := range result.Targets {
		if target.Target == name {
			return target
		}
	}
	t.Fatalf("target %q not found in result: %#v", name, result.Targets)
	return usecase.TargetResult{}
}

func initGitRepo(t *testing.T, dir string) {
	t.Helper()
	gitfixture.Init(t, dir)
	gitfixture.Run(t, dir, "config", "user.name", "Creed Test")
	gitfixture.Run(t, dir, "config", "user.email", "creed-test@example.invalid")
	gitfixture.Run(t, dir, "add", ".creed")
	gitfixture.Run(t, dir, "commit", "-m", "add creed fixture")
}

func TestCheckReportsOrphanedOutputsAfterClaudeDisabled(t *testing.T) {
	root := newFixtureProject(t)
	ctx := context.Background()
	if result, err := service.New(root).Sync(ctx, usecase.SyncOptions{}); err != nil || result.HasErrors() {
		t.Fatalf("initial sync: result=%#v err=%v", result, err)
	}
	managed := []string{"CLAUDE.md", ".claude/skills/review.md", ".claude/skills/testing.md"}
	snapshot := map[string]string{}
	for _, rel := range append(append([]string{}, managed...), ".creed/.outputs/claude.json") {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s before disabling: %v", rel, err)
		}
		snapshot[rel] = string(data)
	}
	// A file Creed never recorded under the same output directory is never adopted.
	writeFile(t, root, ".claude/skills/unrecorded.md", "# handwritten\n")
	unrecorded, err := os.ReadFile(filepath.Join(root, ".claude", "skills", "unrecorded.md"))
	if err != nil {
		t.Fatal(err)
	}

	manifest := filepath.Join(root, ".creed", "manifest.yaml")
	contents, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	disabled := strings.Replace(string(contents), "name: claude\n    enabled: true", "name: claude\n    enabled: false", 1)
	if disabled == string(contents) {
		t.Fatal("fixture did not disable claude target")
	}
	if err := os.WriteFile(manifest, []byte(disabled), 0644); err != nil {
		t.Fatal(err)
	}

	second, err := service.New(root).Sync(ctx, usecase.SyncOptions{})
	if err != nil {
		t.Fatalf("sync after disabling claude: %v", err)
	}
	wantOrphans := []usecase.OrphanedOutput{
		{Target: "claude", Path: ".claude/skills/review.md"},
		{Target: "claude", Path: ".claude/skills/testing.md"},
		{Target: "claude", Path: "CLAUDE.md"},
	}
	if len(second.OrphanedOutputs) != len(wantOrphans) {
		t.Fatalf("sync orphaned summary = %#v, want %#v", second.OrphanedOutputs, wantOrphans)
	}
	for i, want := range wantOrphans {
		if second.OrphanedOutputs[i] != want {
			t.Fatalf("sync orphan[%d] = %#v, want %#v", i, second.OrphanedOutputs[i], want)
		}
	}
	for rel, before := range snapshot {
		after, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("orphaned output %s was deleted: %v", rel, err)
		}
		if string(after) != before {
			t.Fatalf("orphaned output %s changed bytes", rel)
		}
	}
	neighbor, err := os.ReadFile(filepath.Join(root, ".claude", "skills", "unrecorded.md"))
	if err != nil || string(neighbor) != string(unrecorded) {
		t.Fatalf("unrecorded neighbor changed: err=%v", err)
	}

	check, err := service.New(root).Check(ctx, usecase.DiffOptions{})
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	if !check.HasDifferences() || check.HasEnabledDifferences() {
		t.Fatalf("Check() differences=%t enabled=%t, want orphan-only drift", check.HasDifferences(), check.HasEnabledDifferences())
	}
	if len(check.Orphans) != len(wantOrphans) {
		t.Fatalf("check orphans = %#v, want %#v", check.Orphans, wantOrphans)
	}
	for i, want := range wantOrphans {
		if check.Orphans[i] != want {
			t.Fatalf("check orphan[%d] = %#v, want %#v", i, check.Orphans[i], want)
		}
	}
	foundDiffs := map[string]string{}
	for _, target := range check.Targets {
		if !target.Orphaned {
			continue
		}
		for _, file := range target.Files {
			foundDiffs[file.Path] = file.Diff
		}
	}
	for _, path := range []string{"CLAUDE.md", ".claude/skills/review.md", ".claude/skills/testing.md"} {
		diff, ok := foundDiffs[path]
		if !ok || !strings.Contains(diff, "--- a/"+path) || !strings.Contains(diff, "+++ /dev/null") {
			t.Fatalf("removal diff for %s missing or malformed: %q", path, diff)
		}
	}
	for _, orphan := range check.Orphans {
		if orphan.Path == "AGENTS.md" || orphan.Path == ".claude/skills/unrecorded.md" || orphan.Path == ".gitattributes" {
			t.Fatalf("false orphan reported: %#v", orphan)
		}
	}

	// A removed file inside a still-enabled target is still normal drift.
	if err := os.Remove(filepath.Join(root, ".cursor", "rules", "testing.md")); err != nil {
		t.Fatal(err)
	}
	drift, err := service.New(root).Check(ctx, usecase.DiffOptions{})
	if err != nil {
		t.Fatalf("Check() after removing enabled-target file: %v", err)
	}
	if !drift.HasEnabledDifferences() {
		t.Fatalf("removed enabled-target file is no longer reported: %#v", drift.Targets)
	}
}
