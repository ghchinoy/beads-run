package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/ghchinoy/mcpkit/netsec"
	"github.com/ghchinoy/mcpkit/telemetry"
	"github.com/ghchinoy/mcpkit/transport"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// defaultMCPTrustedProxyHops trusts 1 reverse-proxy hop (Cloud Run's GFE).
	defaultMCPTrustedProxyHops = 1
	mcpRateLimitRetryAfterSec  = 5
)

type mcpContextKey int

const mcpUserTokenContextKey mcpContextKey = iota

func contextWithMCPUserToken(ctx context.Context, token string) context.Context {
	if token == "" {
		return ctx
	}
	return context.WithValue(ctx, mcpUserTokenContextKey, token)
}

func mcpUserTokenFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	token, _ := ctx.Value(mcpUserTokenContextKey).(string)
	return token
}

type privateNoStoreWriter struct {
	http.ResponseWriter
	wroteHeader bool
}

func (w *privateNoStoreWriter) enforceCacheControl() {
	if !w.wroteHeader {
		w.wroteHeader = true
		w.Header().Set("Cache-Control", "private, no-store")
	}
}

func (w *privateNoStoreWriter) WriteHeader(code int) {
	w.enforceCacheControl()
	w.ResponseWriter.WriteHeader(code)
}

func (w *privateNoStoreWriter) Write(p []byte) (int, error) {
	w.enforceCacheControl()
	return w.ResponseWriter.Write(p)
}

func (w *privateNoStoreWriter) Flush() {
	w.enforceCacheControl()
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *privateNoStoreWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// withMCPUserToken extracts a per-request X-GitHub-Token header into r.Context()
// so the singleton *mcp.Server never captures caller credentials across requests,
// and enforces Cache-Control: private, no-store on responses carrying caller-scoped
// tokens (overriding StreamableHTTPHandler's default Cache-Control header).
func withMCPUserToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token := r.Header.Get(userTokenHeader); token != "" {
			w = &privateNoStoreWriter{ResponseWriter: w}
			r = r.WithContext(contextWithMCPUserToken(r.Context(), token))
		}
		next.ServeHTTP(w, r)
	})
}

type mcpEmptyInput struct{}

type mcpProjectInput struct {
	ProjectID string `json:"project_id" jsonschema:"Federated project ID or GitHub project ID (gh:owner:repo[:ref])"`
}

type mcpListIssuesInput struct {
	ProjectID string `json:"project_id" jsonschema:"Federated project ID or GitHub project ID (gh:owner:repo[:ref])"`
	All       bool   `json:"all,omitempty" jsonschema:"Include closed issues when true"`
	ReadyOnly bool   `json:"ready_only,omitempty" jsonschema:"Return only unblocked open issues ready for work"`
	Surface   string `json:"surface,omitempty" jsonschema:"Filter by execution surface (local-only, local-cloud-gated, gcp-api-or-cpu, gcp-gpu-or-tpu, unclassified)"`
}

type mcpShowIssueInput struct {
	ProjectID string `json:"project_id" jsonschema:"Federated project ID or GitHub project ID (gh:owner:repo[:ref])"`
	IssueID   string `json:"issue_id" jsonschema:"Issue identifier to inspect"`
}

type mcpIssueItem struct {
	ID           string            `json:"id"`
	Title        string            `json:"title"`
	Status       string            `json:"status"`
	Priority     int               `json:"priority"`
	IssueType    string            `json:"issue_type"`
	Surface      string            `json:"surface"`
	Assignee     string            `json:"assignee,omitempty"`
	Parent       string            `json:"parent,omitempty"`
	Labels       []string          `json:"labels,omitempty"`
	Dependencies []issueDependency `json:"dependencies,omitempty"`
}

// singletonMCPServer returns the process-wide *mcp.Server instance, creating
// it once if the server struct was initialized without an explicit startup call.
func (s *server) singletonMCPServer() *mcp.Server {
	s.mcpOnce.Do(func() {
		if s.mcpServer == nil {
			s.mcpServer = s.newMCPServer()
		}
	})
	return s.mcpServer
}

