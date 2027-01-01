package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ghchinoy/mcpkit/netsec"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// idPattern matches acceptable project and issue IDs. Requiring a leading
// alphanumeric rejects ".", "..", and anything bd could parse as a flag.
var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// commitHashPattern matches Dolt 32-character lowercase alphanumeric hashes.
var commitHashPattern = regexp.MustCompile(`^[a-z0-9]{32}$`)

// openStatuses is the filter used by the default (non-"all") issue views.
const openStatuses = "open,in_progress,blocked,deferred"

// schemaDriftHeader is set on federated project responses when the remote
// triggered a stomped-merge schema-drift re-clone.
const schemaDriftHeader = "X-Beads-Schema-Drift"

const (
	// remoteTimelineSQL queries the shared remote tracking ref so the timeline
	// excludes container-local commits ("bd init", local pull merges) whose
	// hashes only exist on a single Cloud Run instance.
	remoteTimelineSQL = "SELECT commit_hash, committer, message, date FROM dolt_log('remotes/origin/main') ORDER BY date ASC;"
	// localTimelineSQL is used when remotes/origin/main is unavailable (for
	// example, a local-only database or a non-main default branch).
	localTimelineSQL = "SELECT commit_hash, committer, message, date FROM dolt_log ORDER BY date ASC;"
)

// server holds the dependencies shared by all HTTP handlers.
type server struct {
	baseGCSURI      string
	bdVersion       string
	doltVersion     string
	catalog         *projectCatalog
	workspaces      *workspaceManager
	runner          bdRunner
	github          *githubSource
	uiDir           string
	logger          *slog.Logger
	mcpServer       *mcp.Server
	mcpOnce         sync.Once
	mcpLimiter      *netsec.IPRateLimiter
	mcpMaxBodyBytes int64
}

func (s *server) log() *slog.Logger {
	if s.logger != nil {
		return s.logger
	}
	return slog.Default()
}

type serviceCapabilities struct {
	GCSFederated   bool `json:"gcs_federated"`
	GitHubJSONL    bool `json:"github_jsonl"`
	DoltTimeTravel bool `json:"dolt_time_travel"`
	MCPHTTP        bool `json:"mcp_http"`
}

type serviceInfo struct {
	Service                 string              `json:"service"`
	Version                 string              `json:"version"`
	BdVersion               string              `json:"bd_version,omitempty"`
	DoltVersion             string              `json:"dolt_version,omitempty"`
	BaseGCSURI              string              `json:"base_gcs_uri"`
	FederatedRemoteTemplate string              `json:"federated_remote_template"`
	OnboardingCommand       string              `json:"onboarding_command"`
	Capabilities            serviceCapabilities `json:"capabilities"`
}

func (s *server) serviceInfoPayload() serviceInfo {
	base := strings.TrimRight(s.baseGCSURI, "/")
	tmpl := ""
	cmd := ""
	if base != "" {
		tmpl = base + "/<project_id>"
		cmd = fmt.Sprintf("bd dolt remote add origin %s/<project_id> && bd dolt push --no-adopt", base)
	}
	return serviceInfo{
		Service:                 "beads-run",
		Version:                 version,
		BdVersion:               resolveRuntimeVersion(s.bdVersion, bdVersion),
		DoltVersion:             resolveRuntimeVersion(s.doltVersion, doltVersion),
		BaseGCSURI:              base,
		FederatedRemoteTemplate: tmpl,
		OnboardingCommand:       cmd,
		Capabilities: serviceCapabilities{
			GCSFederated:   base != "",
			GitHubJSONL:    true,
			DoltTimeTravel: base != "",
			MCPHTTP:        true,
		},
	}
}

