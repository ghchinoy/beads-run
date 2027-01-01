package main

import (
	"bytes"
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
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// defaultMCPTrustedProxyHops trusts 1 reverse-proxy hop (Cloud Run's GFE).
	defaultMCPTrustedProxyHops = 1
	mcpRateLimitRetryAfterSec  = 5

	mcpServerInstructions = "beads-run exposes read-only issue-tracker inspection and explicit sync tools over GCS-federated Dolt projects (<project_id>) and GitHub .beads/issues.jsonl repositories (gh:<owner>:<repo>[:<ref>]). " +
		"Inspect service metadata via beads://info or beads_info, and discover projects via beads://projects or beads_list_projects. " +
		"Use beads_list_issues (with ready_only and surface filters), beads_show_issue, and beads_project_status for read-only queries; call beads_sync_project only when an explicit remote sync or cache refresh is needed. " +
		"For private ad-hoc GitHub repositories, callers must supply a GitHub token in the X-GitHub-Token HTTP request header."
)

var validMCPSurfaces = []string{
	"local-only",
	"local-cloud-gated",
	"gcp-api-or-cpu",
	"gcp-gpu-or-tpu",
	"unclassified",
}

func boolPtr(v bool) *bool { return &v }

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
	Assignee  string `json:"assignee,omitempty" jsonschema:"Filter by assignee (exact match, case-insensitive, or \"unassigned\" for unassigned issues)"`
	Limit     int    `json:"limit,omitempty" jsonschema:"Maximum number of issues to return (0 means unlimited)"`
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
	CommentCount int               `json:"comment_count,omitempty"`
}

type mcpIssueDetails struct {
	ID                 string          `json:"id"`
	Title              string          `json:"title"`
	Description        string          `json:"description,omitempty"`
	Notes              string          `json:"notes,omitempty"`
	Design             string          `json:"design,omitempty"`
	AcceptanceCriteria string          `json:"acceptance_criteria,omitempty"`
	Status             string          `json:"status"`
	Priority           int             `json:"priority"`
	IssueType          string          `json:"issue_type"`
	Surface            string          `json:"surface"`
	Assignee           string          `json:"assignee,omitempty"`
	Owner              string          `json:"owner,omitempty"`
	CreatedBy          string          `json:"created_by,omitempty"`
	CreatedAt          string          `json:"created_at,omitempty"`
	UpdatedAt          string          `json:"updated_at,omitempty"`
	StartedAt          string          `json:"started_at,omitempty"`
	ClosedAt           string          `json:"closed_at,omitempty"`
	CloseReason        string          `json:"close_reason,omitempty"`
	Parent             string          `json:"parent,omitempty"`
	Labels             []string        `json:"labels,omitempty"`
	Comments           []githubComment `json:"comments,omitempty"`
	Dependencies       []relatedIssue  `json:"dependencies,omitempty"`
	Dependents         []relatedIssue  `json:"dependents,omitempty"`
	DependencyCount    int             `json:"dependency_count"`
	DependentCount     int             `json:"dependent_count"`
	CommentCount       int             `json:"comment_count"`
}

type mcpProjectStatusSummary struct {
	TotalIssues             int `json:"total_issues"`
	OpenIssues              int `json:"open_issues"`
	InProgressIssues        int `json:"in_progress_issues"`
	ClosedIssues            int `json:"closed_issues"`
	BlockedIssues           int `json:"blocked_issues"`
	DeferredIssues          int `json:"deferred_issues"`
	ReadyIssues             int `json:"ready_issues"`
	EpicsEligibleForClosure int `json:"epics_eligible_for_closure"`
}

type mcpProjectsOutput struct {
	Projects       []string `json:"projects"`
	GitHubProjects []string `json:"github_projects"`
}

type mcpListIssuesOutput struct {
	ProjectID   string         `json:"project_id"`
	SchemaDrift bool           `json:"schema_drift,omitempty"`
	Count       int            `json:"count"`
	Issues      []mcpIssueItem `json:"issues"`
}