// mcpHandler returns a dual-transport MCP HTTP handler (stateless Streamable
// HTTP + legacy SSE fallback) suitable for multi-instance Cloud Run deployments
// behind IAP/IAM, hardened with per-IP rate limiting, request body caps, and
// per-request X-GitHub-Token isolation.
func (s *server) mcpHandler() http.Handler {
	mcpSrv := s.singletonMCPServer()
	mux := transport.NewMultiplexer(func(*http.Request) *mcp.Server {
		return mcpSrv
	}, &transport.MultiplexerOptions{
		Logger:           s.log(),
		TrustedProxyHops: defaultMCPTrustedProxyHops,
		StreamKeepAlive:  transport.DefaultStreamKeepAlive,
	})

	limiter := s.mcpLimiter
	if limiter == nil {
		limiter = netsec.DefaultRateLimiters().MCP
	}
	maxBody := s.mcpMaxBodyBytes
	if maxBody <= 0 {
		maxBody = netsec.DefaultMaxMCPRequestBodyBytes
	}

	rateLimit := limiter.Middleware("mcp", mcpRateLimitRetryAfterSec,
		netsec.WithTrustedProxyHops(defaultMCPTrustedProxyHops),
	)
	return rateLimit(
		netsec.MaxBodyBytes(maxBody)(
			withMCPUserToken(mux),
		),
	)
}