// routes returns the service's HTTP handler.
func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(r.Context(), w, http.StatusOK, map[string]string{
			"status":  "ok",
			"version": version,
		})
	})
	mux.HandleFunc("GET /api/info", s.handleInfo)
	mux.HandleFunc("GET /api/summary", s.handleSummary)
	mux.HandleFunc("GET /api/projects", s.handleListProjects)
	mux.HandleFunc("GET /api/projects/{project_id}/issues", s.handleListIssues(false))
	mux.HandleFunc("GET /api/projects/{project_id}/issues/all", s.handleListIssues(true))
	mux.HandleFunc("GET /api/projects/{project_id}/ready", s.handleReady)
	mux.HandleFunc("GET /api/projects/{project_id}/issues/{issue_id}", s.handleShowIssue)
	mux.HandleFunc("GET /api/projects/{project_id}/epics", s.handleEpics)
	mux.HandleFunc("GET /api/projects/{project_id}/status", s.handleStatus)
	mux.HandleFunc("GET /api/projects/{project_id}/graph", s.handleGraph)
	mux.HandleFunc("GET /api/projects/{project_id}/timeline", s.handleTimeline)
	mux.HandleFunc("POST /api/projects/{project_id}/sync", s.handleSync)
	mcpH := s.mcpHandler()
	mux.Handle("POST /mcp", mcpH)
	mux.Handle("GET /mcp", mcpH)
	mux.Handle("DELETE /mcp", mcpH)
	mux.Handle("GET /", http.FileServer(http.Dir(s.uiDir)))
	return withSecurityHeaders(mux)
}

func (s *server) handleInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(r.Context(), w, http.StatusOK, s.serviceInfoPayload())
}

type projectSummaryEntry struct {
	ID           string `json:"id"`
	Source       string `json:"source"`
	Cached       bool   `json:"cached"`
	Open         int    `json:"open"`
	Ready        int    `json:"ready"`
	InProgress   int    `json:"in_progress"`
	Blocked      int    `json:"blocked"`
	SchemaDrift  bool   `json:"schema_drift,omitempty"`
	LastSyncedAt string `json:"last_synced_at,omitempty"`
	Error        string `json:"error,omitempty"`
	ErrorCode    string `json:"error_code,omitempty"`
}

func (s *server) handleSummary(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	gcsProjects, err := s.catalog.Projects(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "listing projects for summary", "error", err)
		writeError(ctx, w, http.StatusBadGateway, "failed to list projects")
		return
	}
	var ghProjects []string
	if s.github != nil {
		ghProjects = s.github.WatchedIDs()
	}

	results := make([]projectSummaryEntry, 0, len(gcsProjects)+len(ghProjects))
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		sem = make(chan struct{}, 4)
	)

	for _, id := range gcsProjects {
		wg.Add(1)
		go func(projectID string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			entry := s.summarizeGCSProject(ctx, projectID)
			mu.Lock()
			results = append(results, entry)
			mu.Unlock()
		}(id)
	}

	for _, rawID := range ghProjects {
		wg.Add(1)
		go func(ghID string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			entry := s.summarizeGitHubProject(ctx, ghID)
			mu.Lock()
			results = append(results, entry)
			mu.Unlock()
		}(rawID)
	}

	wg.Wait()
	slices.SortFunc(results, func(a, b projectSummaryEntry) int {
		if c := cmp.Compare(a.Source, b.Source); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})

	writeJSON(ctx, w, http.StatusOK, map[string]any{
		"generated_at": time.Now().UTC().Format(time.RFC3339),
		"projects":     results,
	})
}

func (s *server) summarizeGCSProject(ctx context.Context, projectID string) projectSummaryEntry {
	entry := projectSummaryEntry{ID: projectID, Source: "gcs"}
	cached, lastPull, drift := s.workspaces.WorkspaceStatus(projectID)
	entry.Cached = cached
	entry.SchemaDrift = drift
	if !lastPull.IsZero() {
		entry.LastSyncedAt = lastPull.UTC().Format(time.RFC3339)
	}
	if !cached {
		return entry
	}
	out, runErr := s.run(ctx, projectID, "list", "--all", "--limit", "0", "--brief", "--json")
	if runErr != nil {
		slog.WarnContext(ctx, "summary list failed", "project", projectID, "error", runErr)
		if info, ok := classifyBdSchemaError(runErr); ok {
			entry.Error = info.Error
			entry.ErrorCode = info.Code
			return entry
		}
		entry.Error = "failed to read cached workspace"
		return entry
	}
	issues, decErr := decodeIssueList(out)
	if decErr != nil {
		slog.WarnContext(ctx, "summary decode failed", "project", projectID, "error", decErr)
		entry.Error = "unexpected bd output"
		return entry
	}
	entry.Open, entry.Ready, entry.InProgress, entry.Blocked = summarizeIssues(issues)
	_, updatedPull, updatedDrift := s.workspaces.WorkspaceStatus(projectID)
	entry.SchemaDrift = updatedDrift
	if !updatedPull.IsZero() {
		entry.LastSyncedAt = updatedPull.UTC().Format(time.RFC3339)
	}
	return entry
}

