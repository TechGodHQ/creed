package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/techgodhq/creed/internal/domain"
	"github.com/techgodhq/creed/internal/service"
	"github.com/techgodhq/creed/internal/usecase"
)

func TestListOperationsReturnsGeneratedCatalog(t *testing.T) {
	server := httptest.NewServer(NewHandler(&fakeService{}))
	defer server.Close()

	resp, err := http.Get(server.URL + "/v1/operations")
	if err != nil {
		t.Fatalf("GET operations: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var body struct {
		Operations []struct {
			OperationName string `json:"OperationName"`
			HTTPRoute     string `json:"HTTPRoute"`
		} `json:"operations"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(body.Operations) == 0 {
		t.Fatal("expected generated operations")
	}
	assertOperationRoute(t, body.Operations, "sync", "/v1/operations/sync")
	assertOperationRoute(t, body.Operations, "list_targets", "/v1/operations/list_targets")
}

func TestCallSyncDelegatesOptionsAndReturnsStructuredResult(t *testing.T) {
	svc := &fakeService{syncResult: &usecase.SyncResult{Targets: []usecase.TargetResult{{Target: "claude", FilesWritten: 1}}}}
	server := httptest.NewServer(NewHandler(svc))
	defer server.Close()

	resp, err := http.Post(server.URL+"/v1/operations/sync", "application/json", bytes.NewBufferString(`{"target":"claude","dry_run":true,"force":true}`))
	if err != nil {
		t.Fatalf("POST sync: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	if svc.syncOptions.Target != "claude" || !svc.syncOptions.DryRun || !svc.syncOptions.Force {
		t.Fatalf("sync options = %+v", svc.syncOptions)
	}

	var body struct {
		OK        bool                `json:"ok"`
		Operation string              `json:"operation"`
		Result    *usecase.SyncResult `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.OK || body.Operation != "sync" || body.Result == nil || len(body.Result.Targets) != 1 || body.Result.Targets[0].Target != "claude" {
		t.Fatalf("body = %+v", body)
	}
}

func TestCallListTargetsDelegatesAndReturnsTargets(t *testing.T) {
	svc := &fakeService{listTargetsResult: []domain.TargetInfo{{Name: "claude", DisplayName: "Claude", Enabled: true, OutputDir: "."}}}
	server := httptest.NewServer(NewHandler(svc))
	defer server.Close()

	resp, err := http.Post(server.URL+"/v1/operations/list_targets", "application/json", bytes.NewBufferString(`{}`))
	if err != nil {
		t.Fatalf("POST list_targets: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var body struct {
		OK        bool                `json:"ok"`
		Operation string              `json:"operation"`
		Result    []domain.TargetInfo `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.OK || body.Operation != "list_targets" || len(body.Result) != 1 || body.Result[0].Name != "claude" {
		t.Fatalf("body = %+v", body)
	}
}

func TestCallSyncServiceErrorReturnsStructuredEnvelope(t *testing.T) {
	svc := &fakeService{syncErr: errors.New("fixture missing manifest")}
	server := httptest.NewServer(NewHandler(svc))
	defer server.Close()

	resp, err := http.Post(server.URL+"/v1/operations/sync", "application/json", bytes.NewBufferString(`{}`))
	if err != nil {
		t.Fatalf("POST sync: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
	}

	var body struct {
		OK        bool   `json:"ok"`
		Operation string `json:"operation"`
		Error     string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.OK || body.Operation != "sync" || body.Error != "fixture missing manifest" {
		t.Fatalf("body = %+v, want structured sync error envelope", body)
	}
}

func TestCallListTargetsAcceptsEmptyBody(t *testing.T) {
	svc := &fakeService{listTargetsResult: []domain.TargetInfo{{Name: "claude", DisplayName: "Claude", Enabled: true, OutputDir: "."}}}
	server := httptest.NewServer(NewHandler(svc))
	defer server.Close()

	resp, err := http.Post(server.URL+"/v1/operations/list_targets", "application/json", nil)
	if err != nil {
		t.Fatalf("POST list_targets empty body: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
}

func TestCallScanReturnsRedactedResultEnvelope(t *testing.T) {
	svc := &fakeService{scanResult: service.ScanResult{Findings: []service.ScanFinding{{RuleID: service.RuleAPIKeyShape, Path: ".creed/config/project.md", Line: 4}}}}
	server := httptest.NewServer(NewHandler(svc))
	defer server.Close()

	resp, err := http.Post(server.URL+"/v1/operations/scan", "application/json", bytes.NewBufferString(`{"include_outputs":true}`))
	if err != nil {
		t.Fatalf("POST scan: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	if !svc.scanOptions.IncludeOutputs {
		t.Fatalf("scan options = %+v, want include_outputs", svc.scanOptions)
	}
	var body struct {
		OK        bool                `json:"ok"`
		Operation string              `json:"operation"`
		Result    *service.ScanResult `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.OK || body.Operation != "scan" || body.Result == nil || len(body.Result.Findings) != 1 || body.Result.Findings[0].RuleID != service.RuleAPIKeyShape {
		t.Fatalf("body = %+v, want scan findings envelope", body)
	}
}

func TestCallPushScannedRefusalIsSuccessEnvelope(t *testing.T) {
	svc := &fakeService{pushResult: service.PushScanResult{
		Findings: []service.ScanFinding{{RuleID: service.RuleBotTokenShape, Path: ".creed/config/project.md", Line: 2}},
		Refused:  true,
	}}
	server := httptest.NewServer(NewHandler(svc))
	defer server.Close()

	resp, err := http.Post(server.URL+"/v1/operations/push_scanned", "application/json", bytes.NewBufferString(`{"remote_url":"https://example.invalid/repo.git"}`))
	if err != nil {
		t.Fatalf("POST push_scanned: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	if svc.pushOptions.RemoteURL != "https://example.invalid/repo.git" {
		t.Fatalf("push options = %+v", svc.pushOptions)
	}
	var body struct {
		OK        bool                    `json:"ok"`
		Operation string                  `json:"operation"`
		Result    *service.PushScanResult `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.OK || body.Operation != "push_scanned" || body.Result == nil || !body.Result.Refused || body.Result.Pushed {
		t.Fatalf("body = %+v, want refused push_scanned success envelope", body)
	}
}

func TestCallScanServiceErrorReturnsStructuredEnvelope(t *testing.T) {
	svc := &fakeService{scanErr: errors.New("fixture unreadable source")}
	server := httptest.NewServer(NewHandler(svc))
	defer server.Close()

	resp, err := http.Post(server.URL+"/v1/operations/scan", "application/json", bytes.NewBufferString(`{}`))
	if err != nil {
		t.Fatalf("POST scan: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
	}
	var body struct {
		OK        bool   `json:"ok"`
		Operation string `json:"operation"`
		Error     string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.OK || body.Operation != "scan" || body.Error != "fixture unreadable source" {
		t.Fatalf("body = %+v, want scan error envelope", body)
	}
}

func TestUnsupportedOperationReturnsNotFound(t *testing.T) {
	server := httptest.NewServer(NewHandler(&fakeService{}))
	defer server.Close()

	resp, err := http.Post(server.URL+"/v1/operations/nope", "application/json", bytes.NewBufferString(`{}`))
	if err != nil {
		t.Fatalf("POST unsupported operation: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusNotFound)
	}
}

func assertOperationRoute(t *testing.T, operations []struct {
	OperationName string `json:"OperationName"`
	HTTPRoute     string `json:"HTTPRoute"`
}, name, route string) {
	t.Helper()
	for _, operation := range operations {
		if operation.OperationName == name {
			if operation.HTTPRoute != route {
				t.Fatalf("%s route = %q, want %q", name, operation.HTTPRoute, route)
			}
			return
		}
	}
	t.Fatalf("operation %s not found in catalog", name)
}

type fakeService struct {
	service.Service

	syncOptions usecase.SyncOptions
	syncResult  *usecase.SyncResult
	syncErr     error

	listTargetsResult []domain.TargetInfo

	scanOptions service.ScanOptions
	scanResult  service.ScanResult
	scanErr     error
	pushOptions service.PushScanOptions
	pushResult  service.PushScanResult
	pushScanErr error
}

func (f *fakeService) Scan(ctx context.Context, opts service.ScanOptions) (service.ScanResult, error) {
	f.scanOptions = opts
	if f.scanErr != nil {
		return service.ScanResult{}, f.scanErr
	}
	return f.scanResult, nil
}

func (f *fakeService) PushScanned(ctx context.Context, opts service.PushScanOptions) (service.PushScanResult, error) {
	f.pushOptions = opts
	if f.pushScanErr != nil {
		return service.PushScanResult{}, f.pushScanErr
	}
	return f.pushResult, nil
}

func (f *fakeService) Init(ctx context.Context, projectName string) error { return nil }

func (f *fakeService) Sync(ctx context.Context, opts usecase.SyncOptions) (*usecase.SyncResult, error) {
	f.syncOptions = opts
	if f.syncErr != nil {
		return nil, f.syncErr
	}
	if f.syncResult != nil {
		return f.syncResult, nil
	}
	return &usecase.SyncResult{}, nil
}

func (f *fakeService) AddSkill(ctx context.Context, name, sourcePath string) error { return nil }

func (f *fakeService) RemoveSkill(ctx context.Context, name string) error { return nil }

func (f *fakeService) ListSkills(ctx context.Context) ([]domain.SkillInfo, error) { return nil, nil }

func (f *fakeService) ListTargets(ctx context.Context) ([]domain.TargetInfo, error) {
	return f.listTargetsResult, nil
}

func (f *fakeService) EnableTarget(ctx context.Context, name string) error { return nil }

func (f *fakeService) DisableTarget(ctx context.Context, name string) error { return nil }

func (f *fakeService) Pull(ctx context.Context, opts usecase.PullOptions) (*usecase.SyncResult, error) {
	return &usecase.SyncResult{}, nil
}

func (f *fakeService) Push(ctx context.Context, remoteURL string) error { return nil }
