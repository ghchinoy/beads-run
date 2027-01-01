package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ghchinoy/mcpkit/netsec"
	"github.com/ghchinoy/mcpkit/telemetry"
	"github.com/ghchinoy/mcpkit/transport"
	"github.com/google/go-cmp/cmp"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func callMCP(t *testing.T, handler http.Handler, payload any) (int, map[string]any) {
	t.Helper()
	code, _, resp := callMCPWithHeaders(t, handler, payload, nil)
	return code, resp
}

func callMCPWithHeaders(t *testing.T, handler http.Handler, payload any, headers map[string]string) (int, http.Header, map[string]any) {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshaling MCP request: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	var resp map[string]any
	if rec.Body.Len() > 0 {
		resp = decodeMCPHTTPResponse(t, rec.Code, rec.Header().Get("Content-Type"), rec.Body.Bytes())
	}
	return rec.Code, rec.Header(), resp
}

// decodeMCPHTTPResponse parses either an SSE-framed Streamable HTTP response
// ("text/event-stream" with "data: {...}" lines) or a plain JSON response.
func decodeMCPHTTPResponse(t *testing.T, status int, contentType string, body []byte) map[string]any {
	t.Helper()
	var payload []byte
	if strings.HasPrefix(contentType, "text/event-stream") {
		scanner := bufio.NewScanner(bytes.NewReader(body))
		scanner.Buffer(make([]byte, 0, 64*1024), 4<<20)
		var dataLines []string
		for scanner.Scan() {
			line := scanner.Text()
			if data, ok := strings.CutPrefix(line, "data:"); ok {
				dataLines = append(dataLines, strings.TrimSpace(data))
			}
		}
		if err := scanner.Err(); err != nil {
			t.Fatalf("scanning SSE MCP response (%d): %v", status, err)
		}
		if len(dataLines) == 0 {
			t.Fatalf("no SSE data frame in MCP response (%d)\nbody: %s", status, string(body))
		}
		payload = []byte(strings.Join(dataLines, "\n"))
	} else {
		payload = body
	}
	var resp map[string]any
	if err := json.Unmarshal(payload, &resp); err != nil {
		t.Fatalf("decoding MCP response (%d, %q): %v\nbody: %s", status, contentType, err, string(body))
	}
	return resp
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

func TestServer_SingletonMCPServer(t *testing.T) {
	srv := &server{
		baseGCSURI: "gs://test-bucket/beads",
		uiDir:      t.TempDir(),
	}

	first := srv.singletonMCPServer()
	if first == nil {
		t.Fatal("singletonMCPServer() returned nil")
	}

	var wg sync.WaitGroup
	results := make([]*mcp.Server, 8)
	for i := range results {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = srv.singletonMCPServer()
		}(i)
	}
	wg.Wait()

	for i, got := range results {
		if got != first {
			t.Fatalf("concurrent singletonMCPServer()[%d] = %p, want %p", i, got, first)
		}
	}

	// Verify startup-initialized mcpServer is also reused verbatim.
	explicit := srv.newMCPServer()
	srv2 := &server{mcpServer: explicit}
	if got := srv2.singletonMCPServer(); got != explicit {
		t.Fatalf("singletonMCPServer() with pre-set mcpServer = %p, want %p", got, explicit)
	}
}