func (s *server) summarizeGitHubProject(ctx context.Context, ghID string) projectSummaryEntry {
	entry := projectSummaryEntry{ID: ghID, Source: "github"}
	repo, ok := parseGitHubProjectID(ghID)
	if !ok {
		entry.Error = "invalid github project id"
		return entry
	}
	snap, _, snapErr := s.github.Snapshot(ctx, repo, "", false)
	if snapErr != nil {
		slog.WarnContext(ctx, "summary github snapshot failed", "project", ghID, "error", snapErr)
		entry.Error = "failed to fetch github issues"
		return entry
	}
	entry.Cached = true
	entry.Open, entry.Ready, entry.InProgress, entry.Blocked = summarizeIssues(snap.graphIssues(true))
	return entry
}

func summarizeIssues(issues []issue) (open, ready, inProgress, blocked int) {
	statusByID := make(map[string]string, len(issues))
	for _, iss := range issues {
		statusByID[iss.ID] = iss.Status
	}
	for _, iss := range issues {
		switch iss.Status {
		case "closed":
			continue
		case "in_progress":
			open++
			inProgress++
		case "blocked":
			open++
			blocked++
		case "open":
			open++
			if isIssueReady(iss, statusByID) {
				ready++
			} else {
				blocked++
			}
		default:
			open++
		}
	}
	return open, ready, inProgress, blocked
}

func (s *server) handleReady(w http.ResponseWriter, r *http.Request) {
	limit := 0
	if rawLimit := r.URL.Query().Get("limit"); rawLimit != "" {
		n, err := strconv.Atoi(rawLimit)
		if err != nil || n < 0 {
			writeError(r.Context(), w, http.StatusBadRequest, "invalid limit")
			return
		}
		limit = n
	}
	surface := r.URL.Query().Get("surface")
	assignee := r.URL.Query().Get("assignee")

	var (
		projectID string
		issues    []issue
	)
	if isGitHubProject(r) {
		snap, ok := s.resolveGitHubRepo(w, r)
		if !ok {
			return
		}
		projectID = r.PathValue("project_id")
		issues = snap.graphIssues(true)
	} else {
		var ok bool
		projectID, ok = s.resolveProject(w, r)
		if !ok {
			return
		}
		out, err := s.run(r.Context(), projectID, "list", "--all", "--limit", "0", "--brief", "--json")
		if err != nil {
			writeBdFailure(r.Context(), w, projectID, err)
			return
		}
		issues, err = decodeIssueList(out)
		if err != nil {
			slog.ErrorContext(r.Context(), "decoding issues for ready", "error", err)
			writeError(r.Context(), w, http.StatusBadGateway, "unexpected bd output")
			return
		}
		s.setWorkspaceHeaders(w, projectID)
	}

	ready := filterReadyIssues(issues, surface, assignee, limit)
	writeJSON(r.Context(), w, http.StatusOK, map[string]any{
		"schema_version": 1,
		"project_id":     projectID,
		"count":          len(ready),
		"data":           ready,
	})
}

func filterReadyIssues(issues []issue, surface, assignee string, limit int) []mcpIssueItem {
	items := filterIssuesForMCP(issues, true, true, surface)
	wantAssignee := strings.ToLower(strings.TrimSpace(assignee))
	if wantAssignee != "" {
		filtered := make([]mcpIssueItem, 0, len(items))
		for _, item := range items {
			got := strings.ToLower(strings.TrimSpace(item.Assignee))
			if wantAssignee == "unassigned" {
				if got == "" {
					filtered = append(filtered, item)
				}
			} else if got == wantAssignee {
				filtered = append(filtered, item)
			}
		}
		items = filtered
	}
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items
}

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		next.ServeHTTP(w, r)
	})
}

