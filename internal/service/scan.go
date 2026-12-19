package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/techgodhq/creed/internal/domain"
)

// Rule IDs reported by Scan. The corpus is intentionally finite: it does not
// enumerate providers or validate live credentials.
const (
	// RuleAPIKeyShape matches an sk- prefixed credential-shaped token.
	RuleAPIKeyShape = "api_key_shape"
	// RuleBotTokenShape matches a digits-and-token bot credential shape.
	RuleBotTokenShape = "bot_token_shape"
	// RulePEMPrivateKeyBlock matches a private-key block BEGIN marker.
	RulePEMPrivateKeyBlock = "pem_private_key_block"
)

// ScanOptions controls a Scan operation. IncludeOutputs also scans the
// already-declared rendered output files that Creed would manage for enabled
// targets; it never recursively adopts arbitrary files under directory
// descriptors.
type ScanOptions struct {
	// IncludeOutputs includes enabled-target descriptor paths and previously
	// owned output paths in the scan.
	IncludeOutputs bool `json:"include_outputs,omitempty"`
}

// ScanFinding is one redacted scan hit. It never carries matched bytes,
// snippets, columns or PEM bodies.
type ScanFinding struct {
	// RuleID is the finite corpus rule that matched.
	RuleID string `json:"rule_id"`
	// Path is the slash-normalized project-relative path.
	Path string `json:"path"`
	// Line is the ascending 1-based line number.
	Line int `json:"line"`
}

// ScanResult is the canonical Scan result. Findings is always non-nil so the
// generated JSON surface emits [] rather than null.
type ScanResult struct {
	// Findings contains the deduplicated, deterministically sorted hits.
	Findings []ScanFinding `json:"findings"`
}

// PushScanOptions controls the opt-in scanned Push operation. RemoteURL
// overrides the manifest remote exactly as Push does. Scan/refusal has no
// bypass or force option.
type PushScanOptions struct {
	// RemoteURL optionally overrides the manifest source remote.
	RemoteURL string `json:"remote_url,omitempty"`
	// IncludeOutputs additionally scans enabled-target output inventory as a
	// refusal gate. Output bytes are never published.
	IncludeOutputs bool `json:"include_outputs,omitempty"`
}

// PushScanResult is the canonical PushScanned result. A refusal is a
// successfully computed outcome, not an operational error.
type PushScanResult struct {
	// Findings contains the redacted hits that refused the push.
	Findings []ScanFinding `json:"findings"`
	// Pushed reports that the sealed capture was delegated to the shared
	// publish path.
	Pushed bool `json:"pushed"`
	// Refused reports that findings blocked publication.
	Refused bool `json:"refused"`
}

// Scan enumerates the local canonical .creed tree, scans the captured regular
// files with the finite rule corpus, and returns redacted findings. It performs
// no writes, no git or network operations, and no script execution. With
// IncludeOutputs it also scans enabled-target descriptor paths and contained
// ownership-recorded outputs without adopting arbitrary files under directory
// descriptors.
func (s *Implementation) Scan(ctx context.Context, opts ScanOptions) (ScanResult, error) {
	result := ScanResult{Findings: []ScanFinding{}}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	capture, err := captureLocalSource(ctx, s.root)
	if err != nil {
		return result, err
	}
	defer capture.Close()

	files := make([]capturedFile, len(capture.files))
	copy(files, capture.files)
	if opts.IncludeOutputs {
		outputs, err := capture.captureOutputFiles(ctx)
		if err != nil {
			return result, err
		}
		files = append(files, outputs...)
	}
	findings, err := scanCapturedFiles(ctx, files)
	if err != nil {
		return result, err
	}
	result.Findings = findings
	return result, nil
}

// capturedFile is an owned byte copy of one regular file with its captured
// permission bits. Paths are slash-normalized and relative to the project root.
type capturedFile struct {
	rel  string
	data []byte
	mode fs.FileMode
}

