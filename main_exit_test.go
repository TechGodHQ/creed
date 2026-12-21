package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// TestCLIProcessExitContract locks the documented process-exit contract of the
// real CLI binary: Check is 0 for synchronized output, 1 for drift (modified or
// removed output), and 2 for fatal setup errors, while Diff is a preview that
// reports the same stable diff at exit 0. Every case also proves Check and Diff
// are non-mutating: fixture bytes, path existence and Creed ownership metadata
// are snapshotted immediately before and after each command.
func TestCLIProcessExitContract(t *testing.T) {
	bin := buildTestCLI(t)

	t.Run("check_synced_output_exits_zero", func(t *testing.T) {
		fixture := newCLIFixture(t, bin)
		if result := fixture.run(t, "sync", "--target", "claude"); result.exitCode != 0 {
			t.Fatalf("sync exit = %d, want 0; stdout:\n%s\nstderr:\n%s", result.exitCode, result.stdout, result.stderr)
		}
		before := snapshotTree(t, fixture.root)
		result := fixture.run(t, "check", "--target", "claude")
		if result.exitCode != 0 {
			t.Fatalf("check on synchronized output exit = %d, want 0; stdout:\n%s\nstderr:\n%s", result.exitCode, result.stdout, result.stderr)
		}
		if result.stdout != "" || result.stderr != "" {
			t.Fatalf("check on synchronized output should be quiet, stdout = %q stderr = %q", result.stdout, result.stderr)
		}
		assertTreeUnchanged(t, before, snapshotTree(t, fixture.root))
	})

	t.Run("check_modified_output_exits_one_without_mutation", func(t *testing.T) {
		fixture := newCLIFixture(t, bin)
		if result := fixture.run(t, "sync", "--target", "claude"); result.exitCode != 0 {
			t.Fatalf("sync exit = %d, want 0; stdout:\n%s\nstderr:\n%s", result.exitCode, result.stdout, result.stderr)
		}
		outputPath := filepath.Join(fixture.root, "CLAUDE.md")
		if err := os.WriteFile(outputPath, []byte("drift\n"), 0o644); err != nil {
			t.Fatalf("write drifted output: %v", err)
		}
		before := snapshotTree(t, fixture.root)

		check := fixture.run(t, "check", "--target", "claude")
		if check.exitCode != 1 {
			t.Fatalf("check on modified output exit = %d, want 1; stdout:\n%s\nstderr:\n%s", check.exitCode, check.stdout, check.stderr)
		}
		assertUsefulDiff(t, check.stdout, "CLAUDE.md")
		if !strings.Contains(check.stdout, "+# Project") {
			t.Fatalf("check diff should show the rendered output as added; stdout:\n%s", check.stdout)
		}
		assertTreeUnchanged(t, before, snapshotTree(t, fixture.root))

		preview := fixture.run(t, "diff", "--target", "claude")
		if preview.exitCode != 0 {
			t.Fatalf("diff preview on modified output exit = %d, want 0; stdout:\n%s\nstderr:\n%s", preview.exitCode, preview.stdout, preview.stderr)
		}
		if preview.stdout != check.stdout {
			t.Fatalf("diff preview must print the same stable diff as check;\ncheck:\n%s\ndiff:\n%s", check.stdout, preview.stdout)
		}
		assertTreeUnchanged(t, before, snapshotTree(t, fixture.root))
	})

	t.Run("check_removed_output_exits_one_without_mutation", func(t *testing.T) {
		fixture := newCLIFixture(t, bin)
		if result := fixture.run(t, "sync", "--target", "claude"); result.exitCode != 0 {
			t.Fatalf("sync exit = %d, want 0; stdout:\n%s\nstderr:\n%s", result.exitCode, result.stdout, result.stderr)
		}
		if err := os.Remove(filepath.Join(fixture.root, "CLAUDE.md")); err != nil {
			t.Fatalf("remove expected output: %v", err)
		}
		before := snapshotTree(t, fixture.root)

		check := fixture.run(t, "check", "--target", "claude")
		if check.exitCode != 1 {
			t.Fatalf("check on removed output exit = %d, want 1; stdout:\n%s\nstderr:\n%s", check.exitCode, check.stdout, check.stderr)
		}
		if !strings.Contains(check.stdout, "--- /dev/null") || !strings.Contains(check.stdout, "+++ b/CLAUDE.md") {
			t.Fatalf("check diff on removed output should show a creation diff; stdout:\n%s", check.stdout)
		}
		assertTreeUnchanged(t, before, snapshotTree(t, fixture.root))

		preview := fixture.run(t, "diff", "--target", "claude")
		if preview.exitCode != 0 {
			t.Fatalf("diff preview on removed output exit = %d, want 0; stdout:\n%s\nstderr:\n%s", preview.exitCode, preview.stdout, preview.stderr)
		}
		if preview.stdout != check.stdout {
			t.Fatalf("diff preview must print the same stable diff as check;\ncheck:\n%s\ndiff:\n%s", check.stdout, preview.stdout)
		}
		assertTreeUnchanged(t, before, snapshotTree(t, fixture.root))
	})

	t.Run("check_missing_manifest_exits_two_without_mutation", func(t *testing.T) {
		fixture := newCLIFixture(t, bin)
		fixture.removeManifest(t)
		before := snapshotTree(t, fixture.root)

		result := fixture.run(t, "check")
		if result.exitCode != 2 {
			t.Fatalf("check with missing manifest exit = %d, want 2; stdout:\n%s\nstderr:\n%s", result.exitCode, result.stdout, result.stderr)
		}
		if result.stdout != "" {
			t.Fatalf("fatal check should not print stdout; got %q", result.stdout)
		}
		if !strings.Contains(result.stderr, "creed:") || !strings.Contains(strings.ToLower(result.stderr), "manifest") {
			t.Fatalf("fatal check should print a manifest diagnostic to stderr; got %q", result.stderr)
		}
		assertTreeUnchanged(t, before, snapshotTree(t, fixture.root))
	})

	t.Run("check_malformed_manifest_exits_two_without_mutation", func(t *testing.T) {
		fixture := newCLIFixture(t, bin)
		fixture.writeManifest(t, "not: [valid: yaml\n")
		before := snapshotTree(t, fixture.root)

		result := fixture.run(t, "check")
		if result.exitCode != 2 {
			t.Fatalf("check with malformed manifest exit = %d, want 2; stdout:\n%s\nstderr:\n%s", result.exitCode, result.stdout, result.stderr)
		}
		if result.stdout != "" {
			t.Fatalf("fatal check should not print stdout; got %q", result.stdout)
		}
		if !strings.Contains(result.stderr, "creed:") || !strings.Contains(strings.ToLower(result.stderr), "manifest") {
			t.Fatalf("fatal check should print a manifest diagnostic to stderr; got %q", result.stderr)
		}
		assertTreeUnchanged(t, before, snapshotTree(t, fixture.root))
	})
}

