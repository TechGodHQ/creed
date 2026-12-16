package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/techgodhq/creed/internal/usecase"
)

const (
	importFixturePath = "testdata/import/AGENTS.md"
	importFixtureSHA  = "f67814fbf33385997bda2368c49ceea2db7dd1ff837baa45268c7a78e5219489"
)

func readImportFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(importFixturePath)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != importFixtureSHA {
		t.Fatalf("fixture SHA-256 = %s, want %s", got, importFixtureSHA)
	}
	return data
}

func mustWriteFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("create %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

type importManifest struct {
	Version int `yaml:"version"`
	Source  struct {
		Type string `yaml:"type"`
		Path string `yaml:"path"`
	} `yaml:"source"`
	Targets []struct {
		Name      string `yaml:"name"`
		Enabled   bool   `yaml:"enabled"`
		OutputDir string `yaml:"output_dir"`
	} `yaml:"targets"`
	Skills  []any `yaml:"skills"`
	Configs []struct {
		Name string `yaml:"name"`
		Path string `yaml:"path"`
	} `yaml:"config"`
}

func readImportManifest(t *testing.T, root string) importManifest {
	t.Helper()
	data := mustReadFile(t, filepath.Join(root, ".creed", "manifest.yaml"))
	var manifest importManifest
	if err := yaml.Unmarshal(data, &manifest); err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	return manifest
}

func TestImportFixtureParityEndToEnd(t *testing.T) {
	ctx := context.Background()
	fixture := readImportFixture(t)
	root := t.TempDir()
	inputPath := filepath.Join(root, "AGENTS.md")
	mustWriteFile(t, inputPath, fixture)

	svc := New(root)
	result, err := svc.Import(ctx, usecase.ImportOptions{})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if result.InputBytes != len(fixture) || result.RenderedBytes != len(fixture) {
		t.Fatalf("byte counts = input %d rendered %d, want %d", result.InputBytes, result.RenderedBytes, len(fixture))
	}
	if result.InputSHA256 != importFixtureSHA || result.RenderedSHA256 != importFixtureSHA {
		t.Fatalf("hashes = input %s rendered %s, want %s", result.InputSHA256, result.RenderedSHA256, importFixtureSHA)
	}
	if !result.Equal {
		t.Fatalf("import parity equal = false, want true")
	}

	configBytes := mustReadFile(t, filepath.Join(root, ".creed", "config", "imported.md"))
	if !bytes.Equal(configBytes, fixture) {
		t.Fatalf("imported config is not byte-identical to the fixture")
	}
	if !bytes.Equal(mustReadFile(t, inputPath), fixture) {
		t.Fatalf("import modified the original input file")
	}

	manifest := readImportManifest(t, root)
	if manifest.Version != 1 {
		t.Errorf("manifest version = %d, want 1", manifest.Version)
	}
	if manifest.Source.Type != "local" || manifest.Source.Path != ".creed" {
		t.Errorf("manifest source = %q/%q, want local/.creed", manifest.Source.Type, manifest.Source.Path)
	}
	if len(manifest.Targets) != 1 || manifest.Targets[0].Name != "agents" || !manifest.Targets[0].Enabled || manifest.Targets[0].OutputDir != "." {
		t.Errorf("manifest targets = %+v, want exactly enabled agents at .", manifest.Targets)
	}
	if len(manifest.Skills) != 0 {
		t.Errorf("manifest skills = %v, want none", manifest.Skills)
	}
	if len(manifest.Configs) != 1 || manifest.Configs[0].Name != "imported" || manifest.Configs[0].Path != "config/imported.md" {
		t.Errorf("manifest configs = %+v, want imported -> config/imported.md", manifest.Configs)
	}

	for _, forbidden := range []string{
		filepath.Join(root, ".creed", "config", "project.md"),
		filepath.Join(root, ".creed", "config", "development.md"),
		filepath.Join(root, ".creed", "skills", "review.md"),
		filepath.Join(root, ".creed", "skills"),
	} {
		if _, err := os.Lstat(forbidden); !os.IsNotExist(err) {
			t.Errorf("init scaffold artifact %s exists after import (stat err: %v)", forbidden, err)
		}
	}

	syncResult, err := svc.Sync(ctx, usecase.SyncOptions{Target: "agents"})
	if err != nil {
		t.Fatalf("sync agents: %v", err)
	}
	for _, target := range syncResult.Targets {
		if target.Error != nil {
			t.Fatalf("sync agents target error: %v", target.Error)
		}
	}
	rendered := mustReadFile(t, inputPath)
	if !bytes.Equal(rendered, fixture) {
		t.Fatalf("rendered AGENTS.md is not byte-identical to the fixture")
	}

	check, err := svc.Check(ctx, usecase.DiffOptions{Target: "agents"})
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if check.HasDifferences() {
		t.Fatalf("check reported drift after import+sync: %s", check.UnifiedDiff())
	}

	if _, err := svc.Sync(ctx, usecase.SyncOptions{Target: "agents"}); err != nil {
		t.Fatalf("repeat sync: %v", err)
	}
	if !bytes.Equal(mustReadFile(t, inputPath), fixture) {
		t.Fatalf("repeat sync changed AGENTS.md")
	}
	if _, err := svc.Import(ctx, usecase.ImportOptions{}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("repeat import error = %v, want already-exists failure", err)
	}
}

func TestImportPreservesContentVariants(t *testing.T) {
	ctx := context.Background()
	cases := map[string]string{
		"prose":                    "Plain prose line one.\nSecond line without markup.\n",
		"headings":                 "# Title\n\n## Section\n\nBody under heading.\n",
		"code fence":               "# Code\n\n```go\nfmt.Println(\"hi\")\n```\n\nAfter fence.\n",
		"unicode":                  "# Café ☕\n\n日本語のテキスト\n\nПривет, мир\n",
		"missing terminal newline": "# No trailing newline",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			mustWriteFile(t, filepath.Join(root, "AGENTS.md"), []byte(content))
			result, err := New(root).Import(ctx, usecase.ImportOptions{})
			if err != nil {
				t.Fatalf("import: %v", err)
			}
			if !result.Equal {
				t.Fatalf("parity equal = false, want true")
			}
			got := mustReadFile(t, filepath.Join(root, ".creed", "config", "imported.md"))
			if !bytes.Equal(got, []byte(content)) {
				t.Fatalf("imported bytes differ from input")
			}
		})
	}
}