func (s *server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	refreshParam := r.URL.Query().Get("refresh")
	var (
		projects []string
		err      error
	)
	if refreshParam == "1" || refreshParam == "true" {
		projects, err = s.catalog.Refresh(r.Context())
	} else {
		projects, err = s.catalog.Projects(r.Context())
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "listing projects", "error", err)
		writeError(r.Context(), w, http.StatusBadGateway, "failed to list projects")
		return
	}
	resp := map[string]any{"projects": projects}
	if ghIDs := s.github.WatchedIDs(); len(ghIDs) > 0 {
		resp["github_projects"] = ghIDs
	}
	writeJSON(r.Context(), w, http.StatusOK, resp)
}

func (s *server) handleListIssues(all bool) http.HandlerFunc {
	args := []string{"list", "--status", openStatuses, "--limit", "0", "--brief", "--json"}
	if all {
		args = []string{"list", "--all", "--limit", "0", "--brief", "--json"}
	}
	bdFallback := s.bdHandler(args...)
	return func(w http.ResponseWriter, r *http.Request) {
		if isGitHubProject(r) {
			snap, ok := s.resolveGitHubRepo(w, r)
			if !ok {
				return
			}
			issues := snap.open
			if all {
				issues = snap.all
			}
			writeEnvelope(r.Context(), w, issues)
			return
		}
		bdFallback(w, r)
	}
}

func (s *server) handleEpics(w http.ResponseWriter, r *http.Request) {
	if isGitHubProject(r) {
		snap, ok := s.resolveGitHubRepo(w, r)
		if !ok {
			return
		}
		writeEnvelope(r.Context(), w, snap.epics)
		return
	}
	s.bdHandler("epic", "status", "--json")(w, r)
}

func (s *server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if isGitHubProject(r) {
		snap, ok := s.resolveGitHubRepo(w, r)
		if !ok {
			return
		}
		writeEnvelope(r.Context(), w, snap.statusSummary())
		return
	}
	s.bdHandler("status", "--json")(w, r)
}

// bdHandler returns a handler that runs a fixed bd command in the requested
// project's workspace and proxies its JSON output unchanged.
func (s *server) bdHandler(args ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		projectID, ok := s.resolveProject(w, r)
		if !ok {
			return
		}
		out, err := s.run(r.Context(), projectID, args...)
		if err != nil {
			writeBdFailure(r.Context(), w, projectID, err)
			return
		}
		s.setWorkspaceHeaders(w, projectID)
		writeRaw(r.Context(), w, http.StatusOK, out)
	}
}

func (s *server) handleShowIssue(w http.ResponseWriter, r *http.Request) {
	issueID := r.PathValue("issue_id")
	if !idPattern.MatchString(issueID) {
		writeError(r.Context(), w, http.StatusBadRequest, "invalid issue_id")
		return
	}
	if isGitHubProject(r) {
		snap, ok := s.resolveGitHubRepo(w, r)
		if !ok {
			return
		}
		det, found := snap.details[issueID]
		if !found {
			writeError(r.Context(), w, http.StatusNotFound, "issue not found")
			return
		}
		writeEnvelope(r.Context(), w, []jsonlIssueDetails{det})
		return
	}
	projectID, ok := s.resolveProject(w, r)
	if !ok {
		return
	}
	// "--" ends flag parsing so the ID can never be read as a flag.
	out, err := s.run(r.Context(), projectID, "show", "--json", "--", issueID)
	if _, isSchema := classifyBdSchemaError(err); !isSchema {
		if bdErr, isBdErr := errors.AsType[*bdError](err); isBdErr && bdErr.EnvelopeError() != "" {
			// bd reports unknown IDs as a JSON error envelope on stdout.
			slog.InfoContext(r.Context(), "issue not found", "project", projectID, "issue", issueID, "error", err)
			writeError(r.Context(), w, http.StatusNotFound, "issue not found")
			return
		}
	}
	if err != nil {
		writeBdFailure(r.Context(), w, projectID, err)
		return
	}
	s.setWorkspaceHeaders(w, projectID)
	writeRaw(r.Context(), w, http.StatusOK, out)
}