func TestMCP_UserTokenContextIsolation(t *testing.T) {
	const (
		aliceToken = "ghp_AliceSecretToken1234567890123456"
		bobToken   = "ghp_BobSecretToken987654321098765432"
	)

	gh := newGitHubSource(nil, "", time.Minute)
	gh.client = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			auth := r.Header.Get("Authorization")
			switch auth {
			case "Bearer " + aliceToken:
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"id":"alice-1","title":"Alice private","status":"open","priority":1,"issue_type":"task"}` + "\n")),
				}, nil
			case "Bearer " + bobToken:
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"id":"bob-1","title":"Bob private","status":"open","priority":1,"issue_type":"task"}` + "\n")),
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("not found")),
				}, nil
			}
		}),
	}

	var logBuf bytes.Buffer
	logger := wrapRedactingLogger(telemetry.NewCloudLoggingLogger(&logBuf, slog.LevelInfo))
	srv := &server{
		baseGCSURI: "gs://test-bucket/beads",
		github:     gh,
		uiDir:      t.TempDir(),
		logger:     logger,
	}
	srv.mcpServer = srv.newMCPServer()
	h := srv.routes()

	tests := []struct {
		name             string
		token            string
		wantIssueID      string
		wantCacheControl string
		wantToolError    bool
	}{
		{
			name:             "alice_token_sees_alice_repo",
			token:            aliceToken,
			wantIssueID:      "alice-1",
			wantCacheControl: "private, no-store",
		},
		{
			name:             "bob_token_sees_bob_repo",
			token:            bobToken,
			wantIssueID:      "bob-1",
			wantCacheControl: "private, no-store",
		},
		{
			name:             "no_token_cannot_read_private_cache",
			token:            "",
			wantCacheControl: "no-cache, no-transform",
			wantToolError:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var headers map[string]string
			if tc.token != "" {
				headers = map[string]string{userTokenHeader: tc.token}
			}
			code, respHeaders, resp := callMCPWithHeaders(t, h, map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"method":  "tools/call",
				"params": map[string]any{
					"name": "beads_list_issues",
					"arguments": map[string]any{
						"project_id": "gh:acme:private-repo",
					},
				},
			}, headers)
			if code != http.StatusOK {
				t.Fatalf("POST /mcp status = %d, want 200 (resp=%v)", code, resp)
			}
			if got := respHeaders.Get("Cache-Control"); got != tc.wantCacheControl {
				t.Errorf("Cache-Control = %q, want %q", got, tc.wantCacheControl)
			}
			result, _ := resp["result"].(map[string]any)
			isErr, _ := result["isError"].(bool)
			if isErr != tc.wantToolError {
				t.Fatalf("result.isError = %v, want %v (resp=%+v)", isErr, tc.wantToolError, resp)
			}
			if tc.wantToolError {
				return
			}
			var listResp struct {
				Issues []mcpIssueItem `json:"issues"`
			}
			if err := json.Unmarshal([]byte(extractMCPToolText(t, resp)), &listResp); err != nil {
				t.Fatalf("decoding issues: %v", err)
			}
			if len(listResp.Issues) != 1 || listResp.Issues[0].ID != tc.wantIssueID {
				t.Errorf("issues = %+v, want [%s]", listResp.Issues, tc.wantIssueID)
			}
		})
	}

	// Concurrent isolation check across Alice and Bob.
	var wg sync.WaitGroup
	errs := make(chan error, 10)
	for i := range 10 {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			token, wantID := aliceToken, "alice-1"
			if n%2 == 1 {
				token, wantID = bobToken, "bob-1"
			}
			body, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      n + 10,
				"method":  "tools/call",
				"params": map[string]any{
					"name": "beads_list_issues",
					"arguments": map[string]any{
						"project_id": "gh:acme:private-repo",
					},
				},
			})
			req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			req.Header.Set(userTokenHeader, token)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), wantID) {
				errs <- errors.New("unexpected concurrent response for " + wantID + ": " + rec.Body.String())
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}

	// Ensure neither caller token leaked into structured logs.
	logs := logBuf.String()
	if strings.Contains(logs, aliceToken) || strings.Contains(logs, bobToken) {
		t.Errorf("caller GitHub token leaked into logs: %s", logs)
	}
}

func TestTelemetry_Redaction(t *testing.T) {
	const (
		runtimeSecret = "github_pat_11ABCDEF_runtime_secret_value"
		ghpToken      = "ghp_0123456789abcdefABCDEF0123456789"
		ghoToken      = "gho_0123456789abcdefABCDEF0123456789"
	)

	tests := []struct {
		name      string
		logFn     func(*slog.Logger)
		forbidden []string
	}{
		{
			name: "runtime_github_token_literal_in_msg_and_error",
			logFn: func(l *slog.Logger) {
				l.Error("fetch failed with "+runtimeSecret, "error", errors.New("upstream rejected "+runtimeSecret))
			},
			forbidden: []string{runtimeSecret},
		},
		{
			name: "ghp_and_gho_pat_patterns",
			logFn: func(l *slog.Logger) {
				l.Info("saw pat "+ghpToken, "detail", "token="+ghoToken)
			},
			forbidden: []string{ghpToken, ghoToken},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := wrapRedactingLogger(telemetry.NewCloudLoggingLogger(&buf, slog.LevelInfo), runtimeSecret)
			tc.logFn(logger)

			raw := buf.String()
			for _, secret := range tc.forbidden {
				if strings.Contains(raw, secret) {
					t.Errorf("secret %q leaked into log output: %s", secret, raw)
				}
			}
			if !strings.Contains(raw, telemetry.RedactedValue) {
				t.Errorf("expected %q placeholder in log output: %s", telemetry.RedactedValue, raw)
			}

			var rec map[string]any
			if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &rec); err != nil {
				t.Fatalf("decoding Cloud Logging JSON line: %v\nraw: %s", err, raw)
			}
			if _, ok := rec["severity"].(string); !ok {
				t.Errorf("missing Cloud Logging 'severity' field: %+v", rec)
			}
			if _, ok := rec["message"].(string); !ok {
				t.Errorf("missing Cloud Logging 'message' field: %+v", rec)
			}
		})
	}
}

