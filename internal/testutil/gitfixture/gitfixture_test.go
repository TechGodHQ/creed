package gitfixture_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/techgodhq/creed/internal/testutil/gitfixture"
)

func TestRunIgnoresConfiguredHookPath(t *testing.T) {
	root := t.TempDir()
	gitfixture.Init(t, root)
	gitfixture.Run(t, root, "config", "user.name", "Fixture")
	gitfixture.Run(t, root, "config", "user.email", "fixture@example.invalid")

	sentinel, marker := gitfixture.SentinelHooks(t)
	gitfixture.Run(t, root, "config", "core.hooksPath", sentinel)

	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("content"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitfixture.Run(t, root, "add", ".")
	gitfixture.Run(t, root, "commit", "-m", "fixture commit")

	if _, err := os.Stat(marker); err == nil {
		t.Fatal("fixture commit executed the repository's configured sentinel hook")
	}
}

func TestCommandsIgnoreAmbientGitState(t *testing.T) {
	parent := t.TempDir()
	gitfixture.Init(t, parent)
	gitfixture.Run(t, parent, "config", "user.name", "Parent")
	gitfixture.Run(t, parent, "config", "user.email", "parent@example.invalid")
	if err := os.WriteFile(filepath.Join(parent, "parent.txt"), []byte("parent"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitfixture.Run(t, parent, "add", ".")
	gitfixture.Run(t, parent, "commit", "-m", "parent commit")
	parentHead := strings.TrimSpace(string(gitfixture.Run(t, parent, "rev-parse", "HEAD")))

	sentinel, marker := gitfixture.SentinelHooks(t)
	t.Setenv("GIT_DIR", filepath.Join(parent, ".git"))
	t.Setenv("GIT_WORK_TREE", parent)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(parent, ".git", "index"))
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.hooksPath")
	t.Setenv("GIT_CONFIG_VALUE_0", sentinel)

	root := t.TempDir()
	gitfixture.Init(t, root)
	gitfixture.Run(t, root, "config", "user.name", "Fixture")
	gitfixture.Run(t, root, "config", "user.email", "fixture@example.invalid")
	if err := os.WriteFile(filepath.Join(root, "fixture.txt"), []byte("fixture"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitfixture.Run(t, root, "add", ".")
	gitfixture.Run(t, root, "commit", "-m", "fixture commit")

	if _, err := os.Stat(marker); err == nil {
		t.Fatal("fixture commit executed the ambient sentinel hook")
	}
	if got := strings.TrimSpace(string(gitfixture.Run(t, root, "log", "--format=%s"))); got != "fixture commit" {
		t.Fatalf("fixture log = %q, want fixture commit", got)
	}
	if got := strings.TrimSpace(string(gitfixture.Run(t, parent, "rev-parse", "HEAD"))); got != parentHead {
		t.Fatalf("parent HEAD = %s, want %s (fixture commands wrote to the parent repository)", got, parentHead)
	}
	if got := strings.TrimSpace(string(gitfixture.Run(t, parent, "status", "--porcelain"))); got != "" {
		t.Fatalf("parent worktree dirty after fixture commands: %q", got)
	}
}

func TestBareRepositoryCommandsIgnoreAmbientGitState(t *testing.T) {
	parent := t.TempDir()
	gitfixture.Init(t, parent)
	gitfixture.Run(t, parent, "config", "user.name", "Parent")
	gitfixture.Run(t, parent, "config", "user.email", "parent@example.invalid")
	if err := os.WriteFile(filepath.Join(parent, "parent.txt"), []byte("parent"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitfixture.Run(t, parent, "add", ".")
	gitfixture.Run(t, parent, "commit", "-m", "parent commit")

	t.Setenv("GIT_DIR", filepath.Join(parent, ".git"))
	t.Setenv("GIT_WORK_TREE", parent)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(parent, ".git", "index"))

	bare := filepath.Join(t.TempDir(), "remote.git")
	gitfixture.InitBare(t, bare)

	work := t.TempDir()
	gitfixture.Init(t, work)
	gitfixture.Run(t, work, "config", "user.name", "Fixture")
	gitfixture.Run(t, work, "config", "user.email", "fixture@example.invalid")
	if err := os.WriteFile(filepath.Join(work, "fixture.txt"), []byte("fixture"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitfixture.Run(t, work, "add", ".")
	gitfixture.Run(t, work, "commit", "-m", "fixture commit")
	gitfixture.Run(t, work, "remote", "add", "origin", bare)
	gitfixture.Run(t, work, "push", "origin", "HEAD")

	if got := strings.TrimSpace(string(gitfixture.RunBare(t, bare, "rev-parse", "HEAD"))); got == "" {
		t.Fatal("bare repository has no HEAD after fixture push")
	}
	if got := strings.TrimSpace(string(gitfixture.Run(t, parent, "status", "--porcelain"))); got != "" {
		t.Fatalf("parent worktree dirty after bare fixture operations: %q", got)
	}
}