// capturedDir records one directory that the sealed capture must recreate,
// including empty directories.
type capturedDir struct {
	rel  string
	mode fs.FileMode
}

// sourceCapture is an operation-local, immutable capture of the canonical
// .creed source tree. It is assembled by anchored no-follow reads before any
// git command. It is not a transactional filesystem snapshot: files modified
// while being read may yield the captured bytes, and later edits are excluded
// from the invocation that captured them.
type sourceCapture struct {
	root     *os.Root
	dirs     []capturedDir
	files    []capturedFile
	manifest []byte
	parsed   capturedManifest
}

// capturedManifest is the local-control manifest schema parsed from the exact
// captured manifest bytes. Publication decisions are frozen from this parse.
type capturedManifest struct {
	Version int              `yaml:"version"`
	Source  capturedSource   `yaml:"source"`
	Targets []capturedTarget `yaml:"targets"`
}

type capturedSource struct {
	Type     string          `yaml:"type"`
	Path     string          `yaml:"path"`
	Remote   string          `yaml:"remote"`
	Ref      string          `yaml:"ref"`
	Layers   []capturedLayer `yaml:"layers"`
	Overlays []capturedLayer `yaml:"overlays"`
}

type capturedLayer struct {
	Name   string `yaml:"name"`
	Type   string `yaml:"type"`
	Path   string `yaml:"path"`
	Remote string `yaml:"remote"`
	Ref    string `yaml:"ref"`
}

type capturedTarget struct {
	Name      string `yaml:"name"`
	Enabled   bool   `yaml:"enabled"`
	OutputDir string `yaml:"output_dir"`
}

// captureLocalSource captures the canonical .creed tree beneath rootDir.
// It rejects a symlinked project root, a symlinked or non-directory source
// root, symlinks at any component, nonregular entries and unreadable input.
func captureLocalSource(ctx context.Context, rootDir string) (*sourceCapture, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rootInfo, err := os.Lstat(rootDir)
	if err != nil {
		return nil, fmt.Errorf("stat project root: %w", err)
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("project root %q must not be a symlink", rootDir)
	}
	if !rootInfo.IsDir() {
		return nil, fmt.Errorf("project root %q must be a directory", rootDir)
	}
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return nil, fmt.Errorf("open project root: %w", err)
	}
	capture := &sourceCapture{root: root}
	if err := capture.walk(ctx, defaultSourceDir); err != nil {
		root.Close()
		return nil, err
	}
	for i := range capture.files {
		if capture.files[i].rel == defaultSourceDir+"/"+manifestName {
			capture.manifest = capture.files[i].data
			break
		}
	}
	if capture.manifest == nil {
		root.Close()
		return nil, fmt.Errorf("manifest not found at %s", filepath.Join(rootDir, defaultSourceDir, manifestName))
	}
	if err := yaml.Unmarshal(capture.manifest, &capture.parsed); err != nil {
		root.Close()
		return nil, fmt.Errorf("failed to parse manifest: %w", err)
	}
	return capture, nil
}

// Close releases the anchored project-root handle.
func (c *sourceCapture) Close() error {
	if c.root == nil {
		return nil
	}
	err := c.root.Close()
	c.root = nil
	return err
}

