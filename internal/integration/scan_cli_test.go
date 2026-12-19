package integration

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type cliResult struct {
	stdout string
	stderr string
	code   int
}

func buildCreedCLI(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	binary := filepath.Join(t.TempDir(), "creed")
	command := exec.Command("go", "build", "-o", binary, ".")
	command.Dir = root
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("go build: %v\n%s", err, output)
	}
	return binary
}

func runCreedCLI(t *testing.T, binary, dir string, args ...string) cliResult {
	t.Helper()
	command := exec.Command(binary, args...)
	command.Dir = dir
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("run creed %v: %v", args, err)
		}
		code = exitErr.ExitCode()
	}
	return cliResult{stdout: stdout.String(), stderr: stderr.String(), code: code}
}

func writeCLIFixtureFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir fixture parent: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write fixture %s: %v", rel, err)
	}
}

// Synthetic fixture value assembled at runtime for repository secret-scan safety.
var cliScanTestAPIKey = "sk" + "-" + "CREED_INVALID_SYNTHETIC_0001"

const cliFixtureManifest = `version: 1
source:
  type: local
  path: .creed
targets:
  - name: codex
    enabled: true
    output_dir: .
`

func TestScanCLIProcessExitCodesAndExactJSON(t *testing.T) {
	binary := buildCreedCLI(t)

	t.Run("clean", func(t *testing.T) {
		root := t.TempDir()
		writeCLIFixtureFile(t, root, ".creed/manifest.yaml", cliFixtureManifest)
		writeCLIFixtureFile(t, root, ".creed/config/project.md", "benign context\n")
		result := runCreedCLI(t, binary, root, "scan")
		if result.code != 0 {
			t.Fatalf("exit = %d, want 0; stdout=%q stderr=%q", result.code, result.stdout, result.stderr)
		}
		if result.stdout != "{\"findings\":[]}\n" {
			t.Fatalf("stdout = %q, want exact clean JSON", result.stdout)
		}
		if result.stderr != "" {
			t.Fatalf("stderr = %q, want empty", result.stderr)
		}
	})

	t.Run("findings", func(t *testing.T) {
		root := t.TempDir()
		writeCLIFixtureFile(t, root, ".creed/manifest.yaml", cliFixtureManifest)
		writeCLIFixtureFile(t, root, ".creed/config/positive.txt", "API="+cliScanTestAPIKey+"\n")
		result := runCreedCLI(t, binary, root, "scan")
		if result.code != 1 {
			t.Fatalf("exit = %d, want 1; stdout=%q stderr=%q", result.code, result.stdout, result.stderr)
		}
		want := "{\"findings\":[{\"rule_id\":\"api_key_shape\",\"path\":\".creed/config/positive.txt\",\"line\":1}]}\n"
		if result.stdout != want {
			t.Fatalf("stdout = %q, want %q", result.stdout, want)
		}
		if result.stderr != "" {
			t.Fatalf("stderr = %q, want empty", result.stderr)
		}
		if strings.Contains(result.stdout+result.stderr, "CREED_INVALID_SYNTHETIC_0001") {
			t.Fatalf("matched bytes leaked into output")
		}
	})

	t.Run("error", func(t *testing.T) {
		root := t.TempDir()
		result := runCreedCLI(t, binary, root, "scan")
		if result.code != 2 {
			t.Fatalf("exit = %d, want 2; stdout=%q stderr=%q", result.code, result.stdout, result.stderr)
		}
		if result.stdout != "" {
			t.Fatalf("stdout = %q, want empty on operational error", result.stdout)
		}
		if !strings.Contains(result.stderr, "creed:") {
			t.Fatalf("stderr = %q, want creed diagnostic", result.stderr)
		}
		if strings.Contains(result.stderr, "findings") {
			t.Fatalf("stderr = %q, must not print partial findings", result.stderr)
		}
	})
}

func TestPushScannedCLIRefusalExitCodeAndJSON(t *testing.T) {
	binary := buildCreedCLI(t)
	root := t.TempDir()
	manifest := `version: 1
source:
  type: local
  path: .creed
  remote: https://example.invalid/origin.git
targets:
  - name: codex
    enabled: true
    output_dir: .
`
	writeCLIFixtureFile(t, root, ".creed/manifest.yaml", manifest)
	writeCLIFixtureFile(t, root, ".creed/config/positive.txt", "API="+cliScanTestAPIKey+"\n")

	result := runCreedCLI(t, binary, root, "push_scanned")
	if result.code != 1 {
		t.Fatalf("exit = %d, want 1; stdout=%q stderr=%q", result.code, result.stdout, result.stderr)
	}
	var decoded struct {
		Findings []struct {
			RuleID string `json:"rule_id"`
			Path   string `json:"path"`
			Line   int    `json:"line"`
		} `json:"findings"`
		Pushed  bool `json:"pushed"`
		Refused bool `json:"refused"`
	}
	if err := json.Unmarshal([]byte(result.stdout), &decoded); err != nil {
		t.Fatalf("decode stdout %q: %v", result.stdout, err)
	}
	if len(decoded.Findings) != 1 || decoded.Findings[0].RuleID != "api_key_shape" || decoded.Pushed || !decoded.Refused {
		t.Fatalf("decoded = %+v, want refused finding result", decoded)
	}
	if result.stderr != "" {
		t.Fatalf("stderr = %q, want empty", result.stderr)
	}
}