func TestMCP_TelemetryAndRecoveryMiddleware(t *testing.T) {
	var buf bytes.Buffer
	logger := wrapRedactingLogger(telemetry.NewCloudLoggingLogger(&buf, slog.LevelInfo))

	runner := &fakeRunner{
		results: map[string]fakeResult{
			"list": {out: []byte(`{"data":[{"id":"proj-1","title":"Ready","status":"open","priority":1,"issue_type":"task"}],"schema_version":1}`)},
		},
	}
	srv := &server{
		baseGCSURI: "gs://test-bucket/beads",
		catalog:    newProjectCatalog(&fakeLister{projects: []string{"proj"}}, time.Minute),
		workspaces: newWorkspaceManager(t.TempDir(), gcsLocation{Bucket: "test-bucket", Prefix: "beads/"}.ProjectURI, runner, time.Minute),
		runner:     runner,
		github:     newGitHubSource(nil, "", time.Minute),
		uiDir:      t.TempDir(),
		logger:     logger,
	}
	srv.mcpServer = srv.newMCPServer()

	// Register a temporary panicking tool on the singleton to verify RecoveryMiddleware.
	mcp.AddTool(srv.mcpServer, &mcp.Tool{
		Name:        "test_panic_tool",
		Description: "Triggers a panic to verify RecoveryMiddleware.",
	}, func(context.Context, *mcp.CallToolRequest, mcpEmptyInput) (*mcp.CallToolResult, any, error) {
		panic("boom secret internal state")
	})

	h := srv.routes()

	// 1. Normal tool call emits canonical mcp_request_completed with tool & project_id.
	code, _ := callMCP(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "beads_list_issues",
			"arguments": map[string]any{
				"project_id": "proj",
			},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("POST /mcp beads_list_issues status = %d, want 200", code)
	}

	var completed map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("decoding log line %q: %v", line, err)
		}
		if m["event"] == "mcp_request_completed" {
			completed = m
		}
	}
	if completed == nil {
		t.Fatalf("expected mcp_request_completed log event, got:\n%s", buf.String())
	}
	gotFields := map[string]any{
		"event":      completed["event"],
		"transport":  completed["transport"],
		"tool":       completed["tool"],
		"project_id": completed["project_id"],
		"ok":         completed["ok"],
	}
	wantFields := map[string]any{
		"event":      "mcp_request_completed",
		"transport":  telemetry.TransportStreamableHTTP,
		"tool":       "beads_list_issues",
		"project_id": "proj",
		"ok":         true,
	}
	if diff := cmp.Diff(wantFields, gotFields); diff != "" {
		t.Errorf("canonical telemetry log fields mismatch (-want +got):\n%s", diff)
	}

	// 2. Panicking tool is caught by RecoveryMiddleware and emits sanitized error + panic log.
	buf.Reset()
	code, resp := callMCP(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "test_panic_tool",
			"arguments": map[string]any{},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("POST /mcp test_panic_tool status = %d, want 200", code)
	}
	rawResp, _ := json.Marshal(resp)
	if strings.Contains(string(rawResp), "boom secret internal state") {
		t.Errorf("raw panic message leaked to MCP client: %s", string(rawResp))
	}
	if !strings.Contains(buf.String(), `"event":"mcp_handler_panic"`) {
		t.Errorf("expected mcp_handler_panic log entry, got:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), `"event":"mcp_request_completed"`) || !strings.Contains(buf.String(), `"is_error":true`) {
		t.Errorf("expected mcp_request_completed with is_error=true after panic, got:\n%s", buf.String())
	}
}

