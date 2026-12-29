package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

const scanTestManifest = `version: 1
source:
  type: local
  path: .creed
targets:
  - name: codex
    enabled: true
    output_dir: .
`

// Synthetic values are assembled at runtime so repository secret scan rules do
// not treat the finite corpus fixtures as committed credentials.
var (
	testAPIKey    = "sk" + "-" + "CREED_INVALID_SYNTHETIC_0001"
	testAPIKeyAlt = "sk" + "-" + "CREED_INVALID_SYNTHETIC_0002"
	testBotToken  = "000000" + ":" + "CREED_INVALID_SYNTHETIC_0000000001"
)

func pemBegin(label string) string { return "-----BEGIN " + label + "-----" }
func pemEnd(label string) string   { return "-----END " + label + "-----" }

func newScanProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeScanFile(t, root, ".creed/manifest.yaml", scanTestManifest, 0o644)
	return root
}

func writeScanFile(t *testing.T, root, rel, content string, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create parent for %s: %v", rel, err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("chmod %s: %v", rel, err)
	}
}

func scanFindings(t *testing.T, root string) []ScanFinding {
	t.Helper()
	result, err := New(root).Scan(context.Background(), ScanOptions{})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	return result.Findings
}

func equalFindings(got, want []ScanFinding) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestScanFiniteCorpusPositiveRedactedAndBenignFixtures(t *testing.T) {
	root := newScanProject(t)
	writeScanFile(t, root, ".creed/config/positive.txt",
		"API="+testAPIKey+"\n"+
			"BOT="+testBotToken+"\n"+
			pemBegin("PRIVATE KEY")+"\n", 0o644)
	writeScanFile(t, root, ".creed/config/redacted.txt",
		"API=sk-[REDACTED]\n"+
			"BOT=000000:[REDACTED]\n"+
			pemBegin("PRIVATE KEY")+"\nREDACTED\n"+pemEnd("PRIVATE KEY")+"\n", 0o644)
	writeScanFile(t, root, ".creed/config/benign.txt",
		"One source of truth, many targets.\n"+
			"sk-short\n"+
			"000000:short\n"+
			pemBegin("PUBLIC KEY")+"\n"+
			"CREED_INVALID_NOT_BASE64!\n"+
			pemEnd("PUBLIC KEY")+"\n", 0o644)
	writeScanFile(t, root, ".creed/config/mixed.txt",
		"sk-[REDACTED] "+testAPIKey+"\n", 0o644)
	writeScanFile(t, root, ".creed/config/incomplete.txt",
		pemBegin("EC PRIVATE KEY")+"\nCREED_INVALID_NOT_BASE64!\n", 0o644)

	want := []ScanFinding{
		{RuleID: RuleAPIKeyShape, Path: ".creed/config/mixed.txt", Line: 1},
		{RuleID: RuleAPIKeyShape, Path: ".creed/config/positive.txt", Line: 1},
		{RuleID: RuleBotTokenShape, Path: ".creed/config/positive.txt", Line: 2},
		{RuleID: RulePEMPrivateKeyBlock, Path: ".creed/config/incomplete.txt", Line: 1},
		{RuleID: RulePEMPrivateKeyBlock, Path: ".creed/config/positive.txt", Line: 3},
	}
	got := scanFindings(t, root)
	if !reflect.DeepEqual(got, want) {
		payload, _ := json.MarshalIndent(got, "", "  ")
		t.Fatalf("findings = %s, want %+v", payload, want)
	}
	// Matched bytes never appear in the result.
	payload, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal findings: %v", err)
	}
	for _, forbidden := range []string{"CREED_INVALID_SYNTHETIC_0001", "CREED_INVALID_SYNTHETIC_0000000001", "REDACTED PRIVATE"} {
		if strings.Contains(string(payload), forbidden) {
			t.Fatalf("findings leaked matched bytes %q: %s", forbidden, payload)
		}
	}
}