type mcpShowIssueOutput struct {
	ProjectID   string          `json:"project_id"`
	SchemaDrift bool            `json:"schema_drift,omitempty"`
	IssueID     string          `json:"issue_id"`
	Issue       mcpIssueDetails `json:"issue"`
}

type mcpProjectStatusOutput struct {
	ProjectID   string                  `json:"project_id"`
	SchemaDrift bool                    `json:"schema_drift,omitempty"`
	Status      mcpProjectStatusSummary `json:"status"`
}

type mcpSyncProjectOutput struct {
	ProjectID   string `json:"project_id"`
	SchemaDrift bool   `json:"schema_drift,omitempty"`
	Status      string `json:"status"`
	Issues      int    `json:"issues,omitempty"`
	Result      any    `json:"result,omitempty"`
}

func mcpListIssuesInputSchema() *jsonschema.Schema {
	schema, err := jsonschema.For[mcpListIssuesInput](nil)
	if err != nil {
		panic(fmt.Sprintf("building beads_list_issues input schema: %v", err))
	}
	if prop, ok := schema.Properties["surface"]; ok {
		enumVals := make([]any, len(validMCPSurfaces))
		for i, v := range validMCPSurfaces {
			enumVals[i] = v
		}
		prop.Enum = enumVals
	}
	return schema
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
		Instructions: mcpServerInstructions,
		Logger:       telemetry.StatelessServerLogger(logger),
		SchemaCache:  mcp.NewSchemaCache(),
	})
	srv.AddReceivingMiddleware(
		telemetry.MCPTelemetryMiddleware(logger),
		telemetry.RecoveryMiddleware(logger),
	)

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "beads_info",
		Title:       "Service Info",
		Description: "Return beads-run service metadata, GCS federation URI template, onboarding command, and capabilities.",
		Annotations: &mcp.ToolAnnotations{
			Title:           "Service Info",
			ReadOnlyHint:    true,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(false),
		},
	}, func(context.Context, *mcp.CallToolRequest, mcpEmptyInput) (*mcp.CallToolResult, serviceInfo, error) {
		return nil, s.serviceInfoPayload(), nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "beads_list_projects",
		Title:       "List Projects",
		Description: "List discovered GCS-federated projects and watched GitHub repositories.",
		Annotations: &mcp.ToolAnnotations{
			Title:           "List Projects",
			ReadOnlyHint:    true,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(true),
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ mcpEmptyInput) (*mcp.CallToolResult, mcpProjectsOutput, error) {
		out, err := s.listProjectsForMCP(ctx)
		if err != nil {
			return s.mcpToolError(ctx, "", "listing projects", err), mcpProjectsOutput{}, nil
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "beads_list_issues",
		Title:       "List Issues",
		Description: "List issues for a federated or GitHub beads project, with optional ready_only, surface, assignee, and limit filters.",
		InputSchema: mcpListIssuesInputSchema(),
		Annotations: &mcp.ToolAnnotations{
			Title:           "List Issues",
			ReadOnlyHint:    true,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(true),
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpListIssuesInput) (*mcp.CallToolResult, mcpListIssuesOutput, error) {
		telemetry.AddAttrs(ctx, slog.String("project_id", in.ProjectID))
		if in.Surface != "" && !slices.Contains(validMCPSurfaces, strings.ToLower(strings.TrimSpace(in.Surface))) {
			return toolErrorResult(fmt.Sprintf("invalid surface %q; must be one of: %s", in.Surface, strings.Join(validMCPSurfaces, ", "))), mcpListIssuesOutput{}, nil
		}
		if in.Limit < 0 {
			return toolErrorResult("limit must be >= 0"), mcpListIssuesOutput{}, nil
		}
		issues, err := s.fetchProjectIssuesForMCP(ctx, in.ProjectID, in.All || in.ReadyOnly, mcpUserTokenFromContext(ctx))
		if err != nil {
			return s.mcpToolError(ctx, in.ProjectID, "listing issues", err), mcpListIssuesOutput{}, nil
		}
		filtered := filterIssuesForMCP(issues, in.All, in.ReadyOnly, in.Surface, in.Assignee, in.Limit)
		return nil, mcpListIssuesOutput{
			ProjectID:   in.ProjectID,
			SchemaDrift: s.hasSchemaDrift(in.ProjectID),
			Count:       len(filtered),
			Issues:      filtered,
		}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "beads_show_issue",
		Title:       "Show Issue",
		Description: "Show full details, dependencies, and dependents for one issue.",
		Annotations: &mcp.ToolAnnotations{
			Title:           "Show Issue",
			ReadOnlyHint:    true,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(true),
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpShowIssueInput) (*mcp.CallToolResult, mcpShowIssueOutput, error) {
		telemetry.AddAttrs(ctx, slog.String("project_id", in.ProjectID))
		if !idPattern.MatchString(in.IssueID) {
			return toolErrorResult("invalid issue_id"), mcpShowIssueOutput{}, nil
		}
		if strings.HasPrefix(in.ProjectID, "gh:") {
			snap, err := s.fetchGitHubSnapshotForMCP(ctx, in.ProjectID, mcpUserTokenFromContext(ctx), false)
			if err != nil {
				return s.mcpToolError(ctx, in.ProjectID, "fetching github snapshot", err), mcpShowIssueOutput{}, nil
			}
			det, ok := snap.details[in.IssueID]
			if !ok {
				return toolErrorResult(fmt.Sprintf("issue %q not found", in.IssueID)), mcpShowIssueOutput{}, nil
			}
			return nil, mcpShowIssueOutput{
				ProjectID: in.ProjectID,
				IssueID:   in.IssueID,
				Issue:     mcpIssueDetailsFromJSONL(det),
			}, nil
		}
		if err := s.validateFederatedProject(ctx, in.ProjectID); err != nil {
			return s.mcpToolError(ctx, in.ProjectID, "validating project", err), mcpShowIssueOutput{}, nil
		}
		out, err := s.run(ctx, in.ProjectID, "show", "--json", "--", in.IssueID)
		if _, isSchema := classifyBdSchemaError(err); !isSchema {
			if bdErr, ok := errors.AsType[*bdError](err); ok && bdErr.EnvelopeError() != "" {
				return toolErrorResult(fmt.Sprintf("issue %q not found", in.IssueID)), mcpShowIssueOutput{}, nil
			}
		}
		if err != nil {
			return s.mcpToolError(ctx, in.ProjectID, "bd show", err), mcpShowIssueOutput{}, nil
		}
		det, err := decodeShowIssueDetails(out)
		if err != nil {
			if errors.Is(err, errMCPIssueNotFound) {
				return toolErrorResult(fmt.Sprintf("issue %q not found", in.IssueID)), mcpShowIssueOutput{}, nil
			}
			return s.mcpToolError(ctx, in.ProjectID, "decoding bd show", err), mcpShowIssueOutput{}, nil
		}
		return nil, mcpShowIssueOutput{
			ProjectID:   in.ProjectID,
			SchemaDrift: s.hasSchemaDrift(in.ProjectID),
			IssueID:     in.IssueID,
			Issue:       det,
		}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "beads_project_status",
		Title:       "Project Status",
		Description: "Return summary issue counts (open, ready, in_progress, blocked) for a project.",
		Annotations: &mcp.ToolAnnotations{
			Title:           "Project Status",
			ReadOnlyHint:    true,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(true),
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpProjectInput) (*mcp.CallToolResult, mcpProjectStatusOutput, error) {
		telemetry.AddAttrs(ctx, slog.String("project_id", in.ProjectID))
		if strings.HasPrefix(in.ProjectID, "gh:") {
			snap, err := s.fetchGitHubSnapshotForMCP(ctx, in.ProjectID, mcpUserTokenFromContext(ctx), false)
			if err != nil {
				return s.mcpToolError(ctx, in.ProjectID, "fetching github snapshot", err), mcpProjectStatusOutput{}, nil
			}
			return nil, mcpProjectStatusOutput{
				ProjectID: in.ProjectID,
				Status:    snap.statusSummaryStruct(),
			}, nil
		}
		if err := s.validateFederatedProject(ctx, in.ProjectID); err != nil {
			return s.mcpToolError(ctx, in.ProjectID, "validating project", err), mcpProjectStatusOutput{}, nil
		}
		out, err := s.run(ctx, in.ProjectID, "status", "--json")
		if err != nil {
			return s.mcpToolError(ctx, in.ProjectID, "bd status", err), mcpProjectStatusOutput{}, nil
		}
		sum, err := decodeProjectStatusSummary(out)
		if err != nil {
			return s.mcpToolError(ctx, in.ProjectID, "decoding bd status", err), mcpProjectStatusOutput{}, nil
		}
		return nil, mcpProjectStatusOutput{
			ProjectID:   in.ProjectID,
			SchemaDrift: s.hasSchemaDrift(in.ProjectID),
			Status:      sum,
		}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "beads_sync_project",
		Title:       "Sync Project",
		Description: "Run bd sync for a federated project or force-refresh .beads/issues.jsonl for a GitHub project.",
		Annotations: &mcp.ToolAnnotations{
			Title:           "Sync Project",
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(true),
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpProjectInput) (*mcp.CallToolResult, mcpSyncProjectOutput, error) {
		telemetry.AddAttrs(ctx, slog.String("project_id", in.ProjectID))
		if strings.HasPrefix(in.ProjectID, "gh:") {
			snap, err := s.fetchGitHubSnapshotForMCP(ctx, in.ProjectID, mcpUserTokenFromContext(ctx), true)
			if err != nil {
				return s.mcpToolError(ctx, in.ProjectID, "refreshing github snapshot", err), mcpSyncProjectOutput{}, nil
			}
			return nil, mcpSyncProjectOutput{
				ProjectID: in.ProjectID,
				Status:    "refreshed",
				Issues:    len(snap.all),
			}, nil
		}
		if err := s.validateFederatedProject(ctx, in.ProjectID); err != nil {
			return s.mcpToolError(ctx, in.ProjectID, "validating project", err), mcpSyncProjectOutput{}, nil
		}
		out, err := s.run(ctx, in.ProjectID, "sync", "--json")
		if err != nil {
			return s.mcpToolError(ctx, in.ProjectID, "bd sync", err), mcpSyncProjectOutput{}, nil
		}
		if s.catalog != nil {
			s.catalog.Invalidate()
		}
		return nil, mcpSyncProjectOutput{
			ProjectID:   in.ProjectID,
			SchemaDrift: s.hasSchemaDrift(in.ProjectID),
			Status:      "synced",
			Result:      decodeRawEnvelopeValue(out),
		}, nil
	})

	s.registerMCPResources(srv)
	return srv
}

func (s *server) registerMCPResources(srv *mcp.Server) {
	srv.AddResource(&mcp.Resource{
		URI:         "beads://info",
		Name:        "beads-info",
		Title:       "Service Info",
		Description: "beads-run service metadata, GCS federation template, onboarding command, and capabilities.",
		MIMEType:    "application/json",
	}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return jsonResourceResult(req.Params.URI, s.serviceInfoPayload())
	})

	srv.AddResource(&mcp.Resource{
		URI:         "beads://projects",
		Name:        "beads-projects",
		Title:       "Projects Catalog",
		Description: "Discovered GCS-federated projects and watched GitHub repositories.",
		MIMEType:    "application/json",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		out, err := s.listProjectsForMCP(ctx)
		if err != nil {
			return nil, fmt.Errorf("listing projects: %w", err)
		}
		return jsonResourceResult(req.Params.URI, out)
	})

	srv.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: "beads://projects/{project_id}/issues",
		Name:        "beads-project-issues",
		Title:       "Project Open Issues",
		Description: "Open issues for a GCS-federated or GitHub beads project.",
		MIMEType:    "application/json",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		projectID, ok := parseBeadsProjectIssuesURI(req.Params.URI)
		if !ok {
			return nil, mcp.ResourceNotFoundError(req.Params.URI)
		}
		telemetry.AddAttrs(ctx, slog.String("project_id", projectID))
		issues, err := s.fetchProjectIssuesForMCP(ctx, projectID, false, mcpUserTokenFromContext(ctx))
		if err != nil {
			if errors.Is(err, errUnknownMCPProject) || errors.Is(err, errGitHubNotFound) {
				return nil, mcp.ResourceNotFoundError(req.Params.URI)
			}
			return nil, fmt.Errorf("reading issues for %q: %w", projectID, err)
		}
		filtered := filterIssuesForMCP(issues, false, false, "", "", 0)
		return jsonResourceResult(req.Params.URI, mcpListIssuesOutput{
			ProjectID:   projectID,
			SchemaDrift: s.hasSchemaDrift(projectID),
			Count:       len(filtered),
			Issues:      filtered,
		})
	})
}

func parseBeadsProjectIssuesURI(uri string) (string, bool) {
	rest, ok := strings.CutPrefix(uri, "beads://projects/")
	if !ok {
		return "", false
	}
	projectID, ok := strings.CutSuffix(rest, "/issues")
	if !ok || projectID == "" || strings.Contains(projectID, "/") {
		return "", false
	}
	return projectID, true
}

func (s *server) listProjectsForMCP(ctx context.Context) (mcpProjectsOutput, error) {
	var projects []string
	if s.catalog != nil {
		var err error
		projects, err = s.catalog.Projects(ctx)
		if err != nil {
			return mcpProjectsOutput{}, fmt.Errorf("listing projects: %w", err)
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
	return mcpProjectsOutput{
		Projects:       projects,
		GitHubProjects: ghProjects,
	}, nil
}

var (
	errInvalidMCPProject = errors.New("invalid project_id")
	errUnknownMCPProject = errors.New("unknown project")
	errMCPIssueNotFound  = errors.New("issue not found")
)

func (s *server) hasSchemaDrift(projectID string) bool {
	if strings.HasPrefix(projectID, "gh:") || s.workspaces == nil {
		return false
	}
	return s.workspaces.HasSchemaDrift(projectID)
}

func (s *server) validateFederatedProject(ctx context.Context, projectID string) error {
	if !idPattern.MatchString(projectID) {
		return errInvalidMCPProject
	}
	if s.catalog == nil {
		return fmt.Errorf("%w %q", errUnknownMCPProject, projectID)
	}
	known, err := s.catalog.Contains(ctx, projectID)
	if err != nil {
		return fmt.Errorf("checking project %q: %w", projectID, err)
	}
	if !known {
		return fmt.Errorf("%w %q", errUnknownMCPProject, projectID)
	}
	return nil
}

func (s *server) fetchGitHubSnapshotForMCP(ctx context.Context, rawID, userToken string, forceRefresh bool) (*jsonlSnapshot, error) {
	repo, ok := parseGitHubProjectID(rawID)
	if !ok {
		return nil, errInvalidMCPProject
	}
	if s.github == nil {
		return nil, fmt.Errorf("%w %q", errUnknownMCPProject, rawID)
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

func filterIssuesForMCP(issues []issue, includeAll, readyOnly bool, surfaceFilter, assigneeFilter string, limit int) []mcpIssueItem {
	statusByID := make(map[string]string, len(issues))
	for _, iss := range issues {
		statusByID[iss.ID] = iss.Status
	}

	wantSurface := strings.ToLower(strings.TrimSpace(surfaceFilter))
	wantAssignee := strings.ToLower(strings.TrimSpace(assigneeFilter))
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
		if wantAssignee != "" {
			gotAssignee := strings.ToLower(strings.TrimSpace(iss.Assignee))
			if wantAssignee == "unassigned" {
				if gotAssignee != "" {
					continue
				}
			} else if gotAssignee != wantAssignee {
				continue
			}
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
			CommentCount: iss.CommentCount,
		})
	}
	if readyOnly || wantSurface != "" || wantAssignee != "" {
		slices.SortFunc(out, func(a, b mcpIssueItem) int {
			if c := cmp.Compare(a.Priority, b.Priority); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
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

func toolErrorResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
	}
}

// mcpToolError maps domain, validation, GitHub, and bd schema errors onto
// recoverable MCP tool results (IsError: true) without leaking internal paths,
// bucket URIs, or raw stderr to callers.
func (s *server) mcpToolError(ctx context.Context, projectID, op string, err error) *mcp.CallToolResult {
	if info, ok := classifyBdSchemaError(err); ok {
		telemetry.LoggerFromContext(ctx, s.log()).WarnContext(ctx, "mcp tool schema error",
			"op", op, "project_id", projectID, "code", info.Code, "error", err)
		return toolErrorResult(info.Error)
	}
	switch {
	case errors.Is(err, errInvalidMCPProject), errors.Is(err, errUnknownMCPProject):
		return toolErrorResult(err.Error())
	case errors.Is(err, errInvalidGitHubToken):
		return toolErrorResult("invalid GitHub token")
	case errors.Is(err, errGitHubUnauthorized):
		return toolErrorResult("GitHub authentication failed; check X-GitHub-Token permissions")
	case errors.Is(err, errGitHubNotFound):
		return toolErrorResult("GitHub repository or .beads/issues.jsonl not found")
	case errors.Is(err, context.DeadlineExceeded):
		telemetry.LoggerFromContext(ctx, s.log()).WarnContext(ctx, "mcp tool timed out",
			"op", op, "project_id", projectID, "error", err)
		return toolErrorResult("bd command timed out")
	default:
		if op == "bd sync" {
			if bdErr, ok := errors.AsType[*bdError](err); ok {
				switch bdErr.ExitCode {
				case syncExitConflict:
					telemetry.LoggerFromContext(ctx, s.log()).WarnContext(ctx, "mcp bd sync conflict",
						"op", op, "project_id", projectID, "exit_code", bdErr.ExitCode, "error", err)
					return toolErrorResult("bd sync failed: merge conflict; resolve it manually with bd/dolt")
				case syncExitRetry:
					telemetry.LoggerFromContext(ctx, s.log()).WarnContext(ctx, "mcp bd sync busy",
						"op", op, "project_id", projectID, "exit_code", bdErr.ExitCode, "error", err)
					return toolErrorResult("bd sync failed: sync busy; retry later")
				case syncExitStuckWork:
					telemetry.LoggerFromContext(ctx, s.log()).WarnContext(ctx, "mcp bd sync stuck",
						"op", op, "project_id", projectID, "exit_code", bdErr.ExitCode, "error", err)
					return toolErrorResult("bd sync failed: stuck working set; operator action required")
				}
			}
		}
		telemetry.LoggerFromContext(ctx, s.log()).WarnContext(ctx, "mcp tool failed",
			"op", op, "project_id", projectID, "error", err)
		return toolErrorResult(op + " failed")
	}
}

func unwrapJSONEnvelope(out []byte) []byte {
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	raw := bytes.TrimSpace(out)
	if err := json.Unmarshal(raw, &env); err == nil && len(env.Data) > 0 {
		return bytes.TrimSpace(env.Data)
	}
	return raw
}

func mcpIssueDetailsFromJSONL(det jsonlIssueDetails) mcpIssueDetails {
	commentCount := det.CommentCount
	if commentCount == 0 && len(det.Comments) > 0 {
		commentCount = len(det.Comments)
	}
	return mcpIssueDetails{
		ID:                 det.ID,
		Title:              det.Title,
		Description:        det.Description,
		Notes:              det.Notes,
		Design:             det.Design,
		AcceptanceCriteria: det.AcceptanceCriteria,
		Status:             det.Status,
		Priority:           det.Priority,
		IssueType:          det.IssueType,
		Surface:            classifySurface(det.Labels),
		Assignee:           det.Assignee,
		Owner:              det.Owner,
		CreatedBy:          det.CreatedBy,
		CreatedAt:          det.CreatedAt,
		UpdatedAt:          det.UpdatedAt,
		StartedAt:          det.StartedAt,
		ClosedAt:           det.ClosedAt,
		CloseReason:        det.CloseReason,
		Parent:             det.Parent,
		Labels:             slices.Clone(det.Labels),
		Comments:           slices.Clone(det.Comments),
		Dependencies:       slices.Clone(det.Dependencies),
		Dependents:         slices.Clone(det.Dependents),
		DependencyCount:    det.DependencyCount,
		DependentCount:     det.DependentCount,
		CommentCount:       commentCount,
	}
}

// decodeShowIssueDetails decodes `bd show --json` output into a single typed
// mcpIssueDetails object, unwrapping both the optional `{"data": ...}` envelope
// and the 1-element JSON array `[{...}]` that `bd show --json` emits for GCS
// workspaces so GCS and GitHub projects expose an identical schema.
func decodeShowIssueDetails(out []byte) (mcpIssueDetails, error) {
	raw := unwrapJSONEnvelope(out)
	var det mcpIssueDetails
	if len(raw) > 0 && raw[0] == '[' {
		var list []mcpIssueDetails
		if err := json.Unmarshal(raw, &list); err != nil {
			return mcpIssueDetails{}, fmt.Errorf("decoding bd show array: %w", err)
		}
		if len(list) == 0 {
			return mcpIssueDetails{}, errMCPIssueNotFound
		}
		det = list[0]
	} else {
		if err := json.Unmarshal(raw, &det); err != nil {
			return mcpIssueDetails{}, fmt.Errorf("decoding bd show object: %w", err)
		}
	}
	det.Surface = classifySurface(det.Labels)
	if det.CommentCount == 0 && len(det.Comments) > 0 {
		det.CommentCount = len(det.Comments)
	}
	return det, nil
}

// decodeProjectStatusSummary decodes `bd status --json` output into a typed
// mcpProjectStatusSummary, handling both `{"summary": {...}}` and flat summary
// JSON payloads.
func decodeProjectStatusSummary(out []byte) (mcpProjectStatusSummary, error) {
	raw := unwrapJSONEnvelope(out)
	var wrapped struct {
		Summary *mcpProjectStatusSummary `json:"summary"`
	}
	if err := json.Unmarshal(raw, &wrapped); err == nil && wrapped.Summary != nil {
		return *wrapped.Summary, nil
	}
	var flat mcpProjectStatusSummary
	if err := json.Unmarshal(raw, &flat); err != nil {
		return mcpProjectStatusSummary{}, fmt.Errorf("decoding bd status summary: %w", err)
	}
	return flat, nil
}

func jsonResourceResult(uri string, v any) (*mcp.ReadResourceResult, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("encoding resource %q: %w", uri, err)
	}
	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{{
			URI:      uri,
			MIMEType: "application/json",
			Text:     string(raw),
		}},
	}, nil
}

func decodeRawEnvelopeValue(out []byte) any {
	raw := unwrapJSONEnvelope(out)
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return strings.TrimSpace(string(out))
	}
	return decoded
}
