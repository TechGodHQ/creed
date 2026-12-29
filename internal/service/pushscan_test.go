package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const pushScanTestManifest = `version: 1
source:
  type: local
  path: .creed
  remote: https://example.invalid/origin.git
targets:
  - name: codex
    enabled: true
    output_dir: .
`

type gitStub struct {
	logPath string
}

func installGitStub(t *testing.T) *gitStub {
	t.Helper()
	dir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "git.log")
	script := `#!/usr/bin/env bash
set -u
log="${GIT_STUB_LOG:-}"
if [ -n "$log" ]; then printf '%s\n' "$*" >> "$log"; fi
command="${1:-}"
if [ "$#" -gt 0 ]; then shift; fi
case "$command" in
  clone)
    dest="${2:-}"
    if [ -n "${GIT_STUB_CLONE_STARTED:-}" ]; then : > "$GIT_STUB_CLONE_STARTED"; fi
    if [ -n "${GIT_STUB_CLONE_MUTATE:-}" ]; then
      printf '%s\n' "${GIT_STUB_MUTATION_PAYLOAD:-benign}" > "${GIT_STUB_CLONE_MUTATE}/.creed/config/project.md"
      printf 'added later\n' > "${GIT_STUB_CLONE_MUTATE}/.creed/config/added.md"
      rm -f "${GIT_STUB_CLONE_MUTATE}/.creed/config/development.md"
      ln -sfn "${GIT_STUB_SENTINEL:-/nonexistent}" "${GIT_STUB_CLONE_MUTATE}/.creed/config/link"
      printf 'version: 1\nsource:\n  type: local\n  remote: https://example.invalid/mutated.git\n' > "${GIT_STUB_CLONE_MUTATE}/.creed/manifest.yaml"
    fi
    if [ -n "${GIT_STUB_CLONE_RELEASE:-}" ]; then
      while [ ! -e "$GIT_STUB_CLONE_RELEASE" ]; do sleep 0.01; done
    fi
    mkdir -p "$dest"
    if [ -n "${GIT_STUB_REMOTE_SEED:-}" ]; then cp -a "$GIT_STUB_REMOTE_SEED/." "$dest"/; else mkdir -p "$dest/.git"; fi
    ;;
  add)
    if [ -n "${GIT_STUB_STAGED:-}" ]; then rm -rf "$GIT_STUB_STAGED"; cp -a "${1:-.creed}" "$GIT_STUB_STAGED"; fi
    ;;
  diff)
    if [ -d .creed ] && [ -n "$(find .creed -type f -print -quit)" ]; then exit 1; fi
    exit 0
    ;;
  branch)
    printf 'main\n'
    ;;
  config)
    if [ "${1:-}" = "--get" ]; then
      case "${2:-}" in
        user.name) printf 'Push Scan Fixture\n' ;;
        user.email) printf 'push-scan-fixture@example.invalid\n' ;;
      esac
    fi
    ;;
  commit|push) ;;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatalf("write git stub: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_STUB_LOG", logPath)
	return &gitStub{logPath: logPath}
}

func (s *gitStub) lines(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(s.logPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("read git stub log: %v", err)
	}
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "\n")
}

func newPushScanProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeScanFile(t, root, ".creed/manifest.yaml", pushScanTestManifest, 0o644)
	writeScanFile(t, root, ".creed/config/project.md", "# Project\n\nOriginal captured context.\n", 0o600)
	writeScanFile(t, root, ".creed/config/development.md", "# Development\n\nOriginal instructions.\n", 0o640)
	if err := os.MkdirAll(filepath.Join(root, ".creed", "empty"), 0o755); err != nil {
		t.Fatalf("mkdir empty: %v", err)
	}
	return root
}

func TestPushScannedRefusesOnFindingsWithZeroGitCommands(t *testing.T) {
	stub := installGitStub(t)
	root := newPushScanProject(t)
	writeScanFile(t, root, ".creed/config/positive.txt",
		"API="+testAPIKey+"\n", 0o644)

	result, err := New(root).PushScanned(context.Background(), PushScanOptions{})
	if err != nil {
		t.Fatalf("PushScanned: %v", err)
	}
	if !result.Refused || result.Pushed {
		t.Fatalf("result = %+v, want refused without push", result)
	}
	if len(result.Findings) != 1 || result.Findings[0].RuleID != RuleAPIKeyShape {
		t.Fatalf("findings = %+v, want one api_key_shape hit", result.Findings)
	}
	if lines := stub.lines(t); len(lines) != 0 {
		t.Fatalf("git commands = %v, want zero", lines)
	}
}

func TestPushScannedCleanPublishesSealedCapture(t *testing.T) {
	stub := installGitStub(t)
	root := newPushScanProject(t)
	binary := "prefix\x00\x01\x02suffix\n"
	writeScanFile(t, root, ".creed/config/blob.bin", binary, 0o600)
	staged := filepath.Join(t.TempDir(), "staged")
	t.Setenv("GIT_STUB_STAGED", staged)

	result, err := New(root).PushScanned(context.Background(), PushScanOptions{})
	if err != nil {
		t.Fatalf("PushScanned: %v", err)
	}
	if !result.Pushed || result.Refused || len(result.Findings) != 0 {
		t.Fatalf("result = %+v, want clean pushed result", result)
	}
	lines := stub.lines(t)
	cloneLine := ""
	for _, line := range lines {
		if strings.HasPrefix(line, "clone ") {
			cloneLine = line
			break
		}
	}
	if !strings.HasPrefix(cloneLine, "clone https://example.invalid/origin.git ") {
		t.Fatalf("git commands = %v, want frozen manifest remote clone first", lines)
	}
	cloneCount := 0
	for _, line := range lines {
		if strings.HasPrefix(line, "clone ") {
			cloneCount++
		}
	}
	if cloneCount != 1 {
		t.Fatalf("clone count = %d, want exactly one shared helper delegation: %v", cloneCount, lines)
	}
	for _, want := range []string{"add .creed", "diff --cached --quiet", "commit -m sync creed source", "branch --show-current", "push origin HEAD:main"} {
		found := false
		for _, line := range lines {
			if strings.Contains(line, want) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing %q in git commands %v", want, lines)
		}
	}
	assertStagedFile(t, staged, "config/project.md", "# Project\n\nOriginal captured context.\n", 0o600)
	assertStagedFile(t, staged, "config/development.md", "# Development\n\nOriginal instructions.\n", 0o640)
	assertStagedFile(t, staged, "config/blob.bin", binary, 0o600)
	info, err := os.Stat(filepath.Join(staged, "empty"))
	if err != nil || !info.IsDir() {
		t.Fatalf("staged empty directory missing: %v", err)
	}
}

func TestPushScannedCloneSeamMutationsAreExcludedFromPublication(t *testing.T) {
	stub := installGitStub(t)
	root := newPushScanProject(t)
	staged := filepath.Join(t.TempDir(), "staged")
	sentinelDir := t.TempDir()
	sentinel := filepath.Join(sentinelDir, "sentinel.txt")
	if err := os.WriteFile(sentinel, []byte("SENTINEL_MUST_NOT_BE_PUBLISHED\n"), 0o644); err != nil {
		t.Fatalf("write sentinel: %v", err)
	}
	t.Setenv("GIT_STUB_STAGED", staged)
	t.Setenv("GIT_STUB_CLONE_MUTATE", root)
	t.Setenv("GIT_STUB_SENTINEL", sentinel)
	t.Setenv("GIT_STUB_MUTATION_PAYLOAD", "sk"+"-"+"CREED_INVALID_SYNTHETIC_0009")
	originalManifest := pushScanTestManifest

	result, err := New(root).PushScanned(context.Background(), PushScanOptions{})
	if err != nil {
		t.Fatalf("PushScanned: %v", err)
	}
	if !result.Pushed || result.Refused {
		t.Fatalf("result = %+v, want clean pushed result", result)
	}
	lines := stub.lines(t)
	cloneLine := ""
	for _, line := range lines {
		if strings.HasPrefix(line, "clone ") {
			cloneLine = line
			break
		}
	}
	if !strings.HasPrefix(cloneLine, "clone https://example.invalid/origin.git ") {
		t.Fatalf("effective remote changed after capture: %v", lines)
	}
	assertStagedFile(t, staged, "config/project.md", "# Project\n\nOriginal captured context.\n", 0o600)
	assertStagedFile(t, staged, "config/development.md", "# Development\n\nOriginal instructions.\n", 0o640)
	assertStagedFile(t, staged, "manifest.yaml", originalManifest, 0o644)
	if _, err := os.Stat(filepath.Join(staged, "config", "added.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("later-added file was published: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(staged, "config", "link")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("later symlink was published: %v", err)
	}
	if err := filepath.Walk(staged, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), "SENTINEL_MUST_NOT_BE_PUBLISHED") {
			t.Fatalf("sentinel bytes were published at %s", path)
		}
		return nil
	}); err != nil {
		t.Fatalf("walk staged: %v", err)
	}
}

func TestPushScannedRejectsLayeredSourcesBeforeGit(t *testing.T) {
	stub := installGitStub(t)
	root := t.TempDir()
	manifest := `version: 1
