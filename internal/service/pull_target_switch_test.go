package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/techgodhq/creed/internal/usecase"
)

func TestPullRefusesModifiedFileAcrossInheritedTargetSwitch(t *testing.T) {
	manifestA := `version: 1
source:
  type: local
  path: .creed
targets:
  - name: codex
    enabled: true
    output_dir: .
config:
  - name: org
    path: config/org.md
`
	manifestB := `version: 1
source:
  type: local
  path: .creed
targets:
  - name: agents
    enabled: true
    output_dir: .
config:
  - name: org
    path: config/org.md
`
	remoteA := newLayeredRemote(t, manifestA, map[string]string{
		".creed/config/org.md": "# Org A rules\n",
	})
	remoteB := newLayeredRemote(t, manifestB, map[string]string{
		".creed/config/org.md": "# Org B rules\n",
	})
	root := newLayeredConsumer(t, remoteA, `config:
  - name: repo
    path: config/repo.md
`, map[string]string{
		".creed/config/repo.md": "# Repo rules\n",
	})
	svc := New(root, WithCacheDir(filepath.Join(t.TempDir(), "cache")))
	ctx := context.Background()

	result, err := svc.Sync(ctx, usecase.SyncOptions{Target: "codex"})
	if err != nil {
		t.Fatalf("initial sync: %v", err)
	}
	if result.HasErrors() {
		t.Fatalf("initial sync target errors: %#v", result.Targets)
	}

	outputPath := filepath.Join(root, "AGENTS.md")
	if got := mustRead(t, outputPath); !strings.Contains(got, "# Org A rules") {
		t.Fatalf("initial output = %q, want codex output from org layer A", got)
	}
	if err := os.WriteFile(outputPath, []byte("# User notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	manifestPath := filepath.Join(root, ".creed", "manifest.yaml")
	beforeManifest := mustRead(t, manifestPath)
	if _, err := svc.Pull(ctx, usecase.PullOptions{RemoteURL: remoteB}); err == nil || !strings.Contains(err.Error(), "AGENTS.md") {
		t.Fatalf("pull error = %v, want AGENTS.md conflict across codex-to-agents target switch", err)
	}
	if got := mustRead(t, outputPath); got != "# User notes\n" {
		t.Fatalf("refused pull overwrote user notes: %q", got)
	}
	if got := mustRead(t, manifestPath); got != beforeManifest {
		t.Fatalf("refused pull changed manifest: got %q, want %q", got, beforeManifest)
	}
}
