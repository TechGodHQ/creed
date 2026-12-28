package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	gittransport "github.com/go-git/go-git/v5/plumbing/transport"
	gitclient "github.com/go-git/go-git/v5/plumbing/transport/client"
	gitfile "github.com/go-git/go-git/v5/plumbing/transport/file"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"

	mcpserver "github.com/techgodhq/creed/internal/mcp"
	"github.com/techgodhq/creed/internal/testutil/gitfixture"
)

const (
	syntheticGitRemote = "https://synthetic.invalid/context.git"
	syntheticGitToken  = "synthetic-pull-token-do-not-use"
)

var errSyntheticTransport = errors.New("synthetic transport offline")

type transportCall struct {
	endpoint string
	auth     gittransport.AuthMethod
}

// recordingTransport is a controlled local go-git transport. It never opens a
// socket: every fetch fails immediately after recording the endpoint and auth
// method selected by the service bootstrap under test. When a delegate and
// per-host local repository map are configured, the session is served from a
// local bare repository through the file transport instead of failing; this
// lets a two-host manifest complete while every credential selection is
// recorded before any byte is read.
type recordingTransport struct {
	mu       sync.Mutex
	calls    []transportCall
	delegate gittransport.Transport
	repos    map[string]string
}

func (r *recordingTransport) NewUploadPackSession(endpoint *gittransport.Endpoint, auth gittransport.AuthMethod) (gittransport.UploadPackSession, error) {
	r.record(endpoint, auth)
	if r.delegate == nil {
		return nil, errSyntheticTransport
	}
	repo := r.repoFor(endpoint)
	if repo == "" {
		return nil, errSyntheticTransport
	}
	return r.delegate.NewUploadPackSession(&gittransport.Endpoint{Protocol: "file", Path: repo}, nil)
}

func (r *recordingTransport) NewReceivePackSession(endpoint *gittransport.Endpoint, auth gittransport.AuthMethod) (gittransport.ReceivePackSession, error) {
	r.record(endpoint, auth)
	if r.delegate == nil {
		return nil, errSyntheticTransport
	}
	repo := r.repoFor(endpoint)
	if repo == "" {
		return nil, errSyntheticTransport
	}
	return r.delegate.NewReceivePackSession(&gittransport.Endpoint{Protocol: "file", Path: repo}, nil)
}

func (r *recordingTransport) repoFor(endpoint *gittransport.Endpoint) string {
	if endpoint == nil {
		return ""
	}
	return r.repos[endpoint.Host]
}

func (r *recordingTransport) record(endpoint *gittransport.Endpoint, auth gittransport.AuthMethod) {
	url := ""
	if endpoint != nil {
		url = endpoint.String()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, transportCall{endpoint: url, auth: auth})
}

func (r *recordingTransport) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func (r *recordingTransport) last(t *testing.T) transportCall {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.calls) == 0 {
		t.Fatal("expected the synthetic transport to be called")
	}
	return r.calls[len(r.calls)-1]
}

func (r *recordingTransport) since(index int) []transportCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	if index < 0 || index > len(r.calls) {
		return nil
	}
	return append([]transportCall(nil), r.calls[index:]...)
}

func installRecordingTransport(t *testing.T) *recordingTransport {
	t.Helper()
	return installRecordingTransportWithDelegate(t, nil, nil)
}

func installRecordingTransportWithDelegate(t *testing.T, delegate gittransport.Transport, repos map[string]string) *recordingTransport {
	t.Helper()
	fake := &recordingTransport{delegate: delegate, repos: repos}
	for _, scheme := range []string{"http", "https", "ssh"} {
		old, existed := gitclient.Protocols[scheme]
		gitclient.InstallProtocol(scheme, fake)
		scheme, old, existed := scheme, old, existed
		t.Cleanup(func() {
			if existed {
				gitclient.Protocols[scheme] = old
			} else {
				delete(gitclient.Protocols, scheme)
			}
		})
	}
	return fake
}