func TestMCP_IngressHardening(t *testing.T) {
	t.Run("max_body_bytes_rejects_oversized_payload", func(t *testing.T) {
		srv := &server{
			baseGCSURI:      "gs://test-bucket/beads",
			uiDir:           t.TempDir(),
			mcpMaxBodyBytes: 128,
		}
		h := srv.routes()

		oversized := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"pad":"` + strings.Repeat("a", 256) + `"}}`
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(oversized))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("oversized POST /mcp status = %d, want 413 (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("get_sets_x_accel_buffering_no", func(t *testing.T) {
		srv := &server{
			baseGCSURI: "gs://test-bucket/beads",
			uiDir:      t.TempDir(),
		}
		h := srv.routes()

		// GET /mcp with MCP-Protocol-Version routes to stateless Streamable HTTP,
		// which returns 405 immediately after Multiplexer sets X-Accel-Buffering: no.
		req := httptest.NewRequest(http.MethodGet, "/mcp", nil)
		req.Header.Set("MCP-Protocol-Version", "2025-11-25")
		req.Header.Set("Accept", "text/event-stream")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if got := rec.Header().Get("X-Accel-Buffering"); got != "no" {
			t.Errorf("GET /mcp X-Accel-Buffering = %q, want %q", got, "no")
		}
	})

	t.Run("rate_limiter_enforces_429_and_retry_after", func(t *testing.T) {
		srv := &server{
			baseGCSURI: "gs://test-bucket/beads",
			uiDir:      t.TempDir(),
			mcpLimiter: netsec.NewIPRateLimiter(0, 2, 16),
		}
		h := srv.routes()

		payload := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}
		headers := map[string]string{"X-Forwarded-For": "203.0.113.10"}

		for i := range 2 {
			code, _, _ := callMCPWithHeaders(t, h, payload, headers)
			if code != http.StatusOK {
				t.Fatalf("request %d status = %d, want 200", i+1, code)
			}
		}

		// 3rd request from the same IP exceeds burst=2 -> 429 with Retry-After.
		body, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("X-Forwarded-For", "203.0.113.10")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusTooManyRequests {
			t.Errorf("3rd request status = %d, want 429 (body=%s)", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Retry-After"); got != "5" {
			t.Errorf("429 Retry-After = %q, want %q", got, "5")
		}
	})
}

func TestNewHTTPServer_Config(t *testing.T) {
	srv := transport.NewHTTPServer(":8080", http.NewServeMux())
	got := map[string]any{
		"addr":                srv.Addr,
		"read_header_timeout": srv.ReadHeaderTimeout,
		"read_timeout":        srv.ReadTimeout,
		"write_timeout":       srv.WriteTimeout,
		"idle_timeout":        srv.IdleTimeout,
		"max_header_bytes":    srv.MaxHeaderBytes,
	}
	want := map[string]any{
		"addr":                ":8080",
		"read_header_timeout": 10 * time.Second,
		"read_timeout":        time.Duration(0),
		"write_timeout":       time.Duration(0),
		"idle_timeout":        120 * time.Second,
		"max_header_bytes":    transport.DefaultMaxHeaderBytes,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("transport.NewHTTPServer config mismatch (-want +got):\n%s", diff)
	}
}

func connectInMemoryMCPClient(t *testing.T, srv *server) *mcp.ClientSession {
	t.Helper()
	ct, st := mcp.NewInMemoryTransports()
	mcpSrv := srv.singletonMCPServer()

	ctx := t.Context()
	serverSession, err := mcpSrv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("mcpSrv.Connect: %v", err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	clientSession, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client.Connect: %v", err)
	}
	t.Cleanup(func() { _ = clientSession.Close() })
	return clientSession
}

func TestMCP_InMemoryClient_DomainSurfaceAndResources(t *testing.T) {
	runner := &fakeRunner{
		results: map[string]fakeResult{
			"list": {out: []byte(`{"data":[
				{"id":"proj-1","title":"Ready local","status":"open","priority":1,"issue_type":"task","labels":["surface:local-only"]},
				{"id":"proj-2","title":"Closed task","status":"closed","priority":2,"issue_type":"task"}
			],"schema_version":1}`)},
			"show":   {out: []byte(`{"data":[{"id":"proj-1","title":"Ready local","status":"open","priority":1,"issue_type":"task"}],"schema_version":1}`)},
			"status": {out: []byte(`{"data":{"summary":{"total_issues":2,"open_issues":1,"closed_issues":1}},"schema_version":1}`)},
			"sync":   {out: []byte(`{"data":{"status":"synced"},"schema_version":1}`)},
		},
	}
	watched, err := parseWatchedGitHubRepos("acme/watched")
	if err != nil {
		t.Fatalf("parseWatchedGitHubRepos: %v", err)
	}
	srv := &server{
		baseGCSURI: "gs://test-bucket/beads",
		catalog:    newProjectCatalog(&fakeLister{projects: []string{"proj"}}, time.Minute),
		workspaces: newWorkspaceManager(t.TempDir(), gcsLocation{Bucket: "test-bucket", Prefix: "beads/"}.ProjectURI, runner, time.Minute),
		runner:     runner,
		github:     newGitHubSource(watched, "", time.Minute),
		uiDir:      t.TempDir(),
	}
	session := connectInMemoryMCPClient(t, srv)
	ctx := t.Context()

	// 1. ServerOptions.Instructions populated on InitializeResult.
	initRes := session.InitializeResult()
	if initRes == nil || initRes.Instructions == "" {
		t.Fatalf("expected non-empty InitializeResult.Instructions, got %+v", initRes)
	}
	for _, needle := range []string{"beads://info", "beads://projects", "X-GitHub-Token"} {
		if !strings.Contains(initRes.Instructions, needle) {
			t.Errorf("Instructions missing %q: %s", needle, initRes.Instructions)
		}
	}

	// 2. ListTools: titles, annotations, OutputSchema, and surface enum.
	toolsRes, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	byName := make(map[string]*mcp.Tool, len(toolsRes.Tools))
	for _, tool := range toolsRes.Tools {
		byName[tool.Name] = tool
	}
	wantMeta := map[string]struct {
		title        string
		readOnly     bool
		destructive  bool
		idempotent   bool
		openWorld    bool
		hasOutputSch bool
	}{
		"beads_info":           {"Service Info", true, false, true, false, true},
		"beads_list_projects":  {"List Projects", true, false, true, true, true},
		"beads_list_issues":    {"List Issues", true, false, true, true, true},
		"beads_show_issue":     {"Show Issue", true, false, true, true, true},
		"beads_project_status": {"Project Status", true, false, true, true, true},
		"beads_sync_project":   {"Sync Project", false, false, true, true, true},
	}
	if len(byName) != len(wantMeta) {
		t.Fatalf("ListTools count = %d, want %d", len(byName), len(wantMeta))
	}
	for name, want := range wantMeta {
		tool, ok := byName[name]
		if !ok {
			t.Fatalf("missing tool %q", name)
		}
		if tool.Title != want.title {
			t.Errorf("%s Title = %q, want %q", name, tool.Title, want.title)
		}
		if tool.Annotations == nil {
			t.Fatalf("%s missing Annotations", name)
		}
		if tool.Annotations.ReadOnlyHint != want.readOnly ||
			tool.Annotations.IdempotentHint != want.idempotent ||
			tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint != want.destructive ||
			tool.Annotations.OpenWorldHint == nil || *tool.Annotations.OpenWorldHint != want.openWorld {
			t.Errorf("%s Annotations = %+v, want readOnly=%v destructive=%v idempotent=%v openWorld=%v",
				name, tool.Annotations, want.readOnly, want.destructive, want.idempotent, want.openWorld)
		}
		if (tool.OutputSchema != nil) != want.hasOutputSch {
			t.Errorf("%s OutputSchema present = %v, want %v", name, tool.OutputSchema != nil, want.hasOutputSch)
		}
	}

	// Verify surface enum in beads_list_issues InputSchema.
	listSchemaRaw, err := json.Marshal(byName["beads_list_issues"].InputSchema)
	if err != nil {
		t.Fatalf("marshaling beads_list_issues InputSchema: %v", err)
	}
	var listSchema struct {
		Properties map[string]struct {
			Enum []string `json:"enum"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(listSchemaRaw, &listSchema); err != nil {
		t.Fatalf("decoding beads_list_issues InputSchema: %v", err)
	}
	if diff := cmp.Diff(validMCPSurfaces, listSchema.Properties["surface"].Enum); diff != "" {
		t.Errorf("surface enum mismatch (-want +got):\n%s", diff)
	}

	// 3. CallTool dual-emit: both Content (JSON text) and StructuredContent populated.
	toolCalls := []struct {
		name string
		args map[string]any
	}{
		{"beads_info", map[string]any{}},
		{"beads_list_projects", map[string]any{}},
		{"beads_list_issues", map[string]any{"project_id": "proj", "surface": "local-only"}},
		{"beads_show_issue", map[string]any{"project_id": "proj", "issue_id": "proj-1"}},
		{"beads_project_status", map[string]any{"project_id": "proj"}},
		{"beads_sync_project", map[string]any{"project_id": "proj"}},
	}
	for _, tc := range toolCalls {
		t.Run("call_"+tc.name, func(t *testing.T) {
			res, err := session.CallTool(ctx, &mcp.CallToolParams{
				Name:      tc.name,
				Arguments: tc.args,
			})
			if err != nil {
				t.Fatalf("CallTool(%s): %v", tc.name, err)
			}
			if res.IsError {
				t.Fatalf("CallTool(%s) returned IsError=true: %+v", tc.name, res.Content)
			}
			if len(res.Content) == 0 {
				t.Errorf("CallTool(%s) missing text Content", tc.name)
			}
			if res.StructuredContent == nil {
				t.Errorf("CallTool(%s) missing StructuredContent", tc.name)
			}
		})
	}

	// 4. Read-only beads:// resources & resource template.
	resList, err := session.ListResources(ctx, nil)
	if err != nil {
		t.Fatalf("ListResources: %v", err)
	}
	var gotURIs []string
	for _, r := range resList.Resources {
		gotURIs = append(gotURIs, r.URI)
	}
	wantURIs := []string{"beads://info", "beads://projects"}
	if diff := cmp.Diff(wantURIs, gotURIs); diff != "" {
		t.Errorf("ListResources URIs mismatch (-want +got):\n%s", diff)
	}

	tmplList, err := session.ListResourceTemplates(ctx, nil)
	if err != nil {
		t.Fatalf("ListResourceTemplates: %v", err)
	}
	if len(tmplList.ResourceTemplates) != 1 || tmplList.ResourceTemplates[0].URITemplate != "beads://projects/{project_id}/issues" {
		t.Errorf("ListResourceTemplates = %+v, want [beads://projects/{project_id}/issues]", tmplList.ResourceTemplates)
	}

	infoRes, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "beads://info"})
	if err != nil {
		t.Fatalf("ReadResource(beads://info): %v", err)
	}
	var gotInfo serviceInfo
	if err := json.Unmarshal([]byte(infoRes.Contents[0].Text), &gotInfo); err != nil {
		t.Fatalf("decoding beads://info: %v", err)
	}
	if gotInfo.BaseGCSURI != "gs://test-bucket/beads" || !gotInfo.Capabilities.MCPHTTP {
		t.Errorf("beads://info = %+v", gotInfo)
	}

	projRes, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "beads://projects"})
	if err != nil {
		t.Fatalf("ReadResource(beads://projects): %v", err)
	}
	var gotProj mcpProjectsOutput
	if err := json.Unmarshal([]byte(projRes.Contents[0].Text), &gotProj); err != nil {
		t.Fatalf("decoding beads://projects: %v", err)
	}
	wantProj := mcpProjectsOutput{
		Projects:       []string{"proj"},
		GitHubProjects: []string{"gh:acme:watched"},
	}
	if diff := cmp.Diff(wantProj, gotProj); diff != "" {
		t.Errorf("beads://projects mismatch (-want +got):\n%s", diff)
	}

	issuesRes, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "beads://projects/proj/issues"})
	if err != nil {
		t.Fatalf("ReadResource(beads://projects/proj/issues): %v", err)
	}
	var gotIssues mcpListIssuesOutput
	if err := json.Unmarshal([]byte(issuesRes.Contents[0].Text), &gotIssues); err != nil {
		t.Fatalf("decoding beads://projects/proj/issues: %v", err)
	}
	if gotIssues.ProjectID != "proj" || gotIssues.Count != 1 || gotIssues.Issues[0].ID != "proj-1" {
		t.Errorf("beads://projects/proj/issues = %+v, want 1 open issue [proj-1]", gotIssues)
	}

	if _, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "beads://projects/no-such-proj/issues"}); err == nil {
		t.Errorf("ReadResource for unknown project succeeded, want error")
	}
}

