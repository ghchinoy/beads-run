package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
)

// idPattern matches acceptable project and issue IDs. Requiring a leading
// alphanumeric rejects ".", "..", and anything bd could parse as a flag.
var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// openStatuses is the filter used by the default (non-"all") issue views.
const openStatuses = "open,in_progress,blocked,deferred"

// server holds the dependencies shared by all HTTP handlers.
type server struct {
	catalog    *projectCatalog
	workspaces *workspaceManager
	runner     bdRunner
	uiDir      string
}

// routes returns the service's HTTP handler.
func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(r.Context(), w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /api/projects", s.handleListProjects)
	mux.HandleFunc("GET /api/projects/{project_id}/issues", s.bdHandler("list", "--status", openStatuses, "--limit", "0", "--json"))
	mux.HandleFunc("GET /api/projects/{project_id}/issues/all", s.bdHandler("list", "--all", "--limit", "0", "--json"))
	mux.HandleFunc("GET /api/projects/{project_id}/issues/{issue_id}", s.handleGetIssue)
	mux.HandleFunc("GET /api/projects/{project_id}/epics", s.bdHandler("epic", "status", "--json"))
	mux.HandleFunc("GET /api/projects/{project_id}/status", s.bdHandler("status", "--json"))
	mux.HandleFunc("GET /api/projects/{project_id}/graph", s.handleGraph)
	mux.HandleFunc("POST /api/projects/{project_id}/sync", s.handleSync)
	mux.Handle("GET /", http.FileServer(http.Dir(s.uiDir)))
	return mux
}

func (s *server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	projects, err := s.catalog.Projects(r.Context())
	if err != nil {
		slog.ErrorContext(r.Context(), "listing projects", "error", err)
		writeError(r.Context(), w, http.StatusBadGateway, "failed to list projects")
		return
	}
	writeJSON(r.Context(), w, http.StatusOK, map[string]any{"projects": projects})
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
		writeRaw(r.Context(), w, http.StatusOK, out)
	}
}

func (s *server) handleGetIssue(w http.ResponseWriter, r *http.Request) {
	issueID := r.PathValue("issue_id")
	if !idPattern.MatchString(issueID) {
		writeError(r.Context(), w, http.StatusBadRequest, "invalid issue_id")
		return
	}
	projectID, ok := s.resolveProject(w, r)
	if !ok {
		return
	}
	// "--" ends flag parsing so the ID can never be read as a flag.
	out, err := s.run(r.Context(), projectID, "show", "--json", "--", issueID)
	if bdErr, isBdErr := errors.AsType[*bdError](err); isBdErr && bdErr.EnvelopeError() != "" {
		// bd reports unknown IDs as a JSON error envelope on stdout.
		slog.InfoContext(r.Context(), "issue not found", "project", projectID, "issue", issueID, "error", err)
		writeError(r.Context(), w, http.StatusNotFound, "issue not found")
		return
	}
	if err != nil {
		writeBdFailure(r.Context(), w, projectID, err)
		return
	}
	writeRaw(r.Context(), w, http.StatusOK, out)
}

func (s *server) handleGraph(w http.ResponseWriter, r *http.Request) {
	args := []string{"list", "--status", openStatuses, "--limit", "0", "--json"}
	if r.URL.Query().Get("all") == "true" {
		args = []string{"list", "--all", "--limit", "0", "--json"}
	}
	projectID, ok := s.resolveProject(w, r)
	if !ok {
		return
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
	writeJSON(r.Context(), w, http.StatusOK, buildIssueGraph(issues))
}

// handleSync runs one `bd sync` cycle (pull, conflict check, push) and maps
// its documented exit codes onto HTTP statuses.
func (s *server) handleSync(w http.ResponseWriter, r *http.Request) {
	projectID, ok := s.resolveProject(w, r)
	if !ok {
		return
	}
	out, err := s.run(r.Context(), projectID, "sync", "--json")
	if err == nil {
		writeRaw(r.Context(), w, http.StatusOK, out)
		return
	}
	slog.ErrorContext(r.Context(), "bd sync failed", "project", projectID, "error", err)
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

// writeBdFailure logs err in full and sends the client a generic message, so
// bd/GCS internals (paths, bucket names, stderr) are not exposed.
func writeBdFailure(ctx context.Context, w http.ResponseWriter, projectID string, err error) {
	slog.ErrorContext(ctx, "bd command failed", "project", projectID, "error", err)
	if errors.Is(err, context.DeadlineExceeded) {
		writeError(ctx, w, http.StatusGatewayTimeout, "bd command timed out")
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