func (s *server) newMCPServer() *mcp.Server {
	logger := s.log()
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    "beads-run",
		Version: version,
	}, &mcp.ServerOptions{
		Logger: telemetry.StatelessServerLogger(logger),
	})
	srv.AddReceivingMiddleware(
		telemetry.MCPTelemetryMiddleware(logger),
		telemetry.RecoveryMiddleware(logger),
	)

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "beads_info",
		Description: "Return beads-run service metadata, GCS federation URI template, onboarding command, and capabilities.",
	}, func(context.Context, *mcp.CallToolRequest, mcpEmptyInput) (*mcp.CallToolResult, any, error) {
		return jsonToolResult(s.serviceInfoPayload())
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "beads_list_projects",
		Description: "List discovered GCS-federated projects and watched GitHub repositories.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ mcpEmptyInput) (*mcp.CallToolResult, any, error) {
		var projects []string
		if s.catalog != nil {
			var err error
			projects, err = s.catalog.Projects(ctx)
			if err != nil {
				return nil, nil, fmt.Errorf("listing projects: %w", err)
			}
		}
		if projects == nil {
			projects = []string{}
		}
		var ghProjects []string
		if s.github != nil {
			ghProjects = s.github.WatchedIDs()
		}
		if ghProjects == nil {
			ghProjects = []string{}
		}
		return jsonToolResult(map[string]any{
			"projects":        projects,
			"github_projects": ghProjects,
		})
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "beads_list_issues",
		Description: "List issues for a federated or GitHub beads project, with optional ready_only and surface filters.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpListIssuesInput) (*mcp.CallToolResult, any, error) {
		telemetry.AddAttrs(ctx, slog.String("project_id", in.ProjectID))
		issues, err := s.fetchProjectIssuesForMCP(ctx, in.ProjectID, in.All || in.ReadyOnly, mcpUserTokenFromContext(ctx))
		if err != nil {
			return nil, nil, err
		}
		filtered := filterIssuesForMCP(issues, in.All, in.ReadyOnly, in.Surface)
		return jsonToolResult(map[string]any{
			"project_id": in.ProjectID,
			"count":      len(filtered),
			"issues":     filtered,
		})
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "beads_show_issue",
		Description: "Show full details, dependencies, and dependents for one issue.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpShowIssueInput) (*mcp.CallToolResult, any, error) {
		telemetry.AddAttrs(ctx, slog.String("project_id", in.ProjectID))
		if !idPattern.MatchString(in.IssueID) {
			return nil, nil, errors.New("invalid issue_id")
		}
		if strings.HasPrefix(in.ProjectID, "gh:") {
			snap, err := s.fetchGitHubSnapshotForMCP(ctx, in.ProjectID, mcpUserTokenFromContext(ctx), false)
			if err != nil {
				return nil, nil, err
			}
			det, ok := snap.details[in.IssueID]
			if !ok {
				return nil, nil, fmt.Errorf("issue %q not found", in.IssueID)
			}
			return jsonToolResult(det)
		}
		if err := s.validateFederatedProject(ctx, in.ProjectID); err != nil {
			return nil, nil, err
		}
		out, err := s.run(ctx, in.ProjectID, "show", "--json", "--", in.IssueID)
		if bdErr, ok := errors.AsType[*bdError](err); ok && bdErr.EnvelopeError() != "" {
			return nil, nil, fmt.Errorf("issue %q not found", in.IssueID)
		}
		if err != nil {
			return nil, nil, fmt.Errorf("bd show failed: %w", err)
		}
		return rawEnvelopeToolResult(out)
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "beads_project_status",
		Description: "Return summary issue counts (open, ready, in_progress, blocked) for a project.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpProjectInput) (*mcp.CallToolResult, any, error) {
		telemetry.AddAttrs(ctx, slog.String("project_id", in.ProjectID))
		if strings.HasPrefix(in.ProjectID, "gh:") {
			snap, err := s.fetchGitHubSnapshotForMCP(ctx, in.ProjectID, mcpUserTokenFromContext(ctx), false)
			if err != nil {
				return nil, nil, err
			}
			return jsonToolResult(snap.statusSummary())
		}
		if err := s.validateFederatedProject(ctx, in.ProjectID); err != nil {
			return nil, nil, err
		}
		out, err := s.run(ctx, in.ProjectID, "status", "--json")
		if err != nil {
			return nil, nil, fmt.Errorf("bd status failed: %w", err)
		}
		return rawEnvelopeToolResult(out)
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "beads_sync_project",
		Description: "Run bd sync for a federated project or force-refresh .beads/issues.jsonl for a GitHub project.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpProjectInput) (*mcp.CallToolResult, any, error) {
		telemetry.AddAttrs(ctx, slog.String("project_id", in.ProjectID))
		if strings.HasPrefix(in.ProjectID, "gh:") {
			snap, err := s.fetchGitHubSnapshotForMCP(ctx, in.ProjectID, mcpUserTokenFromContext(ctx), true)
			if err != nil {
				return nil, nil, err
			}
			return jsonToolResult(map[string]any{
				"status": "refreshed",
				"issues": len(snap.all),
			})
		}
		if err := s.validateFederatedProject(ctx, in.ProjectID); err != nil {
			return nil, nil, err
		}
		out, err := s.run(ctx, in.ProjectID, "sync", "--json")
		if err != nil {
			return nil, nil, fmt.Errorf("bd sync failed: %w", err)
		}
		return rawEnvelopeToolResult(out)
	})

	return srv
}

func (s *server) validateFederatedProject(ctx context.Context, projectID string) error {
	if !idPattern.MatchString(projectID) {
		return errors.New("invalid project_id")
	}
	if s.catalog == nil {
		return fmt.Errorf("unknown project %q", projectID)
	}
	known, err := s.catalog.Contains(ctx, projectID)
	if err != nil {
		return fmt.Errorf("checking project %q: %w", projectID, err)
	}
	if !known {
		return fmt.Errorf("unknown project %q", projectID)
	}
	return nil
}

func (s *server) fetchGitHubSnapshotForMCP(ctx context.Context, rawID, userToken string, forceRefresh bool) (*jsonlSnapshot, error) {
	repo, ok := parseGitHubProjectID(rawID)
	if !ok {
		return nil, errors.New("invalid project_id")
	}
	if s.github == nil {
		return nil, fmt.Errorf("unknown project %q", rawID)
	}
	snap, _, err := s.github.Snapshot(ctx, repo, userToken, forceRefresh)
	if err != nil {
		return nil, err
	}
	return snap, nil
}