func TestMCP_InMemoryClient_RecoverableDomainErrors(t *testing.T) {
	schemaRunner := &fakeRunner{
		results: map[string]fakeResult{
			"list": {err: &bdError{
				Args:     []string{"list", "--json"},
				ExitCode: 1,
				Stderr:   "Error: refusing to auto-apply 2 pending schema migrations at /tmp/secret-workspace/schema-proj/.beads",
			}},
		},
	}
	srv := &server{
		baseGCSURI: "gs://secret-bucket/beads",
		catalog:    newProjectCatalog(&fakeLister{projects: []string{"schema-proj"}}, time.Minute),
		workspaces: newWorkspaceManager(t.TempDir(), gcsLocation{Bucket: "secret-bucket", Prefix: "beads/"}.ProjectURI, schemaRunner, time.Minute),
		runner:     schemaRunner,
		github:     newGitHubSource(nil, "", time.Minute),
		uiDir:      t.TempDir(),
	}
	session := connectInMemoryMCPClient(t, srv)
	ctx := t.Context()

	tests := []struct {
		name           string
		tool           string
		args           map[string]any
		wantContains   string
		wantNotContain string
	}{
		{
			name:         "invalid_project_id",
			tool:         "beads_list_issues",
			args:         map[string]any{"project_id": "../bad"},
			wantContains: "invalid project_id",
		},
		{
			name:         "unknown_project",
			tool:         "beads_list_issues",
			args:         map[string]any{"project_id": "nonexistent"},
			wantContains: "unknown project",
		},
		{
			name:         "invalid_issue_id",
			tool:         "beads_show_issue",
			args:         map[string]any{"project_id": "schema-proj", "issue_id": "--flag"},
			wantContains: "invalid issue_id",
		},
		{
			name:           "bd_schema_migration_sanitized",
			tool:           "beads_list_issues",
			args:           map[string]any{"project_id": "schema-proj"},
			wantContains:   "schema",
			wantNotContain: "/tmp/secret-workspace",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := session.CallTool(ctx, &mcp.CallToolParams{
				Name:      tc.tool,
				Arguments: tc.args,
			})
			if err != nil {
				t.Fatalf("CallTool(%s) returned protocol error %v, want recoverable IsError=true result", tc.tool, err)
			}
			if !res.IsError {
				t.Fatalf("CallTool(%s) IsError = false, want true (content=%+v)", tc.tool, res.Content)
			}
			if len(res.Content) == 0 {
				t.Fatalf("CallTool(%s) empty error Content", tc.tool)
			}
			textContent, ok := res.Content[0].(*mcp.TextContent)
			if !ok {
				t.Fatalf("unexpected content type %T", res.Content[0])
			}
			if !strings.Contains(strings.ToLower(textContent.Text), strings.ToLower(tc.wantContains)) {
				t.Errorf("error text = %q, want substring %q", textContent.Text, tc.wantContains)
			}
			if tc.wantNotContain != "" && strings.Contains(textContent.Text, tc.wantNotContain) {
				t.Errorf("error text leaked %q: %q", tc.wantNotContain, textContent.Text)
			}
		})
	}

	// Invalid surface enum is rejected as an error (IsError=true or protocol error).
	if res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "beads_list_issues",
		Arguments: map[string]any{"project_id": "schema-proj", "surface": "invalid-surface"},
	}); err == nil && (res == nil || !res.IsError) {
		t.Errorf("CallTool with invalid surface enum succeeded without error: %+v", res)
	}
}