func TestImportCustomSourcePath(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	content := "# Custom context\n\nCopied from a nested path.\n"
	mustWriteFile(t, filepath.Join(root, "docs", "CONTEXT.md"), []byte(content))
	result, err := New(root).Import(ctx, usecase.ImportOptions{From: "docs/CONTEXT.md"})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if !result.Equal {
		t.Fatalf("parity equal = false, want true")
	}
	if got := mustReadFile(t, filepath.Join(root, ".creed", "config", "imported.md")); !bytes.Equal(got, []byte(content)) {
		t.Fatalf("imported bytes differ from custom input")
	}
}

func TestImportRejectsUnsafeInputs(t *testing.T) {
	ctx := context.Background()
	fixture := readImportFixture(t)
	cases := []struct {
		name        string
		preExisting bool
		setup       func(t *testing.T, root string) usecase.ImportOptions
		wantSub     string
	}{
		{
			name:        "pre-existing creed project",
			preExisting: true,
			setup: func(t *testing.T, root string) usecase.ImportOptions {
				mustWriteFile(t, filepath.Join(root, "AGENTS.md"), fixture)
				mustWriteFile(t, filepath.Join(root, ".creed", "manifest.yaml"), []byte("version: 1\n"))
				return usecase.ImportOptions{}
			},
			wantSub: "already exists",
		},
		{
			name:        "destination collision",
			preExisting: true,
			setup: func(t *testing.T, root string) usecase.ImportOptions {
				mustWriteFile(t, filepath.Join(root, "AGENTS.md"), fixture)
				mustWriteFile(t, filepath.Join(root, ".creed", "config", "imported.md"), []byte("existing\n"))
				return usecase.ImportOptions{}
			},
			wantSub: "already exists",
		},
		{
			name: "absolute path",
			setup: func(t *testing.T, root string) usecase.ImportOptions {
				return usecase.ImportOptions{From: filepath.Join(root, "AGENTS.md")}
			},
			wantSub: "must be relative",
		},
		{
			name: "parent escape",
			setup: func(t *testing.T, root string) usecase.ImportOptions {
				return usecase.ImportOptions{From: "../AGENTS.md"}
			},
			wantSub: "must stay inside the project root",
		},
		{
			name: "nested escape",
			setup: func(t *testing.T, root string) usecase.ImportOptions {
				return usecase.ImportOptions{From: "docs/../../AGENTS.md"}
			},
			wantSub: "must stay inside the project root",
		},
		{
			name: "directory",
			setup: func(t *testing.T, root string) usecase.ImportOptions {
				if err := os.MkdirAll(filepath.Join(root, "context"), 0755); err != nil {
					t.Fatalf("create directory: %v", err)
				}
				return usecase.ImportOptions{From: "context"}
			},
			wantSub: "must be a regular file",
		},
		{
			name: "symlink",
			setup: func(t *testing.T, root string) usecase.ImportOptions {
				mustWriteFile(t, filepath.Join(root, "real.md"), fixture)
				if err := os.Symlink("real.md", filepath.Join(root, "link.md")); err != nil {
					t.Fatalf("create symlink: %v", err)
				}
				return usecase.ImportOptions{From: "link.md"}
			},
			wantSub: "must not be a symlink",
		},
		{
			name: "symlink escape",
			setup: func(t *testing.T, root string) usecase.ImportOptions {
				if err := os.Symlink("/etc/hostname", filepath.Join(root, "escape.md")); err != nil {
					t.Fatalf("create symlink: %v", err)
				}
				return usecase.ImportOptions{From: "escape.md"}
			},
			wantSub: "must stay inside the project root",
		},
		{
			name: "missing file",
			setup: func(t *testing.T, root string) usecase.ImportOptions {
				return usecase.ImportOptions{From: "NOPE.md"}
			},
			wantSub: "resolve import source",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			opts := tc.setup(t, root)
			_, err := New(root).Import(ctx, opts)
			if err == nil {
				t.Fatalf("import succeeded, want failure containing %q", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("import error = %q, want substring %q", err, tc.wantSub)
			}
			if !tc.preExisting {
				if _, statErr := os.Lstat(filepath.Join(root, ".creed", "config", "imported.md")); !os.IsNotExist(statErr) {
					t.Fatalf("failed import left a destination file behind (stat err: %v)", statErr)
				}
			}
		})
	}
}
