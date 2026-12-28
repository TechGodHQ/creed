package service

import (
	"context"
	"fmt"
)

// PushScanned captures the local canonical .creed source once, rejects
// layered sources, scans the exact captured bytes with the finite corpus, and
// delegates the frozen capture to the shared private publish path only when
// clean. A hit refuses the push with zero git commands. Later edits to the live
// tree are intentionally excluded from the invocation that captured the bytes.
func (s *Implementation) PushScanned(ctx context.Context, opts PushScanOptions) (PushScanResult, error) {
	result := PushScanResult{Findings: []ScanFinding{}}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	capture, err := captureLocalSource(ctx, s.root)
	if err != nil {
		return result, err
	}
	defer capture.Close()

	manifest := capture.parsed
	if manifest.Source.Type == "layered" || len(manifest.Source.Layers) > 0 || len(manifest.Source.Overlays) > 0 {
		return result, fmt.Errorf("push is not supported for layered sources; update the shared repository through a pull request")
	}
	remoteURL := opts.RemoteURL
	if remoteURL == "" {
		remoteURL = manifest.Source.Remote
	}
	if remoteURL == "" {
		return result, fmt.Errorf("remote URL is required")
	}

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
	if len(findings) > 0 {
		result.Refused = true
		return result, nil
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := s.pushExecution(ctx, remoteURL, "", capture.materialize); err != nil {
		return result, err
	}
	result.Pushed = true
	return result, nil
}
