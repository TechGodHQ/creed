package usecase

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/techgodhq/creed/internal/adapters/localfs"
	"github.com/techgodhq/creed/internal/domain"
)

func TestUnifiedFileDiffIsApplicableForSeparatedEditsAndEOFNewline(t *testing.T) {
	separated := unifiedFileDiff("example.txt", []byte("one\ntwo\nthree\n"), []byte("ONE\ntwo\nTHREE\n"), true, true)
	if !strings.Contains(separated, " two\n") || !strings.Contains(separated, "@@ -1,3 +1,3 @@") {
		t.Fatalf("separated diff lacks required context or ranges: %q", separated)
	}
	noNewline := unifiedFileDiff("example.txt", []byte("one\n"), []byte("one"), true, true)
	if !strings.Contains(noNewline, "\\ No newline at end of file\n") || !strings.Contains(noNewline, "-one\n") || !strings.Contains(noNewline, "+one\n") {
		t.Fatalf("EOF newline change is not represented: %q", noNewline)
	}
}

func TestEmptyFileDiffIsApplicable(t *testing.T) {
	for _, test := range []struct {
		name    string
		content string
		setup   func(t *testing.T, root string)
	}{
		{name: "create", content: emptyFileDiff("empty.txt", false)},
		{name: "delete", content: emptyFileDiff("empty.txt", true), setup: func(t *testing.T, root string) {
			if err := os.WriteFile(filepath.Join(root, "empty.txt"), nil, 0644); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			if test.setup != nil {
				test.setup(t, root)
			}
			patch := filepath.Join(root, "change.patch")
			if err := os.WriteFile(patch, []byte(test.content), 0644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("patch", "--dry-run", "-p1", "-i", patch)
			cmd.Dir = root
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("patch rejected empty-file diff: %v\n%s", err, output)
			}
		})
	}
}

func TestDiffReportsOrphanedDisabledTargetOutputsAndKeepsSharedPaths(t *testing.T) {
	root := t.TempDir()
	source := newTestSource()
	source.manifest.Targets = []domain.TargetConfig{
		{Name: "claude", Enabled: true},
		{Name: "agents", Enabled: true},
		{Name: "gemini", Enabled: true},
		{Name: "codex", Enabled: true},
	}
	engine := NewSyncEngine(source, localfs.NewEmitter(root))
	first, err := engine.Sync(context.Background(), SyncOptions{})
	if err != nil || first.HasErrors() {
		t.Fatalf("fixture sync: result=%#v err=%v", first, err)
	}
	// An unrelated neighbor Creed never recorded is not adopted as an orphan.
	if err := os.MkdirAll(filepath.Join(root, ".gemini", "skills"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".gemini", "skills", "manual.md"), []byte("# user file\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// A recorded path that no longer exists is not reported as an orphan.
	ownershipPath := filepath.Join(root, ".creed", ".outputs", "gemini.json")
	data, err := os.ReadFile(ownershipPath)
	if err != nil {
		t.Fatal(err)
	}
	var recorded []string
	if err := json.Unmarshal(data, &recorded); err != nil {
		t.Fatal(err)
	}
	recorded = append(recorded, "GEMINI-gone.md")
	sort.Strings(recorded)
	data, err = json.Marshal(recorded)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ownershipPath, data, 0644); err != nil {
		t.Fatal(err)
	}
	// gemini and codex are disabled; codex's AGENTS.md stays desired by agents.
	source.manifest.Targets[2].Enabled = false
	source.manifest.Targets[3].Enabled = false

	diff, err := engine.Diff(context.Background(), DiffOptions{})
	if err != nil {
		t.Fatalf("Diff() error = %v", err)
	}
	if diff.HasEnabledDifferences() {
		t.Fatalf("enabled-target drift appeared: %#v", diff.Targets)
	}
	if !diff.HasDifferences() {
		t.Fatal("Diff() did not report the disabled target's retained outputs")
	}
	want := []OrphanedOutput{
		{Target: "gemini", Path: ".gemini/code-review.md"},
		{Target: "gemini", Path: ".gemini/refactor.md"},
		{Target: "gemini", Path: ".gemini/testing.md"},
		{Target: "gemini", Path: "GEMINI.md"},
	}
	if len(diff.Orphans) != len(want) {
		t.Fatalf("orphans = %#v, want %#v", diff.Orphans, want)
	}
	for i := range want {
		if diff.Orphans[i] != want[i] {
			t.Fatalf("orphan[%d] = %#v, want %#v", i, diff.Orphans[i], want[i])
		}
	}
	var orphanTarget *TargetDiff
	for i := range diff.Targets {
		if diff.Targets[i].Orphaned {
			orphanTarget = &diff.Targets[i]
		}
	}
	if orphanTarget == nil || orphanTarget.Target != "gemini" || len(orphanTarget.Files) != len(want) {
		t.Fatalf("orphan target diff = %#v", orphanTarget)
	}
	for _, file := range orphanTarget.Files {
		if !strings.Contains(file.Diff, "+++ /dev/null") {
			t.Fatalf("orphan diff for %q is not a removal: %q", file.Path, file.Diff)
		}
	}
	for _, orphan := range diff.Orphans {
		if orphan.Path == "AGENTS.md" || orphan.Path == ".gemini/skills/manual.md" || orphan.Path == "GEMINI-gone.md" {
			t.Fatalf("false orphan reported: %#v", orphan)
		}
	}
}