func TestMCP_ShowIssue_UnwrapsGCSArrayAndMatchesGitHubShape(t *testing.T) {
	gcsShowJSON := `{"data":[{
		"id":"proj-1",
		"title":"Implement typed output",
		"description":"Main description",
		"notes":"Implementation notes",
		"design":"Flat struct design",
		"acceptance_criteria":"Both GCS and GitHub return an object",
		"status":"open",
		"priority":1,
		"issue_type":"bug",
		"assignee":"alice",
		"labels":["surface:local-only"],
		"comments":[{"id":1,"issue_id":"proj-1","author":"bob","text":"Looks good","created_at":"2027-01-01T00:00:00Z"}],
		"comment_count":1,
		"dependencies":[{"id":"proj-0","title":"Prereq","status":"closed","priority":1,"issue_type":"task","dependency_type":"blocks"}]
	}],"schema_version":1}`

	ghJSONL := `{"id":"proj-0","title":"Prereq","status":"closed","priority":1,"issue_type":"task"}` + "\n" +
		`{"id":"proj-1","title":"Implement typed output","description":"Main description","notes":"Implementation notes","design":"Flat struct design","acceptance_criteria":"Both GCS and GitHub return an object","status":"open","priority":1,"issue_type":"bug","assignee":"alice","labels":["surface:local-only"],"comments":[{"id":1,"issue_id":"proj-1","author":"bob","text":"Looks good","created_at":"2027-01-01T00:00:00Z"}],"dependencies":[{"issue_id":"proj-1","depends_on_id":"proj-0","type":"blocks"}]}` + "\n"

	runner := &fakeRunner{
		results: map[string]fakeResult{
			"show": {out: []byte(gcsShowJSON)},
		},
	}
	wm := newWorkspaceManager(t.TempDir(), gcsLocation{Bucket: "test-bucket", Prefix: "beads/"}.ProjectURI, runner, time.Minute)
	wm.project("proj").schemaDrift = true

	gh := newGitHubSource(nil, "", time.Minute)
	gh.client = &http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(ghJSONL)),
			}, nil
		}),
	}

	srv := &server{
		baseGCSURI: "gs://test-bucket/beads",
		catalog:    newProjectCatalog(&fakeLister{projects: []string{"proj"}}, time.Minute),
		workspaces: wm,
		runner:     runner,
		github:     gh,
		uiDir:      t.TempDir(),
	}
	session := connectInMemoryMCPClient(t, srv)
	ctx := t.Context()

	var gcsOut, ghOut mcpShowIssueOutput
	for _, tc := range []struct {
		name      string
		projectID string
		dst       *mcpShowIssueOutput
		wantDrift bool
	}{
		{name: "gcs_unwraps_array", projectID: "proj", dst: &gcsOut, wantDrift: true},
		{name: "github_object", projectID: "gh:acme:repo", dst: &ghOut, wantDrift: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := session.CallTool(ctx, &mcp.CallToolParams{
				Name:      "beads_show_issue",
				Arguments: map[string]any{"project_id": tc.projectID, "issue_id": "proj-1"},
			})
			if err != nil {
				t.Fatalf("CallTool: %v", err)
			}
			if res.IsError {
				t.Fatalf("CallTool returned IsError=true: %+v", res.Content)
			}
			raw, err := json.Marshal(res.StructuredContent)
			if err != nil {
				t.Fatalf("marshaling StructuredContent: %v", err)
			}
			if err := json.Unmarshal(raw, tc.dst); err != nil {
				t.Fatalf("decoding mcpShowIssueOutput: %v (raw=%s)", err, string(raw))
			}
			if tc.dst.SchemaDrift != tc.wantDrift {
				t.Errorf("SchemaDrift = %v, want %v", tc.dst.SchemaDrift, tc.wantDrift)
			}
		})
	}

	// Normalize dependency_count / dependent_count which only GitHub computes in this fixture.
	gcsOut.Issue.DependencyCount = ghOut.Issue.DependencyCount
	gcsOut.Issue.DependentCount = ghOut.Issue.DependentCount
	if diff := cmp.Diff(gcsOut.Issue, ghOut.Issue); diff != "" {
		t.Errorf("GCS vs GitHub beads_show_issue shape mismatch (-gcs +github):\n%s", diff)
	}
	if gcsOut.Issue.Notes != "Implementation notes" ||
		gcsOut.Issue.Design != "Flat struct design" ||
		gcsOut.Issue.AcceptanceCriteria != "Both GCS and GitHub return an object" ||
		gcsOut.Issue.CommentCount != 1 ||
		len(gcsOut.Issue.Comments) != 1 ||
		gcsOut.Issue.Surface != "local-only" {
		t.Errorf("unexpected issue details: %+v", gcsOut.Issue)
	}

	// Empty array from bd show --json returns recoverable IsError=true.
	runner.results["show"] = fakeResult{out: []byte(`{"data":[],"schema_version":1}`)}
	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "beads_show_issue",
		Arguments: map[string]any{"project_id": "proj", "issue_id": "proj-999"},
	})
	if err != nil {
		t.Fatalf("CallTool(empty show): %v", err)
	}
	if !res.IsError {
		t.Errorf("CallTool(empty show) IsError = false, want true")
	}
}

