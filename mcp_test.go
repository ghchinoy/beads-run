package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func callMCP(t *testing.T, handler http.Handler, payload any) (int, map[string]any) {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshaling MCP request: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	var resp map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decoding MCP response (%d): %v\nbody: %s", rec.Code, err, rec.Body.String())
		}
	}
	return rec.Code, resp
}

func TestMCPEndpoint_ListToolsAndCallInfo(t *testing.T) {
	runner := &fakeRunner{
		results: map[string]fakeResult{
			"list": {out: []byte(`{"data":[
				{"id":"proj-1","title":"Ready local","status":"open","priority":1,"issue_type":"task","labels":["surface:local-only"]},
				{"id":"proj-2","title":"Blocked task","status":"open","priority":0,"issue_type":"task","labels":["surface:local-only"],"dependencies":[{"issue_id":"proj-2","depends_on_id":"proj-1","type":"blocks"}]},
				{"id":"proj-3","title":"Cloud verify","status":"open","priority":2,"issue_type":"task","labels":["surface:local-only","verify:cloud-gated"]},
				{"id":"proj-4","title":"Done","status":"closed","priority":1,"issue_type":"task"}
			],"schema_version":1}`)},
		},
	}
	srv := &server{
		baseGCSURI: "gs://test-bucket/beads",
		catalog:    newProjectCatalog(&fakeLister{projects: []string{"proj"}}, time.Minute),
		workspaces: newWorkspaceManager(t.TempDir(), gcsLocation{Bucket: "test-bucket", Prefix: "beads/"}.ProjectURI, runner, time.Minute),
		runner:     runner,
		github:     newGitHubSource(nil, "", time.Minute),
		uiDir:      t.TempDir(),
	}
	h := srv.routes()

	// 1. tools/list returns all 6 registered companion tools.
	code, resp := callMCP(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/list",
	})
	if code != http.StatusOK {
		t.Fatalf("POST /mcp tools/list status = %d, want 200 (resp=%v)", code, resp)
	}
	result, _ := resp["result"].(map[string]any)
	toolsRaw, _ := result["tools"].([]any)
	var gotTools []string
	for _, item := range toolsRaw {
		if m, ok := item.(map[string]any); ok {
			if name, ok := m["name"].(string); ok {
				gotTools = append(gotTools, name)
			}
		}
	}
	wantTools := []string{
		"beads_info",
		"beads_list_issues",
		"beads_list_projects",
		"beads_project_status",
		"beads_show_issue",
		"beads_sync_project",
	}
	if diff := cmp.Diff(wantTools, gotTools); diff != "" {
		t.Errorf("tools/list mismatch (-want +got):\n%s", diff)
	}

	// 2. beads_info returns service discovery metadata.
	code, resp = callMCP(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "beads_info",
			"arguments": map[string]any{},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("POST /mcp beads_info status = %d, want 200", code)
	}
	infoText := extractMCPToolText(t, resp)
	var info serviceInfo
	if err := json.Unmarshal([]byte(infoText), &info); err != nil {
		t.Fatalf("decoding beads_info text: %v", err)
	}
	if info.BaseGCSURI != "gs://test-bucket/beads" || !info.Capabilities.MCPHTTP {
		t.Errorf("beads_info = %+v, want base_gcs_uri=gs://test-bucket/beads and mcp_http=true", info)
	}

	// 3. beads_list_issues with ready_only=true and surface=local-only excludes blocked & closed & local-cloud-gated.
	code, resp = callMCP(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "beads_list_issues",
			"arguments": map[string]any{
				"project_id": "proj",
				"ready_only": true,
				"surface":    "local-only",
			},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("POST /mcp beads_list_issues status = %d, want 200", code)
	}
	listText := extractMCPToolText(t, resp)
	var listResp struct {
		Count  int            `json:"count"`
		Issues []mcpIssueItem `json:"issues"`
	}
	if err := json.Unmarshal([]byte(listText), &listResp); err != nil {
		t.Fatalf("decoding beads_list_issues text: %v", err)
	}
	if listResp.Count != 1 || len(listResp.Issues) != 1 || listResp.Issues[0].ID != "proj-1" {
		t.Errorf("ready_only+local-only = %+v, want only proj-1", listResp)
	}
}

func extractMCPToolText(t *testing.T, resp map[string]any) string {
	t.Helper()
	result, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("missing result in MCP response: %+v", resp)
	}
	content, ok := result["content"].([]any)
	if !ok || len(content) == 0 {
		t.Fatalf("missing content in MCP result: %+v", result)
	}
	first, ok := content[0].(map[string]any)
	if !ok {
		t.Fatalf("unexpected content item: %+v", content[0])
	}
	text, ok := first["text"].(string)
	if !ok {
		t.Fatalf("missing text in MCP content item: %+v", first)
	}
	return text
}

func TestClassifySurface(t *testing.T) {
	tests := []struct {
		name   string
		labels []string
		want   string
	}{
		{name: "empty", labels: nil, want: "unclassified"},
		{name: "local_only", labels: []string{"surface:local-only"}, want: "local-only"},
		{name: "local_cloud_gated", labels: []string{"surface:local-only", "verify:cloud-gated"}, want: "local-cloud-gated"},
		{name: "gcp_cpu", labels: []string{"surface:gcp-api-or-cpu"}, want: "gcp-api-or-cpu"},
		{name: "gcp_gpu", labels: []string{"surface:gcp-gpu-or-tpu"}, want: "gcp-gpu-or-tpu"},
		{name: "custom", labels: []string{"surface:edge"}, want: "edge"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifySurface(tc.labels); got != tc.want {
				t.Errorf("classifySurface(%v) = %q, want %q", tc.labels, got, tc.want)
			}
		})
	}
}