// assertUsefulDiff requires a real unified diff over wantPath, not merely a
// nonzero process exit.
func assertUsefulDiff(t *testing.T, stdout, wantPath string) {
	t.Helper()
	if stdout == "" {
		t.Fatalf("expected a printed unified diff for %s; stdout is empty", wantPath)
	}
	for _, marker := range []string{"--- a/" + wantPath, "+++ b/" + wantPath, "@@"} {
		if !strings.Contains(stdout, marker) {
			t.Fatalf("diff for %s missing %q; stdout:\n%s", wantPath, marker, stdout)
		}
	}
}

type cliFixture struct {
	t    *testing.T
	bin  string
	root string
	home string
}

// newCLIFixture writes an isolated synthetic local project and a fixture HOME.
// No remote sources, real user HOME, production configuration or credentials are
// involved.
func newCLIFixture(t *testing.T, bin string) *cliFixture {
	t.Helper()
	fixture := &cliFixture{t: t, bin: bin, root: t.TempDir(), home: t.TempDir()}
	for _, dir := range []string{
		filepath.Join(fixture.home, "tmp"),
		filepath.Join(fixture.root, ".creed", "config"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("create fixture dir %s: %v", dir, err)
		}
	}
	fixture.writeManifest(t, `version: 1
source:
  type: local
  path: .creed
targets:
  - name: claude
    enabled: true
    output_dir: .
config:
  - name: project
    path: config/project.md
`)
	if err := os.WriteFile(filepath.Join(fixture.root, ".creed", "config", "project.md"), []byte("# Project\n"), 0o644); err != nil {
		t.Fatalf("write fixture config: %v", err)
	}
	return fixture
}

