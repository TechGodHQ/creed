// Package gitfixture provides hermetic git commands for tests.
//
// Test fixtures must not inherit ambient git state: variables such as GIT_DIR,
// GIT_WORK_TREE, GIT_INDEX_FILE or GIT_CONFIG_PARAMETERS may point at the
// repository running the tests, and core.hooksPath may resolve to hooks that
// belong to a parent repository. Every command built here gets an explicit
// repository environment pinned to the fixture directory, an empty hooks path,
// and no ambient git configuration, so fixture git operations cannot escape
// their temporary directory or run a parent repository's hooks.
package gitfixture

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Run executes git with args in the non-bare repository rooted at root and
// returns the combined output. The command runs with GIT_DIR, GIT_WORK_TREE
// and GIT_INDEX_FILE pinned to root, inherited GIT_* variables removed, and
// core.hooksPath forced empty. It fails the test when git exits non-zero.
func Run(t testing.TB, root string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command("git", append(gitOverrides(), args...)...)
	cmd.Dir = root
	cmd.Env = repositoryEnv(root)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, output)
	}
	return output
}

// RunBare executes git with args against the bare repository at dir and
// returns the combined output. It fails the test when git exits non-zero.
func RunBare(t testing.TB, dir string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command("git", append(gitOverrides(), args...)...)
	cmd.Dir = filepath.Dir(dir)
	cmd.Env = bareEnv(dir)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s (bare %s): %v\n%s", strings.Join(args, " "), dir, err, output)
	}
	return output
}

// Init initializes a non-bare repository rooted at root, which must already
// exist. The default branch is main.
func Init(t testing.TB, root string) {
	t.Helper()
	cmd := exec.Command("git", append(gitOverrides(), "init", "-b", "main")...)
	cmd.Dir = root
	cmd.Env = repositoryEnv(root)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git init in %s: %v\n%s", root, err, output)
	}
}

// InitBare initializes a bare repository at dir, creating the directory when
// it does not exist.
func InitBare(t testing.TB, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create bare repository directory %s: %v", dir, err)
	}
	cmd := exec.Command("git", append(gitOverrides(), "init", "--bare", "-b", "main")...)
	cmd.Dir = dir
	cmd.Env = bareEnv(dir)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git init --bare in %s: %v\n%s", dir, err, output)
	}
}

// Clone clones remote into dest. dest may be an existing empty directory or a
// path that does not exist yet.
func Clone(t testing.TB, remote, dest string) {
	t.Helper()
	cmd := exec.Command("git", append(gitOverrides(), "clone", remote, dest)...)
	cmd.Dir = filepath.Dir(dest)
	cmd.Env = cleanEnv()
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git clone %s -> %s: %v\n%s", remote, dest, err, output)
	}
}

// SentinelHooks creates a hooks directory whose pre-commit hook records its
// invocation in the returned marker path and fails the commit. Tests point
// git configuration at the returned directory and assert the marker is never
// created by hermetic fixture commands.
func SentinelHooks(t testing.TB) (dir string, marker string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "sentinel-hooks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create sentinel hooks directory: %v", err)
	}
	script := "#!/bin/sh\n: > \"$(dirname \"$0\")/hook-invoked\"\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "pre-commit"), []byte(script), 0o755); err != nil {
		t.Fatalf("write sentinel pre-commit hook: %v", err)
	}
	return dir, filepath.Join(dir, "hook-invoked")
}

// IsolateProcess removes inherited GIT_* variables from the test process and
// disables system and global git config for the remainder of the test. Use it
// in tests whose production code shells out to git: child processes inherit
// the test's environment, and ambient state such as GIT_CONFIG_PARAMETERS or a
// global core.hooksPath can otherwise make those commands run a parent
// repository's hooks or demand commit signing.
func IsolateProcess(t testing.TB) {
	t.Helper()
	for _, entry := range os.Environ() {
		name, _, ok := strings.Cut(entry, "=")
		if !ok || !strings.HasPrefix(name, "GIT_") {
			continue
		}
		value, ok := os.LookupEnv(name)
		if !ok {
			continue
		}
		if err := os.Unsetenv(name); err != nil {
			t.Fatalf("unset %s: %v", name, err)
		}
		t.Cleanup(func() { _ = os.Setenv(name, value) })
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
}

// gitOverrides force config values that keep fixture commands isolated from
// ambient hooks and signing requirements regardless of what config git can
// otherwise see.
func gitOverrides() []string {
	return []string{
		"-c", "core.hooksPath=",
		"-c", "commit.gpgsign=false",
		"-c", "tag.gpgsign=false",
	}
}

// repositoryEnv returns an environment that pins every git process to the
// non-bare repository rooted at root.
func repositoryEnv(root string) []string {
	gitDir := filepath.Join(root, ".git")
	return append(cleanEnv(),
		"GIT_DIR="+gitDir,
		"GIT_WORK_TREE="+root,
		"GIT_INDEX_FILE="+filepath.Join(gitDir, "index"),
	)
}

// bareEnv returns an environment that pins every git process to the bare
// repository at dir. A bare repository has no working tree or index.
func bareEnv(dir string) []string {
	return append(cleanEnv(), "GIT_DIR="+dir)
}

// cleanEnv returns the process environment with every inherited GIT_*
// variable removed and system/global git config disabled, so only the
// explicit per-command configuration and repository-local config apply.
func cleanEnv() []string {
	env := make([]string, 0, len(os.Environ())+3)
	for _, entry := range os.Environ() {
		name, _, ok := strings.Cut(entry, "=")
		if !ok || strings.HasPrefix(name, "GIT_") {
			continue
		}
		env = append(env, entry)
	}
	return append(env,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
	)
}