source:
  type: layered
  path: .creed
  remote: https://example.invalid/origin.git
  layers:
    - name: org
      type: git
      remote: https://example.invalid/org.git
      ref: deadbeef
`
	writeScanFile(t, root, ".creed/manifest.yaml", manifest, 0o644)
	if _, err := New(root).PushScanned(context.Background(), PushScanOptions{}); err == nil || !strings.Contains(err.Error(), "layered") {
		t.Fatalf("PushScanned error = %v, want layered rejection", err)
	}
	if lines := stub.lines(t); len(lines) != 0 {
		t.Fatalf("git commands = %v, want zero", lines)
	}
}

func TestPushScannedRejectsUnsafeCaptureBeforeGit(t *testing.T) {
	stub := installGitStub(t)
	root := newPushScanProject(t)
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("outside\n"), 0o644); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(root, ".creed", "config", "link.txt")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := New(root).PushScanned(context.Background(), PushScanOptions{}); err == nil {
		t.Fatal("PushScanned accepted a symlinked source")
	}
	if lines := stub.lines(t); len(lines) != 0 {
		t.Fatalf("git commands = %v, want zero", lines)
	}
}

func TestPushScannedRequiresRemoteBeforeGit(t *testing.T) {
	stub := installGitStub(t)
	root := t.TempDir()
	manifest := `version: 1