func TestMCP_ListIssues_AssigneeLimitCommentCountAndDrift(t *testing.T) {
	runner := &fakeRunner{
		results: map[string]fakeResult{
			"list": {out: []byte(`{"data":[
				{"id":"proj-1","title":"Unassigned P1","status":"open","priority":1,"issue_type":"task","labels":["surface:local-only"],"comment_count":3},
				{"id":"proj-2","title":"Alice P2","status":"open","priority":2,"issue_type":"task","assignee":"alice","labels":["surface:local-only"],"comment_count":1},
				{"id":"proj-3","title":"Unassigned P3","status":"open","priority":3,"issue_type":"task","labels":["surface:local-only"]}
			],"schema_version":1}`)},
		},
	}
	wm := newWorkspaceManager(t.TempDir(), gcsLocation{Bucket: "test-bucket", Prefix: "beads/"}.ProjectURI, runner, time.Minute)
	wm.project("proj").schemaDrift = true

	srv := &server{
		baseGCSURI: "gs://test-bucket/beads",
		catalog:    newProjectCatalog(&fakeLister{projects: []string{"proj"}}, time.Minute),
		workspaces: wm,
		runner:     runner,
		github:     newGitHubSource(nil, "", time.Minute),
		uiDir:      t.TempDir(),
	}
	session := connectInMemoryMCPClient(t, srv)
	ctx := t.Context()

	tests := []struct {
		name         string
		args         map[string]any
		wantIDs      []string
		wantComments []int
		wantIsError  bool
	}{
		{
			name:         "unassigned_with_limit_1",
			args:         map[string]any{"project_id": "proj", "ready_only": true, "assignee": "unassigned", "limit": 1},
			wantIDs:      []string{"proj-1"},
			wantComments: []int{3},
		},
		{
			name:         "assignee_case_insensitive",
			args:         map[string]any{"project_id": "proj", "assignee": "ALICE"},
			wantIDs:      []string{"proj-2"},
			wantComments: []int{1},
		},
		{
			name:        "negative_limit_is_error",
			args:        map[string]any{"project_id": "proj", "limit": -1},
			wantIsError: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := session.CallTool(ctx, &mcp.CallToolParams{
				Name:      "beads_list_issues",
				Arguments: tc.args,
			})
			if err != nil {
				t.Fatalf("CallTool: %v", err)
			}
			if res.IsError != tc.wantIsError {
				t.Fatalf("IsError = %v, want %v (content=%+v)", res.IsError, tc.wantIsError, res.Content)
			}
			if tc.wantIsError {
				return
			}
			raw, _ := json.Marshal(res.StructuredContent)
			var out mcpListIssuesOutput
			if err := json.Unmarshal(raw, &out); err != nil {
				t.Fatalf("decoding mcpListIssuesOutput: %v", err)
			}
			if !out.SchemaDrift {
				t.Errorf("SchemaDrift = false, want true")
			}
			var gotIDs []string
			var gotComments []int
			for _, iss := range out.Issues {
				gotIDs = append(gotIDs, iss.ID)
				gotComments = append(gotComments, iss.CommentCount)
			}
			if diff := cmp.Diff(tc.wantIDs, gotIDs); diff != "" {
				t.Errorf("issue IDs mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.wantComments, gotComments); diff != "" {
				t.Errorf("comment_count mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestMCP_SyncProject_ActionableExitCodes(t *testing.T) {
	tests := []struct {
		name         string
		exitCode     int
		wantContains string
	}{
		{name: "conflict", exitCode: syncExitConflict, wantContains: "merge conflict"},
		{name: "retry", exitCode: syncExitRetry, wantContains: "sync busy"},
		{name: "stuck", exitCode: syncExitStuckWork, wantContains: "stuck working set"},
		{name: "generic", exitCode: 1, wantContains: "bd sync failed"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runner := &fakeRunner{
				results: map[string]fakeResult{
					"sync": {err: &bdError{
						Args:     []string{"sync", "--json"},
						ExitCode: tc.exitCode,
						Stderr:   "internal /tmp/secret-path details",
					}},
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
			session := connectInMemoryMCPClient(t, srv)
			res, err := session.CallTool(t.Context(), &mcp.CallToolParams{
				Name:      "beads_sync_project",
				Arguments: map[string]any{"project_id": "proj"},
			})
			if err != nil {
				t.Fatalf("CallTool(beads_sync_project): %v", err)
			}
			if !res.IsError || len(res.Content) == 0 {
				t.Fatalf("expected IsError=true with content, got %+v", res)
			}
			text := res.Content[0].(*mcp.TextContent).Text
			if !strings.Contains(text, tc.wantContains) {
				t.Errorf("error text = %q, want substring %q", text, tc.wantContains)
			}
			if strings.Contains(text, "/tmp/secret-path") {
				t.Errorf("error text leaked internal stderr: %q", text)
			}
		})
	}
}

func TestMCP_StreamableHTTP_ResourceNotFound_SEP2575(t *testing.T) {
	srv := &server{
		baseGCSURI: "gs://test-bucket/beads",
		catalog:    newProjectCatalog(&fakeLister{projects: []string{"proj"}}, time.Minute),
		workspaces: newWorkspaceManager(t.TempDir(), gcsLocation{Bucket: "test-bucket", Prefix: "beads/"}.ProjectURI, &fakeRunner{}, time.Minute),
		runner:     &fakeRunner{},
		github:     newGitHubSource(nil, "", time.Minute),
		uiDir:      t.TempDir(),
	}
	h := srv.routes()

	// Under MCP 2026-07-28 (SEP-2164 + SEP-2575), go-sdk v1.9.1 maps
	// CodeResourceNotFound (-32602, InvalidParams) to HTTP 400 Bad Request
	// carrying a JSON-RPC error payload.
	code, _, resp := callMCPWithHeaders(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      42,
		"method":  "resources/read",
		"params": map[string]any{
			"uri": "beads://projects/no-such-proj/issues",
			"_meta": map[string]any{
				"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
				"io.modelcontextprotocol/clientCapabilities": map[string]any{},
			},
		},
	}, map[string]string{
		"MCP-Protocol-Version": "2026-07-28",
		"Mcp-Method":           "resources/read",
		"Mcp-Name":             "beads://projects/no-such-proj/issues",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("POST /mcp resources/read unknown project status = %d, want 400 (resp=%+v)", code, resp)
	}
	errObj, ok := resp["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing JSON-RPC error object: %+v", resp)
	}
	if gotCode, _ := errObj["code"].(float64); int64(gotCode) != jsonrpc.CodeInvalidParams {
		t.Errorf("JSON-RPC error code = %v, want %d (CodeInvalidParams)", errObj["code"], jsonrpc.CodeInvalidParams)
	}
	dataObj, _ := errObj["data"].(map[string]any)
	if gotURI, _ := dataObj["uri"].(string); gotURI != "beads://projects/no-such-proj/issues" {
		t.Errorf("JSON-RPC error data.uri = %q, want %q (errObj=%+v)", gotURI, "beads://projects/no-such-proj/issues", errObj)
	}
}
