package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"testing"

	mcplib "github.com/mark3labs/mcp-go/mcp"

	"github.com/techgodhq/creed/internal/service"
)

type httpRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type httpRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *httpRPCError   `json:"error"`
}

// newHTTPTestServer builds a real service over a fresh initialized project
// root so HTTP tool calls exercise the same code path as stdio clients.
func newHTTPTestServer(t *testing.T) *Server {
	t.Helper()
	svc := service.New(t.TempDir())
	if err := svc.Init(context.Background(), "http-demo"); err != nil {
		t.Fatalf("init fixture project: %v", err)
	}
	return NewServer(svc)
}

// parseRPCBody accepts either a plain JSON-RPC response or a single SSE frame.
func parseRPCBody(t *testing.T, raw []byte) httpRPCResponse {
	t.Helper()
	var response httpRPCResponse
	trimmed := bytes.TrimSpace(raw)
	if bytes.HasPrefix(trimmed, []byte("event:")) {
		for _, line := range bytes.Split(trimmed, []byte("\n")) {
			line = bytes.TrimSpace(line)
			if bytes.HasPrefix(line, []byte("data:")) {
				payload := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
				if err := json.Unmarshal(payload, &response); err != nil {
					t.Fatalf("parse SSE JSON-RPC payload %q: %v", payload, err)
				}
				return response
			}
		}
		t.Fatalf("SSE response carried no data frame: %q", raw)
	}
	if err := json.Unmarshal(trimmed, &response); err != nil {
		t.Fatalf("parse JSON-RPC response %q: %v", raw, err)
	}
	return response
}

func postRPC(t *testing.T, baseURL, path, sessionID, origin string, payload any) (*http.Response, httpRPCResponse, []byte) {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal JSON-RPC payload: %v", err)
	}
	request, err := http.NewRequest(http.MethodPost, baseURL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("build JSON-RPC request: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	if sessionID != "" {
		request.Header.Set("Mcp-Session-Id", sessionID)
	}
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("send JSON-RPC request: %v", err)
	}
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		response.Body.Close()
		t.Fatalf("read JSON-RPC response: %v", err)
	}
	response.Body.Close()
	if len(bytes.TrimSpace(raw)) == 0 {
		return response, httpRPCResponse{}, raw
	}
	return response, parseRPCBody(t, raw), raw
}

func initializePayload(id int) map[string]any {
	return map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": mcplib.LATEST_PROTOCOL_VERSION,
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "creed-http-test", "version": "0.1.0"},
		},
	}
}

func initializeHTTPSession(t *testing.T, baseURL, origin string) string {
	t.Helper()
	response, rpc, raw := postRPC(t, baseURL, "/mcp", "", origin, initializePayload(1))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("initialize status = %d, want 200: %s", response.StatusCode, raw)
	}
	if rpc.Error != nil {
		t.Fatalf("initialize returned JSON-RPC error: %+v", rpc.Error)
	}
	return response.Header.Get("Mcp-Session-Id")
}

func TestHTTPHandlerServesSameToolsAsStdio(t *testing.T) {
	server := newHTTPTestServer(t)
	ts := httptest.NewServer(server.HTTPHandler(nil))
	defer ts.Close()

	sessionID := initializeHTTPSession(t, ts.URL, "")
	if sessionID == "" {
		t.Fatal("initialize did not return an Mcp-Session-Id header")
	}

	response, _, raw := postRPC(t, ts.URL, "/mcp", sessionID, "", map[string]any{
		"jsonrpc": "2.0",
		"method":  "notifications/initialized",
	})
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("notifications/initialized status = %d, want 202: %s", response.StatusCode, raw)
	}

	response, rpc, raw := postRPC(t, ts.URL, "/mcp", sessionID, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/list",
	})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("tools/list status = %d, want 200: %s", response.StatusCode, raw)
	}
	if rpc.Error != nil {
		t.Fatalf("tools/list returned JSON-RPC error: %+v", rpc.Error)
	}
	var list struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(rpc.Result, &list); err != nil {
		t.Fatalf("decode tools/list result: %v", err)
	}
	got := make([]string, 0, len(list.Tools))
	for _, tool := range list.Tools {
		got = append(got, tool.Name)
	}
	sort.Strings(got)
	want := server.ToolNames()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("HTTP tools/list = %v, want stdio tool set %v", got, want)
	}

	for id, toolName := range map[int]string{3: "list_skills", 4: "validate"} {
		response, rpc, raw = postRPC(t, ts.URL, "/mcp", sessionID, "", map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      toolName,
				"arguments": map[string]any{},
			},
		})
		if response.StatusCode != http.StatusOK {
			t.Fatalf("tools/call %s status = %d, want 200: %s", toolName, response.StatusCode, raw)
		}
		if rpc.Error != nil {
			t.Fatalf("tools/call %s returned JSON-RPC error: %+v", toolName, rpc.Error)
		}
		var result struct {
			IsError bool `json:"isError"`
		}
		if err := json.Unmarshal(rpc.Result, &result); err != nil {
			t.Fatalf("decode tools/call %s result: %v", toolName, err)
		}
		if result.IsError {
			t.Fatalf("tools/call %s reported a tool error: %s", toolName, raw)
		}
	}
}

func TestHTTPHandlerRejectsPresentedOriginByDefault(t *testing.T) {
	server := newHTTPTestServer(t)
	ts := httptest.NewServer(server.HTTPHandler(nil))
	defer ts.Close()

	response, rpc, raw := postRPC(t, ts.URL, "/mcp", "", "https://evil.example", initializePayload(1))
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("initialize with Origin status = %d, want 403: %s", response.StatusCode, raw)
	}
	if rpc.Error == nil || rpc.Error.Code != -32600 {
		t.Fatalf("Origin rejection body = %s, want JSON-RPC error -32600", raw)
	}

	response, _, raw = postRPC(t, ts.URL, "/mcp", "", "https://evil.example", map[string]any{
		"jsonrpc": "2.0",
		"method":  "notifications/initialized",
	})
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("notification with Origin status = %d, want 403: %s", response.StatusCode, raw)
	}
}

func TestHTTPHandlerAllowsConfiguredOrigin(t *testing.T) {
	server := newHTTPTestServer(t)
	ts := httptest.NewServer(server.HTTPHandler([]string{"https://allowed.example"}))
	defer ts.Close()

	sessionID := initializeHTTPSession(t, ts.URL, "https://allowed.example")
	if sessionID == "" {
		t.Fatal("allowlisted origin initialize did not return an Mcp-Session-Id header")
	}

	response, _, raw := postRPC(t, ts.URL, "/mcp", "", "https://other.example", initializePayload(2))
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("unlisted Origin status = %d, want 403: %s", response.StatusCode, raw)
	}
}

func TestHTTPHandlerServesOnlyMCPPath(t *testing.T) {
	server := newHTTPTestServer(t)
	ts := httptest.NewServer(server.HTTPHandler(nil))
	defer ts.Close()

	response, err := http.Get(ts.URL + "/other")
	if err != nil {
		t.Fatalf("GET /other: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /other status = %d, want 404", response.StatusCode)
	}
}