// walk records directory and regular-file inventory in deterministic order.
// It deliberately skips directories named .git exactly as the legacy Push copy
// path does.
func (c *sourceCapture) walk(ctx context.Context, rel string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir, err := c.root.Open(rel)
	if err != nil {
		return fmt.Errorf("open source directory %q: %w", rel, err)
	}
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil {
		return fmt.Errorf("stat source directory %q: %w", rel, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("source path %q must be a directory", rel)
	}
	c.dirs = append(c.dirs, capturedDir{rel: rel, mode: info.Mode().Perm()})
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return fmt.Errorf("read source directory %q: %w", rel, err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		child := path.Join(rel, entry.Name())
		entryType := entry.Type()
		switch {
		case entryType&os.ModeSymlink != 0:
			return fmt.Errorf("source entry %q must not be a symlink", child)
		case entry.IsDir():
			if entry.Name() == ".git" {
				continue
			}
			if err := c.walk(ctx, child); err != nil {
				return err
			}
		case entryType.IsRegular():
			if err := c.captureFile(ctx, child); err != nil {
				return err
			}
		default:
			return fmt.Errorf("source entry %q must be a regular file or directory", child)
		}
	}
	return nil
}

// captureFile opens one source file through the anchored root, verifies the
// opened handle is regular, and owns a copy of its read bytes.
func (c *sourceCapture) captureFile(ctx context.Context, rel string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	file, err := c.root.Open(rel)
	if err != nil {
		return fmt.Errorf("open source file %q: %w", rel, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("stat source file %q: %w", rel, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("source file %q must be regular", rel)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return fmt.Errorf("read source file %q: %w", rel, err)
	}
	c.files = append(c.files, capturedFile{rel: rel, data: data, mode: info.Mode().Perm()})
	return nil
}

// captureOutputFiles reads only enabled-target non-directory descriptor paths
// and contained already-owned output paths. Missing outputs are skipped;
// escaping or unsafe metadata fails closed. No output bytes enter the
// publication capture.
func (c *sourceCapture) captureOutputFiles(ctx context.Context) ([]capturedFile, error) {
	files := []capturedFile{}
	seen := map[string]struct{}{}
	for _, target := range c.parsed.Targets {
		if !target.Enabled {
			continue
		}
		definition, err := domain.LookupTarget(target.Name)
		if err != nil {
			return nil, fmt.Errorf("unknown enabled target %q in manifest: %w", target.Name, err)
		}
		outputDir, err := containedOutputDir(target.OutputDir)
		if err != nil {
			return nil, fmt.Errorf("target %q output_dir: %w", target.Name, err)
		}
		for _, descriptorPath := range definition.EmitPaths("") {
			if strings.HasSuffix(descriptorPath, "/") {
				// Directory descriptors are never recursively adopted.
				continue
			}
			rel := descriptorPath
			if outputDir != "." {
				rel = path.Join(outputDir, descriptorPath)
			}
			if err := c.captureProjectFile(ctx, rel, seen, &files); err != nil {
				return nil, err
			}
		}
		owned, err := c.ownedOutputPaths(target.Name)
		if err != nil {
			return nil, err
		}
		for _, rel := range owned {
			if err := c.captureProjectFile(ctx, rel, seen, &files); err != nil {
				return nil, err
			}
		}
	}
	return files, nil
}

// ownedOutputPaths reads one target's ownership metadata from the captured
// .creed tree and validates every recorded path.
func (c *sourceCapture) ownedOutputPaths(targetName string) ([]string, error) {
	ownershipRel := path.Join(defaultSourceDir, ".outputs", targetName+".json")
	var data []byte
	found := false
	for i := range c.files {
		if c.files[i].rel == ownershipRel {
			data = c.files[i].data
			found = true
			break
		}
	}
	if !found {
		return nil, nil
	}
	var raw []string
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode ownership manifest for target %q: %w", targetName, err)
	}
	paths := make([]string, 0, len(raw))
	for _, value := range raw {
		clean, err := containedOutputPath(value)
		if err != nil {
			return nil, fmt.Errorf("invalid ownership path %q for target %q: %w", value, targetName, err)
		}
		paths = append(paths, clean)
	}
	return paths, nil
}

// captureProjectFile reads one declared output file through the anchored root.
// A missing file is skipped; any other error, symlink or nonregular entry is
// returned so a symlink can never turn into a clean scan.
func (c *sourceCapture) captureProjectFile(ctx context.Context, rel string, seen map[string]struct{}, files *[]capturedFile) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	clean, err := containedOutputPath(rel)
	if err != nil {
		return err
	}
	if _, ok := seen[clean]; ok {
		return nil
	}
	info, err := c.root.Lstat(clean)
	if errors.Is(err, fs.ErrNotExist) {
		seen[clean] = struct{}{}
		return nil
	}
	if err != nil {
		return fmt.Errorf("stat output file %q: %w", clean, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("output file %q must not be a symlink", clean)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("output file %q must be a regular file", clean)
	}
	file, err := c.root.Open(clean)
	if err != nil {
		return fmt.Errorf("open output file %q: %w", clean, err)
	}
	defer file.Close()
	handleInfo, err := file.Stat()
	if err != nil {
		return fmt.Errorf("stat output file %q: %w", clean, err)
	}
	if !handleInfo.Mode().IsRegular() {
		return fmt.Errorf("output file %q must be a regular file", clean)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return fmt.Errorf("read output file %q: %w", clean, err)
	}
	seen[clean] = struct{}{}
	*files = append(*files, capturedFile{rel: clean, data: data, mode: handleInfo.Mode().Perm()})
	return nil
}

// containedOutputDir validates a target output_dir without opening it.
func containedOutputDir(dir string) (string, error) {
	if dir == "" || dir == "." {
		return ".", nil
	}
	if filepath.IsAbs(dir) {
		return "", fmt.Errorf("must be relative")
	}
	clean := filepath.Clean(filepath.FromSlash(dir))
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("must not escape the project root")
	}
	return filepath.ToSlash(clean), nil
}

// containedOutputPath validates a slash path that will be read relative to the
// project root.
func containedOutputPath(value string) (string, error) {
	if value == "" || filepath.IsAbs(value) {
		return "", fmt.Errorf("must be a non-empty relative path")
	}
	clean := filepath.Clean(filepath.FromSlash(value))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("must not escape the project root")
	}
	if !filepath.IsLocal(clean) {
		return "", fmt.Errorf("must be a local relative path")
	}
	return filepath.ToSlash(clean), nil
}

