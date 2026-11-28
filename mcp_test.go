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

func TestServer_ReadyEndpoint(t *testing.T) {
	runner := &fakeRunner{
		results: map[string]fakeResult{
			"list": {out: []byte(`{"data":[
				{"id":"proj-b","title":"Ready P2","status":"open","priority":2,"issue_type":"task","assignee":"alice","labels":["surface:local-only"]},
				{"id":"proj-a","title":"Ready P1","status":"open","priority":1,"issue_type":"task","labels":["surface:local-only"]},
				{"id":"proj-c","title":"Blocked","status":"open","priority":0,"issue_type":"task","labels":["surface:local-only"],"dependencies":[{"issue_id":"proj-c","depends_on_id":"proj-a","type":"blocks"}]},
				{"id":"proj-d","title":"Cloud","status":"open","priority":1,"issue_type":"task","labels":["surface:local-only","verify:cloud-gated"]},
				{"id":"proj-e","title":"Closed","status":"closed","priority":0,"issue_type":"task"}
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

	// Filter by surface=local-only & assignee=unassigned -> only proj-a.
	req := httptest.NewRequest(http.MethodGet, "/api/projects/proj/ready?surface=local-only&assignee=unassigned", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /ready status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var got struct {
		Count int            `json:"count"`
		Data  []mcpIssueItem `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decoding /ready: %v", err)
	}
	if got.Count != 1 || len(got.Data) != 1 || got.Data[0].ID != "proj-a" {
		t.Errorf("/ready(local-only, unassigned) = %+v, want [proj-a]", got)
	}

	// Limit=1 across all ready local-only -> proj-a (sorted by priority ASC, id ASC).
	req = httptest.NewRequest(http.MethodGet, "/api/projects/proj/ready?surface=local-only&limit=1", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /ready?limit=1 status = %d, want 200", rec.Code)
	}
	got.Count, got.Data = 0, nil
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decoding /ready?limit=1: %v", err)
	}
	if got.Count != 1 || len(got.Data) != 1 || got.Data[0].ID != "proj-a" {
		t.Errorf("/ready?limit=1 = %+v, want [proj-a]", got)
	}

	// Invalid limit -> 400.
	req = httptest.NewRequest(http.MethodGet, "/api/projects/proj/ready?limit=-1", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("GET /ready?limit=-1 status = %d, want 400", rec.Code)
	}
}

func TestServer_SummaryEndpoint(t *testing.T) {
	wsRoot := t.TempDir()
	runner := &fakeRunner{
		results: map[string]fakeResult{
			"list": {out: []byte(`{"data":[
				{"id":"alpha-1","title":"Ready","status":"open","priority":1,"issue_type":"task"},
				{"id":"alpha-2","title":"Blocked","status":"open","priority":2,"issue_type":"task","dependencies":[{"issue_id":"alpha-2","depends_on_id":"alpha-1","type":"blocks"}]},
				{"id":"alpha-3","title":"Active","status":"in_progress","priority":1,"issue_type":"task"},
				{"id":"alpha-4","title":"Done","status":"closed","priority":1,"issue_type":"task"}
			],"schema_version":1}`)},
		},
	}
	wm := newWorkspaceManager(wsRoot, gcsLocation{Bucket: "test-bucket"}.ProjectURI, runner, time.Minute)
	// Warm-clone only "alpha"; leave "beta" uncached.
	if err := wm.Do(t.Context(), "alpha", func(string) error { return nil }); err != nil {
		t.Fatalf("warming alpha: %v", err)
	}

	srv := &server{
		baseGCSURI: "gs://test-bucket",
		catalog:    newProjectCatalog(&fakeLister{projects: []string{"alpha", "beta"}}, time.Minute),
		workspaces: wm,
		runner:     runner,
		github:     newGitHubSource(nil, "", time.Minute),
		uiDir:      t.TempDir(),
	}
	req := httptest.NewRequest(http.MethodGet, "/api/summary", nil)
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/summary status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}

	var got struct {
		GeneratedAt string                `json:"generated_at"`
		Projects    []projectSummaryEntry `json:"projects"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decoding /api/summary: %v", err)
	}
	if got.GeneratedAt == "" {
		t.Errorf("generated_at is empty")
	}
	if len(got.Projects) != 2 {
		t.Fatalf("len(projects) = %d, want 2 (%+v)", len(got.Projects), got.Projects)
	}
	alpha, beta := got.Projects[0], got.Projects[1]
	if alpha.ID != "alpha" || !alpha.Cached || alpha.Open != 3 || alpha.Ready != 1 || alpha.InProgress != 1 || alpha.Blocked != 1 {
		t.Errorf("alpha summary = %+v, want cached=true open=3 ready=1 in_progress=1 blocked=1", alpha)
	}
	if beta.ID != "beta" || beta.Cached {
		t.Errorf("beta summary = %+v, want cached=false", beta)
	}
}