func writeGitSourceProjectWithRemote(t *testing.T, remote string) string {
	t.Helper()
	root := t.TempDir()
	creedDir := filepath.Join(root, ".creed")
	if err := os.MkdirAll(creedDir, 0o755); err != nil {
		t.Fatalf("create .creed: %v", err)
	}
	manifest := fmt.Sprintf(`version: 1
source:
  type: git
  path: .creed
  remote: %s
targets:
  - name: claude
    enabled: true
    output_dir: .
`, remote)
	if err := os.WriteFile(filepath.Join(creedDir, "manifest.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	return root
}

func writeGitSourceProject(t *testing.T) string {
	t.Helper()
	return writeGitSourceProjectWithRemote(t, syntheticGitRemote)
}

func basicAuthPassword(t *testing.T, auth gittransport.AuthMethod) string {
	t.Helper()
	if auth == nil {
		return ""
	}
	basic, ok := auth.(*githttp.BasicAuth)
	if !ok {
		t.Fatalf("auth type = %T, want *http.BasicAuth", auth)
	}
	return basic.Password
}

func setTokenEnvironment(t *testing.T, value *string) {
	t.Helper()
	if value == nil {
		t.Setenv(gitTokenEnvVar, "")
		if err := os.Unsetenv(gitTokenEnvVar); err != nil {
			t.Fatalf("unset %s: %v", gitTokenEnvVar, err)
		}
		return
	}
	t.Setenv(gitTokenEnvVar, *value)
}

func setTokenHostEnvironment(t *testing.T, value *string) {
	t.Helper()
	if value == nil {
		t.Setenv(gitTokenHostEnvVar, "")
		if err := os.Unsetenv(gitTokenHostEnvVar); err != nil {
			t.Fatalf("unset %s: %v", gitTokenHostEnvVar, err)
		}
		return
	}
	t.Setenv(gitTokenHostEnvVar, *value)
}

func assertTreeDoesNotContain(t *testing.T, root, needle string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if strings.Contains(string(data), needle) {
			t.Fatalf("synthetic token leaked into %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("scan project tree: %v", err)
	}
}

func runRootCommandExpectingError(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatalf("get cwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir temp project: %v", err)
	}
	defer func() {
		if err := os.Chdir(oldWd); err != nil {
			t.Fatalf("restore cwd: %v", err)
		}
	}()

	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&out)
	rootCmd.SetArgs(args)
	defer func() {
		rootCmd.SetOut(os.Stdout)
		rootCmd.SetErr(os.Stderr)
		rootCmd.SetArgs(nil)
	}()

	execErr := rootCmd.Execute()
	return out.String(), execErr
}

func TestCLIPullReadsEnvironmentTokenOnlyForPull(t *testing.T) {
	empty := ""
	whitespace := "  \t "
	cases := []struct {
		name      string
		env       *string
		wantToken string
	}{
		{name: "unset", env: nil},
		{name: "empty", env: &empty},
		{name: "whitespace", env: &whitespace},
		{name: "synthetic", env: stringPtr(syntheticGitToken), wantToken: syntheticGitToken},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			project := writeGitSourceProject(t)
			fake := installRecordingTransport(t)
			setTokenEnvironment(t, tc.env)
			chosenHost := "synthetic.invalid"
			setTokenHostEnvironment(t, &chosenHost)

			out, err := runRootCommandExpectingError(t, project, "pull")
			if err == nil {
				t.Fatal("pull should fail against the synthetic transport")
			}
			call := fake.last(t)
			if got := basicAuthPassword(t, call.auth); got != tc.wantToken {
				t.Fatalf("pull auth token = %q, want %q", got, tc.wantToken)
			}
			if strings.Contains(call.endpoint, syntheticGitToken) || strings.Contains(out, syntheticGitToken) {
				t.Fatalf("synthetic token leaked into endpoint or output: endpoint=%q output=%q", call.endpoint, out)
			}
			if tc.wantToken != "" {
				assertTreeDoesNotContain(t, project, syntheticGitToken)
			}
		})
	}
}

func TestCLIPullDoesNotUseEnvironmentTokenForSSHRemote(t *testing.T) {
	project := writeGitSourceProjectWithRemote(t, "git@github.com:synthetic/context.git")
	fake := installRecordingTransport(t)
	keyPath := filepath.Join(t.TempDir(), "id_ed25519")
	if output, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", keyPath).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v: %s", err, output)
	}
	t.Setenv("CREED_GIT_SSH_KEY", keyPath)
	t.Setenv(gitTokenEnvVar, syntheticGitToken)

	out, err := runRootCommandExpectingError(t, project, "pull")
	if err == nil {
		t.Fatal("pull should fail against the synthetic transport")
	}
	call := fake.last(t)
	if call.auth == nil {
		t.Fatal("SSH pull should select an SSH auth method")
	}
	if call.auth.Name() == "http-basic-auth" {
		t.Fatalf("SSH pull selected HTTP basic auth: %#v", call.auth)
	}
	if strings.Contains(call.endpoint, syntheticGitToken) || strings.Contains(out, syntheticGitToken) {
		t.Fatalf("synthetic token leaked into SSH endpoint or output: endpoint=%q output=%q", call.endpoint, out)
	}
	if strings.Contains(fmt.Sprintf("%#v", call.auth), syntheticGitToken) {
		t.Fatalf("synthetic token leaked into SSH auth method: %#v", call.auth)
	}
}