func TestScanEmptyResultIsNonNil(t *testing.T) {
	root := newScanProject(t)
	result, err := New(root).Scan(context.Background(), ScanOptions{})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if result.Findings == nil || len(result.Findings) != 0 {
		t.Fatalf("Findings = %#v, want empty non-nil slice", result.Findings)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(encoded) != `{"findings":[]}` {
		t.Fatalf("clean JSON = %s", encoded)
	}
}

func TestScanShapeBoundariesPlaceholdersAndCRLF(t *testing.T) {
	api20 := "sk-" + strings.Repeat("a", 20)
	api80 := "sk-" + strings.Repeat("a", 80)
	api81 := "sk-" + strings.Repeat("a", 81)
	apiWithPrefix := "x" + api20
	bot30 := "123456:" + strings.Repeat("b", 30)
	bot50 := "123456:" + strings.Repeat("b", 50)
	bot51 := "123456:" + strings.Repeat("b", 51)
	cases := []struct {
		name    string
		content string
		want    []ScanFinding
	}{
		{name: "api minimum length", content: api20 + "\n", want: []ScanFinding{{RuleID: RuleAPIKeyShape, Path: ".creed/config/case.txt", Line: 1}}},
		{name: "api maximum length", content: api80 + "\n", want: []ScanFinding{{RuleID: RuleAPIKeyShape, Path: ".creed/config/case.txt", Line: 1}}},
		{name: "api over maximum is not truncated", content: api81 + "\n"},
		{name: "api token char prefix rejects", content: apiWithPrefix + "\n"},
		{name: "api punctuation prefix accepts", content: "." + api20 + "\n", want: []ScanFinding{{RuleID: RuleAPIKeyShape, Path: ".creed/config/case.txt", Line: 1}}},
		{name: "api placeholders are negative", content: "sk-REDACTED\nsk-REPLACE_ME\nsk-YOUR_API_KEY\nsk-YOUR_BOT_TOKEN\n"},
		{name: "bot minimum length", content: bot30 + "\n", want: []ScanFinding{{RuleID: RuleBotTokenShape, Path: ".creed/config/case.txt", Line: 1}}},
		{name: "bot maximum length", content: bot50 + "\n", want: []ScanFinding{{RuleID: RuleBotTokenShape, Path: ".creed/config/case.txt", Line: 1}}},
		{name: "bot over maximum is not truncated", content: bot51 + "\n"},
		{name: "bot five digit id rejects", content: "12345:" + strings.Repeat("b", 30) + "\n"},
		{name: "bot thirteen digit id rejects", content: "1234567890123:" + strings.Repeat("b", 30) + "\n"},
		{name: "bot token char prefix rejects", content: "x" + bot30 + "\n"},
		{name: "bot placeholder is negative", content: "000000:REDACTED\n"},
		{name: "crlf line numbering", content: "benign\r\n" + api20 + "\r\n", want: []ScanFinding{{RuleID: RuleAPIKeyShape, Path: ".creed/config/case.txt", Line: 2}}},
		{name: "repeated same line deduplicates", content: api20 + " " + api20 + "\n", want: []ScanFinding{{RuleID: RuleAPIKeyShape, Path: ".creed/config/case.txt", Line: 1}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := newScanProject(t)
			writeScanFile(t, root, ".creed/config/case.txt", tc.content, 0o644)
			got := scanFindings(t, root)
			if !equalFindings(got, tc.want) {
				t.Fatalf("findings = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestScanPEMLabelsAndIncompleteShapes(t *testing.T) {
	labels := []string{"PRIVATE KEY", "RSA PRIVATE KEY", "EC PRIVATE KEY", "OPENSSH PRIVATE KEY"}
	for _, label := range labels {
		t.Run(label, func(t *testing.T) {
			root := newScanProject(t)
			writeScanFile(t, root, ".creed/config/key.txt",
				pemBegin(label)+"\nCREED_INVALID_NOT_BASE64!\n"+pemEnd(label)+"\n", 0o644)
			got := scanFindings(t, root)
			want := []ScanFinding{{RuleID: RulePEMPrivateKeyBlock, Path: ".creed/config/key.txt", Line: 1}}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("findings = %+v, want %+v", got, want)
			}
		})
	}
	for _, placeholder := range []string{"REDACTED", "[REDACTED]", "<REDACTED>", "***"} {
		t.Run("placeholder "+placeholder, func(t *testing.T) {
			root := newScanProject(t)
			writeScanFile(t, root, ".creed/config/key.txt",
				pemBegin("PRIVATE KEY")+"\n"+placeholder+"\n"+pemEnd("PRIVATE KEY")+"\n", 0o644)
			if got := scanFindings(t, root); len(got) != 0 {
				t.Fatalf("findings = %+v, want none", got)
			}
		})
	}
	t.Run("unmatched begin with placeholder body", func(t *testing.T) {
		root := newScanProject(t)
		writeScanFile(t, root, ".creed/config/key.txt", pemBegin("RSA PRIVATE KEY")+"\n***\n", 0o644)
		if got := scanFindings(t, root); len(got) != 0 {
			t.Fatalf("findings = %+v, want none", got)
		}
	})
}

func TestScanRejectsSymlinkedFilesParentsAndRoots(t *testing.T) {
	t.Run("file symlink", func(t *testing.T) {
		root := newScanProject(t)
		outside := filepath.Join(t.TempDir(), "outside.txt")
		if err := os.WriteFile(outside, []byte(testAPIKey+"\n"), 0o644); err != nil {
			t.Fatalf("write outside: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(root, ".creed", "config"), 0o755); err != nil {
			t.Fatalf("mkdir config: %v", err)
		}
		if err := os.Symlink(outside, filepath.Join(root, ".creed", "config", "link.txt")); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		_, err := New(root).Scan(context.Background(), ScanOptions{})
		if err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("Scan error = %v, want symlink rejection", err)
		}
	})
	t.Run("parent directory symlink", func(t *testing.T) {
		root := newScanProject(t)
		outside := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, ".creed", "config"), 0o755); err != nil {
			t.Fatalf("mkdir config: %v", err)
		}
		if err := os.Symlink(outside, filepath.Join(root, ".creed", "config", "external")); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		if _, err := New(root).Scan(context.Background(), ScanOptions{}); err == nil {
			t.Fatal("Scan accepted a symlinked parent directory")
		}
	})
	t.Run("creed directory symlink", func(t *testing.T) {
		root := t.TempDir()
		outside := newScanProject(t)
		if err := os.Symlink(filepath.Join(outside, ".creed"), filepath.Join(root, ".creed")); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		if _, err := New(root).Scan(context.Background(), ScanOptions{}); err == nil {
			t.Fatal("Scan accepted a symlinked .creed directory")
		}
	})
	t.Run("project root symlink", func(t *testing.T) {
		base := t.TempDir()
		root := filepath.Join(base, "project")
		if err := os.MkdirAll(filepath.Join(root, ".creed"), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(root, ".creed", "manifest.yaml"), []byte(scanTestManifest), 0o644); err != nil {
			t.Fatalf("write manifest: %v", err)
		}
		link := filepath.Join(base, "link")
		if err := os.Symlink(root, link); err != nil {
			t.Fatalf("symlink root: %v", err)
		}
		if _, err := New(link).Scan(context.Background(), ScanOptions{}); err == nil {
			t.Fatal("Scan accepted a symlinked project root")
		}
	})
}

func TestScanRejectsNonregularEntries(t *testing.T) {
	root := newScanProject(t)
	if err := os.MkdirAll(filepath.Join(root, ".creed", "config"), 0o755); err != nil {
		t.Fatalf("mkdir config: %v", err)
	}
	socketPath := filepath.Join(root, ".creed", "config", "agent.sock")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Skipf("unix sockets unavailable: %v", err)
	}
	defer listener.Close()
	if _, err := New(root).Scan(context.Background(), ScanOptions{}); err == nil {
		t.Fatal("Scan accepted a nonregular source entry")
	}
}

func TestScanIncludeOutputsUsesDescriptorAndOwnedPathsOnly(t *testing.T) {
	root := newScanProject(t)
	manifest := `version: 1
source:
  type: local
  path: .creed
targets:
  - name: codex
    enabled: true
    output_dir: .
  - name: claude
    enabled: true
    output_dir: .
`
	writeScanFile(t, root, ".creed/manifest.yaml", manifest, 0o644)
	writeScanFile(t, root, "AGENTS.md", testAPIKey+"\n", 0o644)
	writeScanFile(t, root, "CLAUDE.md", testBotToken+"\n", 0o644)
	writeScanFile(t, root, ".claude/skills/review.md", testAPIKey+"\n", 0o644)
	writeScanFile(t, root, ".creed/.outputs/claude.json", `["CLAUDE.md","nested/missing.md"]`, 0o644)

	result, err := New(root).Scan(context.Background(), ScanOptions{IncludeOutputs: true})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	want := []ScanFinding{
		{RuleID: RuleAPIKeyShape, Path: "AGENTS.md", Line: 1},
		{RuleID: RuleBotTokenShape, Path: "CLAUDE.md", Line: 1},
	}
	if !reflect.DeepEqual(result.Findings, want) {
		t.Fatalf("findings = %+v, want %+v", result.Findings, want)
	}
	// Without IncludeOutputs only the .creed tree is scanned.
	plain, err := New(root).Scan(context.Background(), ScanOptions{})
	if err != nil {
		t.Fatalf("plain Scan: %v", err)
	}
	if len(plain.Findings) != 0 {
		t.Fatalf("plain findings = %+v, want none", plain.Findings)
	}
}

func TestScanIncludeOutputsFailsClosedOnUnsafeMetadata(t *testing.T) {
	t.Run("output dir escape", func(t *testing.T) {
		root := newScanProject(t)
		manifest := `version: 1
source:
  type: local
  path: .creed
targets:
  - name: codex
    enabled: true
    output_dir: ../
`
		writeScanFile(t, root, ".creed/manifest.yaml", manifest, 0o644)
		if _, err := New(root).Scan(context.Background(), ScanOptions{IncludeOutputs: true}); err == nil {
			t.Fatal("Scan accepted an escaping output_dir")
		}
	})
	t.Run("ownership path escape", func(t *testing.T) {
		root := newScanProject(t)
		writeScanFile(t, root, ".creed/.outputs/codex.json", `["../outside.txt"]`, 0o644)
		if _, err := New(root).Scan(context.Background(), ScanOptions{IncludeOutputs: true}); err == nil {
			t.Fatal("Scan accepted an escaping ownership path")
		}
	})
	t.Run("symlinked owned output", func(t *testing.T) {
		root := newScanProject(t)
		outside := filepath.Join(t.TempDir(), "outside.txt")
		if err := os.WriteFile(outside, []byte("benign\n"), 0o644); err != nil {
			t.Fatalf("write outside: %v", err)
		}
		if err := os.Symlink(outside, filepath.Join(root, "AGENTS.md")); err != nil {
			t.Fatalf("symlink output: %v", err)
		}
		if _, err := New(root).Scan(context.Background(), ScanOptions{IncludeOutputs: true}); err == nil {
			t.Fatal("Scan accepted a symlinked output file")
		}
	})
	t.Run("malformed ownership metadata", func(t *testing.T) {
		root := newScanProject(t)
		writeScanFile(t, root, ".creed/.outputs/codex.json", `not-json`, 0o644)
		if _, err := New(root).Scan(context.Background(), ScanOptions{IncludeOutputs: true}); err == nil {
			t.Fatal("Scan accepted malformed ownership metadata")
		}
	})
}

func TestScanDoesNotWriteOrInvokeGit(t *testing.T) {
	root := newScanProject(t)
	writeScanFile(t, root, ".creed/config/project.md", "project context\n", 0o644)
	before := snapshotTree(t, root)

	stubDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "git.log")
	writeScanFile(t, stubDir, "git", "#!/usr/bin/env bash\nprintf '%s\\n' \"$*\" >> \""+logPath+"\"\nexit 0\n", 0o755)
	t.Setenv("PATH", stubDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	if _, err := New(root).Scan(context.Background(), ScanOptions{IncludeOutputs: true}); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if _, err := os.Stat(logPath); err == nil {
		t.Fatal("Scan invoked git")
	}
	after := snapshotTree(t, root)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("Scan changed the project tree\nbefore: %#v\nafter: %#v", before, after)
	}
}

func TestScanCancellationAndMalformedManifest(t *testing.T) {
	t.Run("cancelled before capture", func(t *testing.T) {
		root := newScanProject(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := New(root).Scan(ctx, ScanOptions{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("Scan error = %v, want context.Canceled", err)
		}
	})
	t.Run("missing manifest", func(t *testing.T) {
		root := t.TempDir()
		if _, err := New(root).Scan(context.Background(), ScanOptions{}); err == nil {
			t.Fatal("Scan accepted a missing manifest")
		}
	})
	t.Run("malformed manifest", func(t *testing.T) {
		root := t.TempDir()
		writeScanFile(t, root, ".creed/manifest.yaml", "source: [\n", 0o644)
		if _, err := New(root).Scan(context.Background(), ScanOptions{}); err == nil {
			t.Fatal("Scan accepted a malformed manifest")
		}
	})
}

func TestScanBinaryRegularFileIsReadable(t *testing.T) {
	root := newScanProject(t)
	writeScanFile(t, root, ".creed/config/blob.bin", "\x00\x01\x02sk-short\xff\n", 0o600)
	if _, err := New(root).Scan(context.Background(), ScanOptions{}); err != nil {
		t.Fatalf("Scan binary file: %v", err)
	}
}

func TestScanFindingsAreDeterministic(t *testing.T) {
	root := newScanProject(t)
	writeScanFile(t, root, ".creed/config/b.txt", testAPIKey+"\n", 0o644)
	writeScanFile(t, root, ".creed/config/a.txt", testAPIKeyAlt+"\n", 0o644)
	first := scanFindings(t, root)
	second := scanFindings(t, root)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("findings changed between runs: %+v vs %+v", first, second)
	}
	if len(first) != 2 || first[0].Path != ".creed/config/a.txt" || first[1].Path != ".creed/config/b.txt" {
		t.Fatalf("findings not sorted: %+v", first)
	}
}

func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	snapshot := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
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
		if entry.IsDir() {
			snapshot[rel+"/"] = info.Mode().Perm().String()
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		snapshot[rel] = info.Mode().Perm().String() + ":" + hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot tree: %v", err)
	}
	keys := make([]string, 0, len(snapshot))
	for key := range snapshot {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return snapshot
}