func (s *server) fetchProjectIssuesForMCP(ctx context.Context, projectID string, includeAll bool, userToken string) ([]issue, error) {
	if strings.HasPrefix(projectID, "gh:") {
		snap, err := s.fetchGitHubSnapshotForMCP(ctx, projectID, userToken, false)
		if err != nil {
			return nil, err
		}
		return snap.graphIssues(includeAll), nil
	}
	if err := s.validateFederatedProject(ctx, projectID); err != nil {
		return nil, err
	}
	args := []string{"list", "--status", openStatuses, "--limit", "0", "--brief", "--json"}
	if includeAll {
		args = []string{"list", "--all", "--limit", "0", "--brief", "--json"}
	}
	out, err := s.run(ctx, projectID, args...)
	if err != nil {
		return nil, fmt.Errorf("bd list failed: %w", err)
	}
	return decodeIssueList(out)
}

// classifySurface mirrors ui/src/dispatch-model.ts execution-surface bucketing.
func classifySurface(labels []string) string {
	cloudGated := false
	var surfaces []string
	for _, raw := range labels {
		norm := strings.ToLower(strings.TrimSpace(raw))
		if norm == "verify:cloud-gated" {
			cloudGated = true
		}
		if val, ok := strings.CutPrefix(norm, "surface:"); ok && val != "" {
			surfaces = append(surfaces, val)
		}
	}
	if slices.Contains(surfaces, "local-only") {
		if cloudGated {
			return "local-cloud-gated"
		}
		return "local-only"
	}
	for _, canonical := range []string{"local-cloud-gated", "gcp-api-or-cpu", "gcp-gpu-or-tpu"} {
		if slices.Contains(surfaces, canonical) {
			return canonical
		}
	}
	if len(surfaces) > 0 {
		return surfaces[0]
	}
	return "unclassified"
}

func filterIssuesForMCP(issues []issue, includeAll, readyOnly bool, surfaceFilter string) []mcpIssueItem {
	statusByID := make(map[string]string, len(issues))
	for _, iss := range issues {
		statusByID[iss.ID] = iss.Status
	}

	wantSurface := strings.ToLower(strings.TrimSpace(surfaceFilter))
	out := make([]mcpIssueItem, 0, len(issues))
	for _, iss := range issues {
		if !includeAll && iss.Status == "closed" {
			continue
		}
		if readyOnly && !isIssueReady(iss, statusByID) {
			continue
		}
		surf := classifySurface(iss.Labels)
		if wantSurface != "" && surf != wantSurface {
			continue
		}
		out = append(out, mcpIssueItem{
			ID:           iss.ID,
			Title:        iss.Title,
			Status:       iss.Status,
			Priority:     iss.Priority,
			IssueType:    iss.IssueType,
			Surface:      surf,
			Assignee:     iss.Assignee,
			Parent:       iss.Parent,
			Labels:       iss.Labels,
			Dependencies: iss.Dependencies,
		})
	}
	if readyOnly || wantSurface != "" {
		slices.SortFunc(out, func(a, b mcpIssueItem) int {
			if c := cmp.Compare(a.Priority, b.Priority); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})
	}
	return out
}

func isIssueReady(iss issue, statusByID map[string]string) bool {
	if iss.Status != "open" {
		return false
	}
	for _, dep := range iss.Dependencies {
		if dep.Type != "blocks" {
			continue
		}
		blockerStatus, known := statusByID[dep.DependsOnID]
		if !known || blockerStatus != "closed" {
			return false
		}
	}
	return true
}

func jsonToolResult(v any) (*mcp.CallToolResult, any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, nil, fmt.Errorf("encoding tool response: %w", err)
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}},
	}, nil, nil
}

func rawEnvelopeToolResult(out []byte) (*mcp.CallToolResult, any, error) {
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(out, &env); err == nil && len(env.Data) > 0 {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: string(env.Data)}},
		}, nil, nil
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: strings.TrimSpace(string(out))}},
	}, nil, nil
}