func TestCLIEnvTokenDoesNotLeakIntoNonPullOperations(t *testing.T) {
	project := writeGitSourceProject(t)
	fake := installRecordingTransport(t)
	t.Setenv(gitTokenEnvVar, syntheticGitToken)
	chosenHost := "synthetic.invalid"
	setTokenHostEnvironment(t, &chosenHost)

	if _, err := runRootCommandExpectingError(t, project, "sync"); err == nil {
		t.Fatal("sync should fail against the synthetic transport")
	}
	if got := basicAuthPassword(t, fake.last(t).auth); got != "" {
		t.Fatalf("sync before pull used token %q, want none", got)
	}

	if _, err := runRootCommandExpectingError(t, project, "pull"); err == nil {
		t.Fatal("pull should fail against the synthetic transport")
	}
	if got := basicAuthPassword(t, fake.last(t).auth); got != syntheticGitToken {
		t.Fatalf("pull auth token = %q, want %q", got, syntheticGitToken)
	}

	if _, err := runRootCommandExpectingError(t, project, "sync"); err == nil {
		t.Fatal("sync after pull should fail against the synthetic transport")
	}
	if got := basicAuthPassword(t, fake.last(t).auth); got != "" {
		t.Fatalf("sync after pull used token %q, want none", got)
	}

	before := fake.count()
	if _, err := runRootCommandExpectingError(t, project, "list-targets"); err == nil {
		t.Fatal("list-targets should fail while the synthetic transport is unreachable")
	}
	for _, call := range fake.since(before) {
		if got := basicAuthPassword(t, call.auth); got != "" {
			t.Fatalf("list-targets used token %q, want none", got)
		}
	}
}

func runMCPServe(t *testing.T, root string, serve func(*mcpserver.Server) error) {
	t.Helper()
	command := newMCPCommand(root, serve)
	command.SetArgs([]string{"serve"})
	if err := command.Execute(); err != nil {
		t.Fatalf("mcp serve command failed: %v", err)
	}
}

func TestMCPPullReadsEnvironmentTokenOnlyForPull(t *testing.T) {
	empty := ""
	cases := []struct {
		name      string
		env       *string
		wantToken string
	}{
		{name: "unset", env: nil},
		{name: "empty", env: &empty},
		{name: "synthetic", env: stringPtr(syntheticGitToken), wantToken: syntheticGitToken},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			project := writeGitSourceProject(t)
			fake := installRecordingTransport(t)
			setTokenEnvironment(t, tc.env)
			chosenHost := "synthetic.invalid"
			setTokenHostEnvironment(t, &chosenHost)
			var result mcpserver.CallResult
			runMCPServe(t, project, func(server *mcpserver.Server) error {
				var err error
				result, err = server.Call(context.Background(), "pull", json.RawMessage(`{}`))
				return err
			})

			if result.OK {
				t.Fatal("MCP pull should fail against the synthetic transport")
			}
			call := fake.last(t)
			if got := basicAuthPassword(t, call.auth); got != tc.wantToken {
				t.Fatalf("MCP pull auth token = %q, want %q", got, tc.wantToken)
			}
			if strings.Contains(call.endpoint, syntheticGitToken) || strings.Contains(result.Error, syntheticGitToken) {
				t.Fatalf("synthetic token leaked into endpoint or MCP error: endpoint=%q error=%q", call.endpoint, result.Error)
			}
			if tc.wantToken != "" {
				assertTreeDoesNotContain(t, project, syntheticGitToken)
			}
		})
	}
}