func (s *server) handleGraph(w http.ResponseWriter, r *http.Request) {
	if isGitHubProject(r) {
		snap, ok := s.resolveGitHubRepo(w, r)
		if !ok {
			return
		}
		includeAll := r.URL.Query().Get("all") == "true"
		writeJSON(r.Context(), w, http.StatusOK, buildIssueGraph(snap.graphIssues(includeAll)))
		return
	}
	projectID, ok := s.resolveProject(w, r)
	if !ok {
		return
	}
	if asOf := r.URL.Query().Get("as_of"); asOf != "" {
		s.handleGraphAsOf(w, r, projectID, asOf)
		return
	}
	args := []string{"list", "--status", openStatuses, "--limit", "0", "--brief", "--json"}
	if r.URL.Query().Get("all") == "true" {
		args = []string{"list", "--all", "--limit", "0", "--brief", "--json"}
	}
	out, err := s.run(r.Context(), projectID, args...)
	if err != nil {
		writeBdFailure(r.Context(), w, projectID, err)
		return
	}
	issues, err := decodeIssueList(out)
	if err != nil {
		slog.ErrorContext(r.Context(), "decoding issues for graph", "error", err)
		writeError(r.Context(), w, http.StatusBadGateway, "unexpected bd output")
		return
	}
	s.setWorkspaceHeaders(w, projectID)
	writeJSON(r.Context(), w, http.StatusOK, buildIssueGraph(issues))
}

func (s *server) handleGraphAsOf(w http.ResponseWriter, r *http.Request, projectID, asOf string) {
	if !commitHashPattern.MatchString(asOf) {
		writeError(r.Context(), w, http.StatusBadRequest, "invalid as_of commit hash")
		return
	}
	issuesSQL := fmt.Sprintf("SELECT id, title, status, priority, issue_type, assignee FROM issues AS OF '%s';", asOf)
	out, err := s.run(r.Context(), projectID, "sql", "--json", "-q", issuesSQL)
	if err != nil && isCommitNotFound(err) {
		if refreshed, refreshErr := s.workspaces.Refresh(r.Context(), projectID); refreshErr != nil {
			slog.WarnContext(r.Context(), "refreshing workspace after missing as_of commit",
				"project", projectID, "as_of", asOf, "error", refreshErr)
		} else if refreshed {
			out, err = s.run(r.Context(), projectID, "sql", "--json", "-q", issuesSQL)
		}
	}
	if err != nil {
		if isTableNotFound(err, "issues") {
			s.setWorkspaceHeaders(w, projectID)
			writeJSON(r.Context(), w, http.StatusOK, issueGraph{Nodes: []graphNode{}, Edges: []graphEdge{}})
			return
		}
		if isCommitNotFound(err) {
			slog.InfoContext(r.Context(), "as_of commit not found", "project", projectID, "as_of", asOf, "error", err)
			writeError(r.Context(), w, http.StatusNotFound, "commit not found")
			return
		}
		writeBdFailure(r.Context(), w, projectID, err)
		return
	}

	type sqlIssue struct {
		ID        string  `json:"id"`
		Title     string  `json:"title"`
		Status    string  `json:"status"`
		Priority  int     `json:"priority"`
		IssueType string  `json:"issue_type"`
		Assignee  *string `json:"assignee"`
	}
	var issueEnv struct {
		Data []sqlIssue `json:"data"`
	}
	if err := json.Unmarshal(out, &issueEnv); err != nil {
		slog.ErrorContext(r.Context(), "decoding as_of issues", "error", err)
		writeError(r.Context(), w, http.StatusBadGateway, "unexpected bd output")
		return
	}

	issues := make([]issue, len(issueEnv.Data))
	issueMap := make(map[string]*issue, len(issueEnv.Data))
	for i, si := range issueEnv.Data {
		assignee := ""
		if si.Assignee != nil {
			assignee = *si.Assignee
		}
		issues[i] = issue{
			ID:        si.ID,
			Title:     si.Title,
			Status:    si.Status,
			Priority:  si.Priority,
			IssueType: si.IssueType,
			Assignee:  assignee,
		}
		issueMap[si.ID] = &issues[i]
	}

	s.populateAsOfDependencies(r.Context(), projectID, asOf, issueMap)
	s.setWorkspaceHeaders(w, projectID)
	writeJSON(r.Context(), w, http.StatusOK, buildIssueGraph(issues))
}