// materialize recreates the sealed capture beneath tmpDir/.creed after the
// remote .creed subtree has been removed. It never reads the live source tree.
func (c *sourceCapture) materialize(ctx context.Context, tmpDir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	creedDest := filepath.Join(tmpDir, defaultSourceDir)
	if err := os.RemoveAll(creedDest); err != nil {
		return fmt.Errorf("remove existing creed source: %w", err)
	}
	for _, dir := range c.dirs {
		if err := ctx.Err(); err != nil {
			return err
		}
		dest, err := containedDestination(tmpDir, dir.rel)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(dest, dir.mode); err != nil {
			return fmt.Errorf("create captured directory %q: %w", dir.rel, err)
		}
		if err := os.Chmod(dest, dir.mode); err != nil {
			return fmt.Errorf("set captured directory mode %q: %w", dir.rel, err)
		}
	}
	for _, file := range c.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		dest, err := containedDestination(tmpDir, file.rel)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return fmt.Errorf("create captured file parent %q: %w", file.rel, err)
		}
		handle, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, file.mode)
		if err != nil {
			return fmt.Errorf("create captured file %q: %w", file.rel, err)
		}
		if _, err := handle.Write(file.data); err != nil {
			handle.Close()
			return fmt.Errorf("write captured file %q: %w", file.rel, err)
		}
		if err := handle.Close(); err != nil {
			return fmt.Errorf("close captured file %q: %w", file.rel, err)
		}
		if err := os.Chmod(dest, file.mode); err != nil {
			return fmt.Errorf("set captured file mode %q: %w", file.rel, err)
		}
	}
	return nil
}

// containedDestination joins a validated capture-relative path beneath base.
func containedDestination(base, rel string) (string, error) {
	clean, err := containedOutputPath(rel)
	if err != nil {
		return "", fmt.Errorf("invalid captured path %q: %w", rel, err)
	}
	dest := filepath.Join(base, filepath.FromSlash(clean))
	prefix := filepath.Clean(base) + string(filepath.Separator)
	if dest != filepath.Clean(base) && !strings.HasPrefix(dest, prefix) {
		return "", fmt.Errorf("captured path %q escapes destination", rel)
	}
	return dest, nil
}