func TestMCPEnvTokenDoesNotLeakIntoNonPullOperations(t *testing.T) {
	project := writeGitSourceProject(t)
	fake := installRecordingTransport(t)
	t.Setenv(gitTokenEnvVar, syntheticGitToken)
	chosenHost := "synthetic.invalid"
	setTokenHostEnvironment(t, &chosenHost)

	runMCPServe(t, project, func(server *mcpserver.Server) error {
		if result, err := server.Call(context.Background(), "sync", json.RawMessage(`{}`)); err != nil || result.OK {
			t.Fatalf("MCP sync before pull = %+v, err %v; want synthetic failure", result, err)
		}
		if got := basicAuthPassword(t, fake.last(t).auth); got != "" {
			t.Fatalf("MCP sync before pull used token %q, want none", got)
		}

		if result, err := server.Call(context.Background(), "pull", json.RawMessage(`{}`)); err != nil || result.OK {
			t.Fatalf("MCP pull = %+v, err %v; want synthetic failure", result, err)
		}
		if got := basicAuthPassword(t, fake.last(t).auth); got != syntheticGitToken {
			t.Fatalf("MCP pull auth token = %q, want %q", got, syntheticGitToken)
		}

		if result, err := server.Call(context.Background(), "sync", json.RawMessage(`{}`)); err != nil || result.OK {
			t.Fatalf("MCP sync after pull = %+v, err %v; want synthetic failure", result, err)
		}
		if got := basicAuthPassword(t, fake.last(t).auth); got != "" {
			t.Fatalf("MCP sync after pull used token %q, want none", got)
		}

		before := fake.count()
		if result, err := server.Call(context.Background(), "list_targets", json.RawMessage(`{}`)); err != nil {
			t.Fatalf("MCP list_targets call: %v", err)
		} else if result.OK {
			t.Fatal("MCP list_targets should fail while the synthetic transport is unreachable")
		}
		for _, call := range fake.since(before) {
			if got := basicAuthPassword(t, call.auth); got != "" {
				t.Fatalf("MCP list_targets used token %q, want none", got)
			}
		}
		return nil
	})
}

func runRootCommand(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatalf("get cwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir temp project: %v", err)
	}
	defer func() {
		if err := os.Chdir(oldWd); err != nil {
			t.Fatalf("restore cwd: %v", err)
		}
	}()

	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&out)
	rootCmd.SetArgs(args)
	defer func() {
		rootCmd.SetOut(os.Stdout)
		rootCmd.SetErr(os.Stderr)
		rootCmd.SetArgs(nil)
	}()

	execErr := rootCmd.Execute()
	return out.String(), execErr
}