func (s *server) populateAsOfDependencies(ctx context.Context, projectID, asOf string, issueMap map[string]*issue) {
	depsSQL := fmt.Sprintf("SELECT * FROM dependencies AS OF '%s';", asOf)
	depsOut, err := s.run(ctx, projectID, "sql", "--json", "-q", depsSQL)
	if err != nil {
		if !isTableNotFound(err, "dependencies") {
			slog.WarnContext(ctx, "querying as_of dependencies", "project", projectID, "as_of", asOf, "error", err)
		}
		return
	}
	type rawDep struct {
		IssueID          string  `json:"issue_id"`
		DependsOnIssueID *string `json:"depends_on_issue_id"`
		DependsOnID      *string `json:"depends_on_id"`
		Type             string  `json:"type"`
	}
	var depsEnv struct {
		Data []rawDep `json:"data"`
	}
	if err := json.Unmarshal(depsOut, &depsEnv); err != nil {
		slog.WarnContext(ctx, "decoding as_of dependencies", "project", projectID, "as_of", asOf, "error", err)
		return
	}
	for _, dep := range depsEnv.Data {
		targetID := derefNonEmpty(dep.DependsOnIssueID, dep.DependsOnID)
		if targetID == "" {
			continue
		}
		iss, ok := issueMap[dep.IssueID]
		if !ok {
			continue
		}
		if dep.Type == depParentChild {
			iss.Parent = targetID
			continue
		}
		iss.Dependencies = append(iss.Dependencies, issueDependency{
			IssueID:     dep.IssueID,
			DependsOnID: targetID,
			Type:        dep.Type,
		})
	}
}

func derefNonEmpty(ptrs ...*string) string {
	for _, p := range ptrs {
		if p != nil && *p != "" {
			return *p
		}
	}
	return ""
}

type commitEntry struct {
	Hash      string `json:"hash"`
	Committer string `json:"committer"`
	Message   string `json:"message"`
	Date      string `json:"date"`
}

type projectTimeline struct {
	Flattened    bool          `json:"flattened"`
	TotalCommits int           `json:"total_commits"`
	Commits      []commitEntry `json:"commits"`
}