source:
  type: local
  path: .creed
`
	writeScanFile(t, root, ".creed/manifest.yaml", manifest, 0o644)
	if _, err := New(root).PushScanned(context.Background(), PushScanOptions{}); err == nil || !strings.Contains(err.Error(), "remote URL is required") {
		t.Fatalf("PushScanned error = %v, want remote requirement", err)
	}
	if lines := stub.lines(t); len(lines) != 0 {
		t.Fatalf("git commands = %v, want zero", lines)
	}
}

func TestPushScannedCancelledBeforeCapture(t *testing.T) {
	stub := installGitStub(t)
	root := newPushScanProject(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := New(root).PushScanned(ctx, PushScanOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("PushScanned error = %v, want context.Canceled", err)
	}
	if lines := stub.lines(t); len(lines) != 0 {
		t.Fatalf("git commands = %v, want zero", lines)
	}
}

func TestPushScannedCancelledDuringCloneStopsBeforeAdd(t *testing.T) {
	stub := installGitStub(t)
	root := newPushScanProject(t)
	started := filepath.Join(t.TempDir(), "clone-started")
	release := filepath.Join(t.TempDir(), "clone-release")
	t.Setenv("GIT_STUB_CLONE_STARTED", started)
	t.Setenv("GIT_STUB_CLONE_RELEASE", release)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := New(root).PushScanned(ctx, PushScanOptions{})
		done <- err
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("git clone hook did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := os.WriteFile(release, []byte("release\n"), 0o644); err != nil {
		t.Fatalf("release clone stub: %v", err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("PushScanned succeeded after cancellation during clone")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("PushScanned did not return after cancellation")
	}
	for _, line := range stub.lines(t) {
		for _, forbidden := range []string{"add ", "diff ", "commit ", "push "} {
			if strings.HasPrefix(line, forbidden) {
				t.Fatalf("git command after cancellation: %v", stub.lines(t))
			}
		}
	}
}

// countingContext cancels at a deterministic Err() call number. It is used to
// target the pre-delegation cancellation check after capture and scan without
// adding any production test hook.
type countingContext struct {
	context.Context
	calls     int32
	cancelAt  int32
	done      chan struct{}
	cancelOne sync.Once
}

func (c *countingContext) Err() error {
	if atomic.AddInt32(&c.calls, 1) == c.cancelAt {
		c.cancelOne.Do(func() { close(c.done) })
	}
	select {
	case <-c.done:
		return context.Canceled
	default:
		return nil
	}
}

func (c *countingContext) Done() <-chan struct{} { return c.done }

func TestPushScannedCancelledAfterScanBeforeHelper(t *testing.T) {
	stub := installGitStub(t)
	root := newPushScanProject(t)

	baseline := &countingContext{Context: context.Background(), done: make(chan struct{})}
	if _, err := New(root).Scan(baseline, ScanOptions{}); err != nil {
		t.Fatalf("baseline Scan: %v", err)
	}
	if baseline.calls == 0 {
		t.Fatal("baseline run made no cancellation checks")
	}

	// PushScanned repeats the scan checks, adds one post-scan check, and then
	// the shared helper's entry check. Canceling exactly at the helper entry
	// proves scan completed while no git command may run.
	targeted := &countingContext{
		Context:  context.Background(),
		cancelAt: baseline.calls + 2,
		done:     make(chan struct{}),
	}
	if _, err := New(root).PushScanned(targeted, PushScanOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("PushScanned error = %v, want context.Canceled", err)
	}
	if lines := stub.lines(t); len(lines) != 0 {
		t.Fatalf("git commands after post-scan cancellation = %v, want zero", lines)
	}
}

func TestPushScannedIncludeOutputsRefusesWithoutPublishingOutputs(t *testing.T) {
	stub := installGitStub(t)
	root := newPushScanProject(t)
	writeScanFile(t, root, "AGENTS.md", testAPIKey+"\n", 0o644)

	result, err := New(root).PushScanned(context.Background(), PushScanOptions{IncludeOutputs: true})
	if err != nil {
		t.Fatalf("PushScanned: %v", err)
	}
	if !result.Refused || result.Pushed || len(result.Findings) != 1 || result.Findings[0].Path != "AGENTS.md" {
		t.Fatalf("result = %+v, want output-driven refusal", result)
	}
	if lines := stub.lines(t); len(lines) != 0 {
		t.Fatalf("git commands = %v, want zero", lines)
	}
}

func TestLegacyPushRemainsNoScan(t *testing.T) {
	stub := installGitStub(t)
	root := newPushScanProject(t)
	writeScanFile(t, root, ".creed/config/positive.txt", testAPIKey+"\n", 0o644)
	staged := filepath.Join(t.TempDir(), "staged")
	t.Setenv("GIT_STUB_STAGED", staged)

	if err := New(root).Push(context.Background(), ""); err != nil {
		t.Fatalf("legacy Push: %v", err)
	}
	assertStagedFile(t, staged, "config/positive.txt", testAPIKey+"\n", 0o644)
	delegated := false
	for _, line := range stub.lines(t) {
		if strings.HasPrefix(line, "clone ") {
			delegated = true
			break
		}
	}
	if !delegated {
		t.Fatalf("legacy Push did not delegate: %v", stub.lines(t))
	}
}

func TestCaptureMaterializeCancellationWritesNothing(t *testing.T) {
	root := newPushScanProject(t)
	capture, err := captureLocalSource(context.Background(), root)
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	defer capture.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dest := t.TempDir()
	if err := capture.materialize(ctx, dest); !errors.Is(err, context.Canceled) {
		t.Fatalf("materialize error = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(filepath.Join(dest, ".creed")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled materialization wrote .creed: %v", err)
	}
}

func assertStagedFile(t *testing.T, staged, rel, want string, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(staged, filepath.FromSlash(rel))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read staged %s: %v", rel, err)
	}
	if string(data) != want {
		t.Fatalf("staged %s bytes = %q, want %q", rel, data, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat staged %s: %v", rel, err)
	}
	if info.Mode().Perm() != mode {
		t.Fatalf("staged %s mode = %o, want %o", rel, info.Mode().Perm(), mode)
	}
}