func createLayerRepo(t *testing.T) string {
	t.Helper()
	bare := filepath.Join(t.TempDir(), "layer.git")
	gitfixture.InitBare(t, bare)

	work := t.TempDir()
	gitfixture.Init(t, work)
	gitfixture.Run(t, work, "config", "user.name", "Layer Fixture")
	gitfixture.Run(t, work, "config", "user.email", "layer@example.invalid")
	creedDir := filepath.Join(work, ".creed")
	if err := os.MkdirAll(creedDir, 0o755); err != nil {
		t.Fatalf("create layer .creed: %v", err)
	}
	manifest := "version: 1\ntargets: []\nskills: []\nconfig: []\n"
	if err := os.WriteFile(filepath.Join(creedDir, "manifest.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatalf("write layer manifest: %v", err)
	}
	gitfixture.Run(t, work, "add", ".")
	gitfixture.Run(t, work, "commit", "-m", "layer fixture")
	gitfixture.Run(t, work, "push", bare, "HEAD:refs/heads/main")
	return bare
}

func writeTwoHostProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	creedDir := filepath.Join(root, ".creed")
	if err := os.MkdirAll(creedDir, 0o755); err != nil {
		t.Fatalf("create .creed: %v", err)
	}
	manifest := `version: 1
source:
  type: layered
  path: .creed
  layers:
    - name: chosen
      type: git
      path: .creed
      remote: https://chosen.invalid/context.git
    - name: other
      type: git
      path: .creed
      remote: https://other.invalid/context.git
targets:
  - name: claude
    enabled: true
    output_dir: .
`
	if err := os.WriteFile(filepath.Join(creedDir, "manifest.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatalf("write two-host manifest: %v", err)
	}
	return root
}

func callsForHost(calls []transportCall, host string) []transportCall {
	matched := make([]transportCall, 0, len(calls))
	for _, call := range calls {
		if strings.Contains(call.endpoint, host) {
			matched = append(matched, call)
		}
	}
	return matched
}

func TestCLIPullDefaultTokenHostIsGitHubOnly(t *testing.T) {
	fake := installRecordingTransport(t)
	t.Setenv(gitTokenEnvVar, syntheticGitToken)
	setTokenHostEnvironment(t, nil)

	githubProject := writeGitSourceProjectWithRemote(t, "https://github.com/synthetic/context.git")
	if _, err := runRootCommand(t, githubProject, "pull"); err == nil {
		t.Fatal("pull should fail against the synthetic transport")
	}
	if got := basicAuthPassword(t, fake.last(t).auth); got != syntheticGitToken {
		t.Fatalf("default github.com pull auth token = %q, want %q", got, syntheticGitToken)
	}

	manifestProject := writeGitSourceProjectWithRemote(t, "https://manifest-only.invalid/context.git")
	if _, err := runRootCommand(t, manifestProject, "pull"); err == nil {
		t.Fatal("pull should fail against the synthetic transport")
	}
	if got := basicAuthPassword(t, fake.last(t).auth); got != "" {
		t.Fatalf("manifest-only host received token %q, want none", got)
	}
}

func TestCLITwoHostManifestScopesTokenToChosenHost(t *testing.T) {
	chosenRepo := createLayerRepo(t)
	otherRepo := createLayerRepo(t)
	project := writeTwoHostProject(t)
	fake := installRecordingTransportWithDelegate(t, gitfile.DefaultClient, map[string]string{
		"chosen.invalid": chosenRepo,
		"other.invalid":  otherRepo,
	})
	t.Setenv(gitTokenEnvVar, syntheticGitToken)
	chosenHost := "chosen.invalid"
	setTokenHostEnvironment(t, &chosenHost)

	out, err := runRootCommand(t, project, "pull", "--dry-run")
	if err != nil {
		t.Fatalf("two-host dry-run pull failed: %v\n%s", err, out)
	}
	chosenCalls := callsForHost(fake.since(0), "chosen.invalid")
	otherCalls := callsForHost(fake.since(0), "other.invalid")
	if len(chosenCalls) == 0 || len(otherCalls) == 0 {
		t.Fatalf("expected both hosts to be opened, got chosen=%d other=%d", len(chosenCalls), len(otherCalls))
	}
	for _, call := range chosenCalls {
		if got := basicAuthPassword(t, call.auth); got != syntheticGitToken {
			t.Fatalf("chosen host auth token = %q, want %q", got, syntheticGitToken)
		}
	}
	for _, call := range otherCalls {
		if got := basicAuthPassword(t, call.auth); got != "" {
			t.Fatalf("other host received token %q, want none", got)
		}
	}
	if strings.Contains(out, syntheticGitToken) {
		t.Fatalf("synthetic token leaked into output: %q", out)
	}
	assertTreeDoesNotContain(t, project, syntheticGitToken)
}

func TestMCPTwoHostManifestScopesTokenToChosenHost(t *testing.T) {
	chosenRepo := createLayerRepo(t)
	otherRepo := createLayerRepo(t)
	project := writeTwoHostProject(t)
	fake := installRecordingTransportWithDelegate(t, gitfile.DefaultClient, map[string]string{
		"chosen.invalid": chosenRepo,
		"other.invalid":  otherRepo,
	})
	t.Setenv(gitTokenEnvVar, syntheticGitToken)
	chosenHost := "chosen.invalid"
	setTokenHostEnvironment(t, &chosenHost)

	var result mcpserver.CallResult
	runMCPServe(t, project, func(server *mcpserver.Server) error {
		var err error
		result, err = server.Call(context.Background(), "pull", json.RawMessage(`{"dry_run": true}`))
		return err
	})
	if !result.OK {
		t.Fatalf("MCP two-host dry-run pull failed: %+v", result)
	}
	chosenCalls := callsForHost(fake.since(0), "chosen.invalid")
	otherCalls := callsForHost(fake.since(0), "other.invalid")
	if len(chosenCalls) == 0 || len(otherCalls) == 0 {
		t.Fatalf("expected both hosts to be opened, got chosen=%d other=%d", len(chosenCalls), len(otherCalls))
	}
	for _, call := range chosenCalls {
		if got := basicAuthPassword(t, call.auth); got != syntheticGitToken {
			t.Fatalf("chosen host auth token = %q, want %q", got, syntheticGitToken)
		}
	}
	for _, call := range otherCalls {
		if got := basicAuthPassword(t, call.auth); got != "" {
			t.Fatalf("other host received token %q, want none", got)
		}
	}
	if strings.Contains(result.Error, syntheticGitToken) {
		t.Fatalf("synthetic token leaked into MCP error: %q", result.Error)
	}
	assertTreeDoesNotContain(t, project, syntheticGitToken)
}

func stringPtr(value string) *string {
	return &value
}