// scanCapturedFiles runs the finite corpus over captured buffers and returns
// deduplicated findings sorted by rule_id, path and line.
func scanCapturedFiles(ctx context.Context, files []capturedFile) ([]ScanFinding, error) {
	findings := []ScanFinding{}
	seen := map[string]struct{}{}
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		lines := splitScanLines(file.data)
		candidates := scanAPIShapes(lines, file.rel)
		candidates = append(candidates, scanBotShapes(lines, file.rel)...)
		candidates = append(candidates, scanPEMBlocks(lines, file.rel)...)
		for _, finding := range candidates {
			key := fmt.Sprintf("%s\x00%s\x00%d", finding.RuleID, finding.Path, finding.Line)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			findings = append(findings, finding)
		}
	}
	sort.Slice(findings, func(i, j int) bool {
		if findings[i].RuleID != findings[j].RuleID {
			return findings[i].RuleID < findings[j].RuleID
		}
		if findings[i].Path != findings[j].Path {
			return findings[i].Path < findings[j].Path
		}
		return findings[i].Line < findings[j].Line
	})
	return findings, nil
}

func splitScanLines(data []byte) []string {
	lines := strings.Split(string(data), "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	return lines
}

// isTokenByte reports whether b belongs to the finite corpus token alphabet.
func isTokenByte(b byte) bool {
	switch {
	case b >= 'a' && b <= 'z':
		return true
	case b >= 'A' && b <= 'Z':
		return true
	case b >= '0' && b <= '9':
		return true
	case b == '_' || b == '-':
		return true
	default:
		return false
	}
}

func isASCIIDigit(b byte) bool { return b >= '0' && b <= '9' }

// isAPIKeyPlaceholder reports an exact candidate-local placeholder suffix.
func isAPIKeyPlaceholder(suffix string) bool {
	switch suffix {
	case "REDACTED", "REPLACE_ME", "YOUR_API_KEY", "YOUR_BOT_TOKEN":
		return true
	default:
		return false
	}
}

// isBotTokenPlaceholder reports an exact candidate-local placeholder suffix.
func isBotTokenPlaceholder(suffix string) bool {
	switch suffix {
	case "REDACTED", "REPLACE_ME", "YOUR_API_KEY", "YOUR_BOT_TOKEN":
		return true
	default:
		return false
	}
}

// scanAPIShapes scans each line for maximal sk- tokens with 20-80 suffix bytes.
func scanAPIShapes(lines []string, rel string) []ScanFinding {
	findings := []ScanFinding{}
	for index, line := range lines {
		for i := 0; i+2 < len(line); i++ {
			if line[i] != 's' || line[i+1] != 'k' || line[i+2] != '-' {
				continue
			}
			if i > 0 && isTokenByte(line[i-1]) {
				continue
			}
			end := i
			for end < len(line) && isTokenByte(line[end]) {
				end++
			}
			token := line[i:end]
			suffix := token[3:]
			if isAPIKeyPlaceholder(suffix) {
				continue
			}
			if len(suffix) < 20 || len(suffix) > 80 {
				continue
			}
			findings = append(findings, ScanFinding{RuleID: RuleAPIKeyShape, Path: rel, Line: index + 1})
		}
	}
	return findings
}

// scanBotShapes scans each line for maximal digit-colon-suffix tokens.
func scanBotShapes(lines []string, rel string) []ScanFinding {
	findings := []ScanFinding{}
	for index, line := range lines {
		i := 0
		for i < len(line) {
			if !isASCIIDigit(line[i]) {
				i++
				continue
			}
			if i > 0 && isTokenByte(line[i-1]) {
				i++
				continue
			}
			digitsEnd := i
			for digitsEnd < len(line) && isASCIIDigit(line[digitsEnd]) {
				digitsEnd++
			}
			digitCount := digitsEnd - i
			if digitCount >= 6 && digitCount <= 12 && digitsEnd < len(line) && line[digitsEnd] == ':' {
				suffixEnd := digitsEnd + 1
				for suffixEnd < len(line) && isTokenByte(line[suffixEnd]) {
					suffixEnd++
				}
				suffix := line[digitsEnd+1 : suffixEnd]
				if len(suffix) >= 30 && len(suffix) <= 50 && !isBotTokenPlaceholder(suffix) {
					findings = append(findings, ScanFinding{RuleID: RuleBotTokenShape, Path: rel, Line: index + 1})
				}
			}
			i = digitsEnd
		}
	}
	return findings
}

// PEM delimiter fragments are assembled at runtime so the finite corpus
// constants do not themselves look like a committed key block to secret
// scanners.
const (
	pemBeginPrefix     = "-----BEGIN "
	pemEndPrefix       = "-----END "
	pemMarkerSuffix    = "-----"
	pemPrivateKeyLabel = "PRIVATE KEY"
	pemRSALabel        = "RSA PRIVATE KEY"
	pemECLabel         = "EC PRIVATE KEY"
	pemOpenSSHLabel    = "OPENSSH PRIVATE KEY"
)

func pemBeginMarker(label string) string { return pemBeginPrefix + label + pemMarkerSuffix }
func pemEndMarker(label string) string   { return pemEndPrefix + label + pemMarkerSuffix }

// pemLabels lists the finite supported private-key block labels.
var pemLabels = []struct {
	begin string
	end   string
}{
	{begin: pemBeginMarker(pemPrivateKeyLabel), end: pemEndMarker(pemPrivateKeyLabel)},
	{begin: pemBeginMarker(pemRSALabel), end: pemEndMarker(pemRSALabel)},
	{begin: pemBeginMarker(pemECLabel), end: pemEndMarker(pemECLabel)},
	{begin: pemBeginMarker(pemOpenSSHLabel), end: pemEndMarker(pemOpenSSHLabel)},
}

// scanPEMBlocks reports BEGIN markers for supported private-key labels. A
// matched block requires at least one nonblank body line; an unmatched BEGIN is
// reported unless its entire subsequent nonblank body is one exact placeholder.
func scanPEMBlocks(lines []string, rel string) []ScanFinding {
	findings := []ScanFinding{}
	for index := 0; index < len(lines); index++ {
		label := pemLabelForBegin(lines[index])
		if label == nil {
			continue
		}
		end := -1
		for next := index + 1; next < len(lines); next++ {
			if lines[next] == label.end {
				end = next
				break
			}
		}
		if end >= 0 {
			body := nonblankLines(lines[index+1 : end])
			if len(body) == 0 {
				index = end
				continue
			}
			if len(body) == 1 && isPEMPlaceholder(body[0]) {
				index = end
				continue
			}
			findings = append(findings, ScanFinding{RuleID: RulePEMPrivateKeyBlock, Path: rel, Line: index + 1})
			index = end
			continue
		}
		body := nonblankLines(lines[index+1:])
		if len(body) == 1 && isPEMPlaceholder(body[0]) {
			index = len(lines)
			continue
		}
		findings = append(findings, ScanFinding{RuleID: RulePEMPrivateKeyBlock, Path: rel, Line: index + 1})
		index = len(lines)
	}
	return findings
}

func pemLabelForBegin(line string) *struct {
	begin string
	end   string
} {
	for i := range pemLabels {
		if line == pemLabels[i].begin {
			return &pemLabels[i]
		}
	}
	return nil
}

func nonblankLines(lines []string) []string {
	result := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		result = append(result, line)
	}
	return result
}

func isPEMPlaceholder(line string) bool {
	switch line {
	case "REDACTED", "[REDACTED]", "<REDACTED>", "***":
		return true
	default:
		return false
	}
}