func (f *cliFixture) manifestPath() string {
	return filepath.Join(f.root, ".creed", "manifest.yaml")
}

func (f *cliFixture) writeManifest(t *testing.T, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(f.manifestPath()), 0o755); err != nil {
		t.Fatalf("create manifest dir: %v", err)
	}
	if err := os.WriteFile(f.manifestPath(), []byte(contents), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
}

func (f *cliFixture) removeManifest(t *testing.T) {
	t.Helper()
	if err := os.Remove(f.manifestPath()); err != nil {
		t.Fatalf("remove manifest: %v", err)
	}
	if err := os.Remove(filepath.Join(f.root, ".creed", "config", "project.md")); err != nil {
		t.Fatalf("remove fixture config: %v", err)
	}
}

type cliResult struct {
	stdout   string
	stderr   string
	exitCode int
}

// run executes the built CLI with an isolated HOME and project directory.
func (f *cliFixture) run(t *testing.T, args ...string) cliResult {
	t.Helper()
	cmd := exec.Command(f.bin, args...)
	cmd.Dir = f.root
	cmd.Env = []string{
		"HOME=" + f.home,
		"XDG_CONFIG_HOME=" + filepath.Join(f.home, ".config"),
		"XDG_CACHE_HOME=" + filepath.Join(f.home, ".cache"),
		"TMPDIR=" + filepath.Join(f.home, "tmp"),
		"PATH=" + os.Getenv("PATH"),
		"NO_COLOR=1",
	}
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	result := cliResult{stdout: stdout.String(), stderr: stderr.String()}
	if runErr == nil {
		return result
	}
	var exitErr *exec.ExitError
	if !errors.As(runErr, &exitErr) {
		t.Fatalf("run creed %v: %v", args, runErr)
	}
	result.exitCode = exitErr.ExitCode()
	return result
}

// buildTestCLI builds the real CLI once into a test-owned temporary directory.
func buildTestCLI(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "creed")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	cmd.Env = os.Environ()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build creed CLI: %v\n%s", err, out)
	}
	return bin
}

// snapshotTree records relative path existence, mode, and file content hashes.
func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	snapshot := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == root {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		switch mode := info.Mode(); {
		case mode&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			snapshot[rel] = "symlink:" + target
		case mode.IsDir():
			snapshot[rel+"/"] = fmt.Sprintf("dir:%o", mode.Perm())
		case mode.IsRegular():
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(data)
			snapshot[rel] = fmt.Sprintf("file:%o:%d:%s", mode.Perm(), len(data), hex.EncodeToString(sum[:]))
		default:
			snapshot[rel] = "other:" + mode.String()
		}
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot fixture tree %s: %v", root, err)
	}
	return snapshot
}

func assertTreeUnchanged(t *testing.T, before, after map[string]string) {
	t.Helper()
	if reflect.DeepEqual(before, after) {
		return
	}
	var missing, added, changed []string
	for path, want := range before {
		got, ok := after[path]
		if !ok {
			missing = append(missing, path)
			continue
		}
		if got != want {
			changed = append(changed, path)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			added = append(added, path)
		}
	}
	sort.Strings(missing)
	sort.Strings(added)
	sort.Strings(changed)
	t.Fatalf("fixture tree changed across a non-mutating command: missing=%v added=%v changed=%v", missing, added, changed)
}