func (s *server) handleTimeline(w http.ResponseWriter, r *http.Request) {
	if isGitHubProject(r) {
		if _, ok := s.resolveGitHubRepo(w, r); !ok {
			return
		}
		writeJSON(r.Context(), w, http.StatusOK, projectTimeline{
			Flattened:    true,
			TotalCommits: 1,
			Commits:      []commitEntry{},
		})
		return
	}
	projectID, ok := s.resolveProject(w, r)
	if !ok {
		return
	}
	out, err := s.run(r.Context(), projectID, "sql", "--json", "-q", remoteTimelineSQL)
	if err != nil && isRemoteRefNotFound(err) {
		slog.InfoContext(r.Context(), "remote timeline ref unavailable; falling back to local dolt_log",
			"project", projectID, "error", err)
		out, err = s.run(r.Context(), projectID, "sql", "--json", "-q", localTimelineSQL)
	}
	if err != nil {
		writeBdFailure(r.Context(), w, projectID, err)
		return
	}

	var env struct {
		Data []struct {
			CommitHash string `json:"commit_hash"`
			Committer  string `json:"committer"`
			Message    string `json:"message"`
			Date       string `json:"date"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out, &env); err != nil {
		slog.ErrorContext(r.Context(), "decoding dolt_log", "error", err)
		writeError(r.Context(), w, http.StatusBadGateway, "unexpected bd output")
		return
	}

	commits := make([]commitEntry, len(env.Data))
	for i, c := range env.Data {
		commits[i] = commitEntry{
			Hash:      c.CommitHash,
			Committer: c.Committer,
			Message:   c.Message,
			Date:      c.Date,
		}
	}

	timeline := projectTimeline{
		Flattened:    len(commits) <= 1,
		TotalCommits: len(commits),
		Commits:      commits,
	}
	s.setWorkspaceHeaders(w, projectID)
	writeJSON(r.Context(), w, http.StatusOK, timeline)
}

func bdErrorContainsAny(err error, needles ...string) bool {
	bdErr, ok := errors.AsType[*bdError](err)
	if !ok {
		return false
	}
	for _, text := range []string{bdErr.EnvelopeError(), bdErr.Stderr} {
		lower := strings.ToLower(text)
		for _, needle := range needles {
			if strings.Contains(lower, needle) {
				return true
			}
		}
	}
	return false
}

func isTableNotFound(err error, table string) bool {
	return bdErrorContainsAny(err, "table not found: "+strings.ToLower(table))
}

func isRemoteRefNotFound(err error) bool {
	return bdErrorContainsAny(err, "branch not found", "ref not found", "invalid ref")
}

func isCommitNotFound(err error) bool {
	return bdErrorContainsAny(err, "target commit not found", "commit not found")
}

// handleSync runs one `bd sync` cycle (pull, conflict check, push) and maps
// its documented exit codes onto HTTP statuses. For GitHub-backed projects it
// forces a fresh fetch of .beads/issues.jsonl.
func (s *server) handleSync(w http.ResponseWriter, r *http.Request) {
	if isGitHubProject(r) {
		snap, ok := s.resolveGitHubRepoForce(w, r, true)
		if !ok {
			return
		}
		writeEnvelope(r.Context(), w, map[string]any{
			"status": "refreshed",
			"issues": len(snap.all),
		})
		return
	}
	projectID, ok := s.resolveProject(w, r)
	if !ok {
		return
	}
	out, err := s.run(r.Context(), projectID, "sync", "--json")
	if err == nil {
		if s.catalog != nil {
			s.catalog.Invalidate()
		}
		writeRaw(r.Context(), w, http.StatusOK, out)
		return
	}
	slog.ErrorContext(r.Context(), "bd sync failed", "project", projectID, "error", err)
	if info, ok := classifyBdSchemaError(err); ok {
		writeJSON(r.Context(), w, info.Status, info)
		return
	}
	bdErr, isBdErr := errors.AsType[*bdError](err)
	switch {
	case isBdErr && bdErr.ExitCode == syncExitConflict:
		writeError(r.Context(), w, http.StatusConflict, "merge conflict; resolve it manually with bd/dolt")
	case isBdErr && bdErr.ExitCode == syncExitRetry:
		w.Header().Set("Retry-After", "30")
		writeError(r.Context(), w, http.StatusServiceUnavailable, "sync busy; retry later")
	case isBdErr && bdErr.ExitCode == syncExitStuckWork:
		writeError(r.Context(), w, http.StatusInternalServerError, "stuck working set; operator action required")
	default:
		writeError(r.Context(), w, http.StatusInternalServerError, "sync failed")
	}
}

func isGitHubProject(r *http.Request) bool {
	return strings.HasPrefix(r.PathValue("project_id"), "gh:")
}

func (s *server) resolveGitHubRepo(w http.ResponseWriter, r *http.Request) (*jsonlSnapshot, bool) {
	return s.resolveGitHubRepoForce(w, r, false)
}

func (s *server) resolveGitHubRepoForce(w http.ResponseWriter, r *http.Request, forceRefresh bool) (*jsonlSnapshot, bool) {
	rawID := r.PathValue("project_id")
	repo, ok := parseGitHubProjectID(rawID)
	if !ok {
		writeError(r.Context(), w, http.StatusBadRequest, "invalid project_id")
		return nil, false
	}
	if s.github == nil {
		writeError(r.Context(), w, http.StatusNotFound, "unknown project")
		return nil, false
	}
	userToken := r.Header.Get(userTokenHeader)
	snap, isPrivate, err := s.github.Snapshot(r.Context(), repo, userToken, forceRefresh)
	if isPrivate {
		w.Header().Set("Cache-Control", "private, no-store")
	}
	switch {
	case errors.Is(err, errInvalidGitHubToken):
		writeError(r.Context(), w, http.StatusBadRequest, "invalid github token")
		return nil, false
	case errors.Is(err, errGitHubUnauthorized):
		writeError(r.Context(), w, http.StatusUnauthorized, "github authentication failed; check token permissions")
		return nil, false
	case errors.Is(err, errGitHubNotFound):
		writeError(r.Context(), w, http.StatusNotFound, "github repository or .beads/issues.jsonl not found")
		return nil, false
	case err != nil:
		slog.ErrorContext(r.Context(), "fetching github snapshot", "project", rawID, "error", err)
		writeError(r.Context(), w, http.StatusBadGateway, "failed to fetch github issues")
		return nil, false
	}
	return snap, true
}

func writeEnvelope(ctx context.Context, w http.ResponseWriter, data any) {
	writeJSON(ctx, w, http.StatusOK, map[string]any{
		"data":           data,
		"schema_version": 1,
	})
}

// resolveProject validates the {project_id} path value and checks that it is
// a known federated project. On failure it writes the response and returns
// false.
func (s *server) resolveProject(w http.ResponseWriter, r *http.Request) (string, bool) {
	projectID := r.PathValue("project_id")
	if !idPattern.MatchString(projectID) {
		writeError(r.Context(), w, http.StatusBadRequest, "invalid project_id")
		return "", false
	}
	known, err := s.catalog.Contains(r.Context(), projectID)
	if err != nil {
		slog.ErrorContext(r.Context(), "checking project", "project", projectID, "error", err)
		writeError(r.Context(), w, http.StatusBadGateway, "failed to list projects")
		return "", false
	}
	if !known {
		writeError(r.Context(), w, http.StatusNotFound, "unknown project")
		return "", false
	}
	return projectID, true
}

// setWorkspaceHeaders attaches diagnostic headers describing the workspace's
// sync posture without altering bd's JSON response envelope.
func (s *server) setWorkspaceHeaders(w http.ResponseWriter, projectID string) {
	if s.workspaces != nil && s.workspaces.HasSchemaDrift(projectID) {
		w.Header().Set(schemaDriftHeader, "true")
	}
}

// run executes bd with args in projectID's workspace.
func (s *server) run(ctx context.Context, projectID string, args ...string) ([]byte, error) {
	var out []byte
	err := s.workspaces.Do(ctx, projectID, func(dir string) error {
		var runErr error
		out, runErr = s.runner.Run(ctx, dir, args...)
		return runErr
	})
	return out, err
}

// writeBdFailure logs err in full and sends the client either a structured,
// client-safe schema remediation payload or a generic error, so bd/GCS
// internals (paths, bucket names, stderr) are never exposed.
func writeBdFailure(ctx context.Context, w http.ResponseWriter, projectID string, err error) {
	slog.ErrorContext(ctx, "bd command failed", "project", projectID, "error", err)
	if errors.Is(err, context.DeadlineExceeded) {
		writeError(ctx, w, http.StatusGatewayTimeout, "bd command timed out")
		return
	}
	if info, ok := classifyBdSchemaError(err); ok {
		writeJSON(ctx, w, info.Status, info)
		return
	}
	writeError(ctx, w, http.StatusInternalServerError, "bd command failed")
}

func writeJSON(ctx context.Context, w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		slog.ErrorContext(ctx, "encoding response", "error", err)
		http.Error(w, `{"error":"internal error"}`, http.StatusInternalServerError)
		return
	}
	writeRaw(ctx, w, status, body)
}

func writeRaw(ctx context.Context, w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := w.Write(body); err != nil {
		slog.DebugContext(ctx, "writing response", "error", err)
	}
}

func writeError(ctx context.Context, w http.ResponseWriter, status int, msg string) {
	writeJSON(ctx, w, status, map[string]string{"error": msg})
}
