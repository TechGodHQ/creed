package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	mcpclient "github.com/mark3labs/mcp-go/client"
	mcplib "github.com/mark3labs/mcp-go/mcp"

	"github.com/techgodhq/creed/internal/domain"
	"github.com/techgodhq/creed/internal/service"
	"github.com/techgodhq/creed/internal/usecase"
)

func TestNewServerRegistersGeneratedTools(t *testing.T) {
	server := NewServer(&fakeService{})

	names := server.ToolNames()
	for _, want := range []string{"add_skill", "list_targets", "sync"} {
		if !contains(names, want) {
			t.Fatalf("expected tool %q in %v", want, names)
		}
	}

	var syncTool Tool
	for _, tool := range server.Tools() {
		if tool.Name == "sync" {
			syncTool = tool
		}
	}
	if !reflect.DeepEqual(syncTool.Params, []string{"target", "dry_run", "force"}) {
		t.Fatalf("sync params = %#v, want callable JSON params", syncTool.Params)
	}
	if server.MCPServer() == nil {
		t.Fatal("MCPServer() returned nil")
	}
}

func TestInProcessMCPListsGeneratedToolsAndCallsSync(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc := &fakeService{
		syncResult: &usecase.SyncResult{Targets: []usecase.TargetResult{{Target: "claude", FilesWritten: 1}}},
	}
	server := NewServer(svc)
	client, err := mcpclient.NewInProcessClient(server.MCPServer())
	if err != nil {
		t.Fatalf("NewInProcessClient: %v", err)
	}
	if err := client.Start(ctx); err != nil {
		t.Fatalf("client.Start: %v", err)
	}
	defer client.Close()

	initRequest := mcplib.InitializeRequest{}
	initRequest.Params.ProtocolVersion = mcplib.LATEST_PROTOCOL_VERSION
	initRequest.Params.ClientInfo = mcplib.Implementation{Name: "creed-test", Version: "0.1.0"}
	if _, err := client.Initialize(ctx, initRequest); err != nil {
		t.Fatalf("Initialize: %v", err)
	}

	toolsResult, err := client.ListTools(ctx, mcplib.ListToolsRequest{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	toolNames := make([]string, 0, len(toolsResult.Tools))
	for _, tool := range toolsResult.Tools {
		toolNames = append(toolNames, tool.Name)
	}
	for _, want := range []string{"add_skill", "list_targets", "sync"} {
		if !contains(toolNames, want) {
			t.Fatalf("expected MCP tool %q in %v", want, toolNames)
		}
	}

	callRequest := mcplib.CallToolRequest{}
	callRequest.Params.Name = "sync"
	callRequest.Params.Arguments = map[string]any{"target": "claude", "dry_run": true}
	callResult, err := client.CallTool(ctx, callRequest)
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if callResult.IsError {
		t.Fatalf("CallTool returned error result: %#v", callResult.StructuredContent)
	}
	structured, ok := callResult.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("structured content = %#v, want map", callResult.StructuredContent)
	}
	if structured["ok"] != true || structured["tool"] != "sync" || structured["operation"] != "sync" {
		t.Fatalf("structured content = %#v", structured)
	}
	if svc.syncOptions.Target != "claude" || !svc.syncOptions.DryRun {
		t.Fatalf("sync options = %#v", svc.syncOptions)
	}
}

func TestCallListTargetsReturnsStructuredJSON(t *testing.T) {
	svc := &fakeService{
		listTargetsResult: []domain.TargetInfo{
			{
				Name:        "aider",
				DisplayName: "Aider",
				Enabled:     false,
				OutputDir:   ".",
				EmitPaths:   []string{".aider.conf.yml", "CONVENTIONS.md"},
				Outputs: []domain.TargetOutput{
					{Path: ".aider.conf.yml", Kind: domain.OutputKindConfig, Format: "yaml"},
					{Path: "CONVENTIONS.md", Kind: domain.OutputKindContext, Format: "markdown"},
				},
			},
			{
				Name:        "claude",
				DisplayName: "Claude",
				Enabled:     true,
				OutputDir:   ".",
				EmitPaths:   []string{"CLAUDE.md", ".claude/skills"},
				Outputs: []domain.TargetOutput{
					{Path: "CLAUDE.md", Kind: domain.OutputKindContext, Format: "markdown"},
					{Path: ".claude/skills", Kind: domain.OutputKindSkillDir, Format: "markdown"},
				},
			},
			{
				Name:        "cursor",
				DisplayName: "Cursor",
				Enabled:     false,
				OutputDir:   ".",
				EmitPaths:   []string{".cursor/rules/"},
				Outputs: []domain.TargetOutput{
					{Path: ".cursor/rules/", Kind: domain.OutputKindSkillDir, Format: "markdown"},
				},
			},
		},
	}
	server := NewServer(svc)

	result, err := server.Call(context.Background(), "list_targets", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("Call returned transport error: %v", err)
	}
	if !result.OK || result.Tool != "list_targets" || result.Operation != "list_targets" {
		t.Fatalf("result = %#v, want ok list_targets response", result)
	}

	var targets []domain.TargetInfo
	if err := json.Unmarshal(result.Result, &targets); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	wantOutputs := map[string][]domain.TargetOutput{
		"aider": {
			{Path: ".aider.conf.yml", Kind: domain.OutputKindConfig, Format: "yaml"},
			{Path: "CONVENTIONS.md", Kind: domain.OutputKindContext, Format: "markdown"},
		},
		"claude": {
			{Path: "CLAUDE.md", Kind: domain.OutputKindContext, Format: "markdown"},
			{Path: ".claude/skills", Kind: domain.OutputKindSkillDir, Format: "markdown"},
		},
		"cursor": {{Path: ".cursor/rules/", Kind: domain.OutputKindSkillDir, Format: "markdown"}},
	}
	if len(targets) != len(wantOutputs) {
		t.Fatalf("targets = %#v, want %d descriptor-bearing targets", targets, len(wantOutputs))
	}
	for _, target := range targets {
		want, ok := wantOutputs[target.Name]
		if !ok {
			t.Fatalf("unexpected target %#v", target)
		}
		if !reflect.DeepEqual(target.Outputs, want) {
			t.Fatalf("target %s Outputs = %#v, want %#v", target.Name, target.Outputs, want)
		}
	}
}

func TestCallSyncDelegatesOptionsAndReturnsStructuredResult(t *testing.T) {
	svc := &fakeService{
		syncResult: &usecase.SyncResult{Targets: []usecase.TargetResult{{Target: "claude", FilesWritten: 1}}},
	}
	server := NewServer(svc)

	result, err := server.Call(context.Background(), "sync", json.RawMessage(`{"target":"claude","dry_run":true,"force":true}`))
	if err != nil {
		t.Fatalf("Call returned transport error: %v", err)
	}
	if !result.OK {
		t.Fatalf("result = %#v, want ok", result)
	}
	if svc.syncOptions.Target != "claude" || !svc.syncOptions.DryRun || !svc.syncOptions.Force {
		t.Fatalf("sync options = %#v", svc.syncOptions)
	}

	var syncResult usecase.SyncResult
	if err := json.Unmarshal(result.Result, &syncResult); err != nil {
		t.Fatalf("unmarshal sync result: %v", err)
	}
	if len(syncResult.Targets) != 1 || syncResult.Targets[0].FilesWritten != 1 {
		t.Fatalf("sync result = %#v", syncResult)
	}
}

func TestCallAddSkillDelegatesToService(t *testing.T) {
	svc := &fakeService{}
	server := NewServer(svc)

	result, err := server.Call(context.Background(), "add_skill", json.RawMessage(`{"name":"review","source_path":"skills/review.md"}`))
	if err != nil {
		t.Fatalf("Call returned transport error: %v", err)
	}
	if !result.OK {
		t.Fatalf("result = %#v, want ok", result)
	}
	if svc.addSkillName != "review" || svc.addSkillPath != "skills/review.md" {
		t.Fatalf("add skill call = (%q, %q)", svc.addSkillName, svc.addSkillPath)
	}
}

func TestCallScanReturnsRedactedFindings(t *testing.T) {
	svc := &fakeService{scanResult: service.ScanResult{Findings: []service.ScanFinding{{RuleID: service.RuleAPIKeyShape, Path: ".creed/config/project.md", Line: 4}}}}
	result, err := NewServer(svc).Call(context.Background(), "scan", json.RawMessage(`{"include_outputs":true}`))
	if err != nil {
		t.Fatalf("Call returned transport error: %v", err)
	}
	if !result.OK || result.Tool != "scan" || result.Operation != "scan" {
		t.Fatalf("result = %#v, want ok scan response", result)
	}
	if !svc.scanOptions.IncludeOutputs {
		t.Fatalf("scan options = %+v, want include_outputs", svc.scanOptions)
	}
	var findings service.ScanResult
	if err := json.Unmarshal(result.Result, &findings); err != nil {
		t.Fatalf("unmarshal scan result: %v", err)
	}
	if len(findings.Findings) != 1 || findings.Findings[0].RuleID != service.RuleAPIKeyShape {
		t.Fatalf("findings = %+v", findings)
	}
}

func TestCallPushScannedRefusalIsOK(t *testing.T) {
	svc := &fakeService{pushResult: service.PushScanResult{
		Findings: []service.ScanFinding{{RuleID: service.RuleBotTokenShape, Path: ".creed/config/project.md", Line: 2}},
		Refused:  true,
	}}
	result, err := NewServer(svc).Call(context.Background(), "push_scanned", json.RawMessage(`{"remote_url":"https://example.invalid/repo.git"}`))
	if err != nil {
		t.Fatalf("Call returned transport error: %v", err)
	}
	if !result.OK || result.Operation != "push_scanned" {
		t.Fatalf("result = %#v, want ok push_scanned response", result)
	}
	if svc.pushOptions.RemoteURL != "https://example.invalid/repo.git" {
		t.Fatalf("push options = %+v", svc.pushOptions)
	}
	var scanned service.PushScanResult
	if err := json.Unmarshal(result.Result, &scanned); err != nil {
		t.Fatalf("unmarshal push_scanned result: %v", err)
	}
	if !scanned.Refused || scanned.Pushed {
		t.Fatalf("push_scanned result = %+v, want refused", scanned)
	}
}

func TestCallScanServiceErrorIsStructured(t *testing.T) {
	result, err := NewServer(&fakeService{scanErr: errors.New("fixture unreadable source")}).Call(context.Background(), "scan", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("Call returned transport error: %v", err)
	}
	if result.OK || result.Operation != "scan" || result.Error != "fixture unreadable source" {
		t.Fatalf("result = %#v, want structured scan error", result)
	}
}

func TestCallReturnsStructuredServiceError(t *testing.T) {
	server := NewServer(&fakeService{syncErr: errors.New("fixture missing manifest")})

	result, err := server.Call(context.Background(), "sync", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("Call returned transport error: %v", err)
	}
	if result.OK || result.Operation != "sync" || result.Error != "fixture missing manifest" {
		t.Fatalf("result = %#v, want structured service error", result)
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

type fakeService struct {
	service.Service

	syncOptions usecase.SyncOptions
	syncResult  *usecase.SyncResult
	syncErr     error

	addSkillName string
	addSkillPath string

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

func (f *fakeService) AddSkill(ctx context.Context, name, sourcePath string) error {
	f.addSkillName = name
	f.addSkillPath = sourcePath
	return nil
}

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
