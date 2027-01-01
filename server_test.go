package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestServerRoutes(t *testing.T) {
	const listOut = `{"data":[{"id":"proj-1","title":"T","status":"open","priority":2,"issue_type":"task"}],"schema_version":1}`
	notFound := &bdError{
		Args:     []string{"show"},
		ExitCode: 1,
		Stdout:   []byte(`{"data":{"error":"no issues found matching the provided IDs"}}`),
		Err:      errors.New("exit status 1"),
	}
	tests := []struct {
		name       string
		method     string
		path       string
		results    map[string]fakeResult
		wantStatus int
		wantBody   string // substring
		wantArgs   []string
	}{
		{
			name: "list_open_issues", method: "GET", path: "/api/projects/proj/issues",
			results:    map[string]fakeResult{"list": {out: []byte(listOut)}},
			wantStatus: http.StatusOK, wantBody: `"proj-1"`,
			wantArgs: []string{"list", "--status", openStatuses, "--limit", "0", "--brief", "--json"},
		},
		{
			name: "list_all_issues", method: "GET", path: "/api/projects/proj/issues/all",
			results:    map[string]fakeResult{"list": {out: []byte(listOut)}},
			wantStatus: http.StatusOK,
			wantArgs:   []string{"list", "--all", "--limit", "0", "--brief", "--json"},
		},
		{
			name: "show_issue", method: "GET", path: "/api/projects/proj/issues/proj-1",
			results:    map[string]fakeResult{"show": {out: []byte(listOut)}},
			wantStatus: http.StatusOK,
			wantArgs:   []string{"show", "--json", "--", "proj-1"},
		},
		{
			name: "show_missing_issue", method: "GET", path: "/api/projects/proj/issues/proj-404",
			results:    map[string]fakeResult{"show": {err: notFound}},
			wantStatus: http.StatusNotFound, wantBody: "issue not found",
		},
		{
			name: "issue_id_that_looks_like_a_flag", method: "GET", path: "/api/projects/proj/issues/--help",
			wantStatus: http.StatusBadRequest, wantBody: "invalid issue_id",
		},
		{
			name: "dot_dot_project", method: "GET", path: "/api/projects/..%2F..%2Fetc/issues",
			wantStatus: http.StatusBadRequest, wantBody: "invalid project_id",
		},
		{
			name: "unknown_project", method: "GET", path: "/api/projects/other/issues",
			wantStatus: http.StatusNotFound, wantBody: "unknown project",
		},
		{
			name: "bd_failure_hides_details", method: "GET", path: "/api/projects/proj/issues",
			results:    map[string]fakeResult{"list": {err: &bdError{Args: []string{"list"}, Stderr: "secret path /tmp/x", Err: errors.New("exit status 1")}}},
			wantStatus: http.StatusInternalServerError, wantBody: `"bd command failed"`,
		},
		{
			name: "graph", method: "GET", path: "/api/projects/proj/graph?all=true",
			results:    map[string]fakeResult{"list": {out: []byte(listOut)}},
			wantStatus: http.StatusOK, wantBody: `"nodes":[{"data":{"id":"proj-1"`,
			wantArgs: []string{"list", "--all", "--limit", "0", "--brief", "--json"},
		},
		{
			name: "epics", method: "GET", path: "/api/projects/proj/epics",
			results:    map[string]fakeResult{"epic": {out: []byte(`{"data":[]}`)}},
			wantStatus: http.StatusOK,
			wantArgs:   []string{"epic", "status", "--json"},
		},
		{
			name: "sync_ok", method: "POST", path: "/api/projects/proj/sync",
			results:    map[string]fakeResult{"sync": {out: []byte(`{"data":{}}`)}},
			wantStatus: http.StatusOK,
			wantArgs:   []string{"sync", "--json"},
		},
		{
			name: "sync_conflict", method: "POST", path: "/api/projects/proj/sync",
			results:    map[string]fakeResult{"sync": {err: &bdError{ExitCode: syncExitConflict, Err: errors.New("exit status 2")}}},
			wantStatus: http.StatusConflict,
		},
		{
			name: "sync_busy", method: "POST", path: "/api/projects/proj/sync",
			results:    map[string]fakeResult{"sync": {err: &bdError{ExitCode: syncExitRetry, Err: errors.New("exit status 3")}}},
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name: "sync_requires_post", method: "GET", path: "/api/projects/proj/sync",
			wantStatus: http.StatusNotFound, // Falls through to the UI file server.
		},
		{
			name: "healthz", method: "GET", path: "/healthz",
			wantStatus: http.StatusOK, wantBody: `"version":"` + version + `"`,
		},
		{
			name: "api_info", method: "GET", path: "/api/info",
			wantStatus: http.StatusOK, wantBody: `"service":"beads-run"`,
		},
		{
			name: "timeline_normal", method: "GET", path: "/api/projects/proj/timeline",
			results: map[string]fakeResult{
				remoteTimelineSQL: {
					out: []byte(`{"data":[{"commit_hash":"11111111111111111111111111111111","committer":"a","message":"init","date":"2026-05-18T00:00:00Z"},{"commit_hash":"22222222222222222222222222222222","committer":"b","message":"add","date":"2026-05-18T01:00:00Z"}]}`),
				},
			},
			wantStatus: http.StatusOK,
			wantBody:   `"flattened":false,"total_commits":2`,
			wantArgs:   []string{"sql", "--json", "-q", remoteTimelineSQL},
		},
		{
			name: "timeline_flattened", method: "GET", path: "/api/projects/proj/timeline",
			results: map[string]fakeResult{
				remoteTimelineSQL: {
					out: []byte(`{"data":[{"commit_hash":"11111111111111111111111111111111","committer":"a","message":"flattened snapshot","date":"2026-05-18T00:00:00Z"}]}`),
				},
			},
			wantStatus: http.StatusOK,
			wantBody:   `"flattened":true,"total_commits":1`,
			wantArgs:   []string{"sql", "--json", "-q", remoteTimelineSQL},
		},
		{
			name: "timeline_fallback_to_local_when_remote_ref_missing", method: "GET", path: "/api/projects/proj/timeline",
			results: map[string]fakeResult{
				remoteTimelineSQL: {
					err: &bdError{
						Args:     []string{"sql", "--json", "-q", remoteTimelineSQL},
						ExitCode: 1,
						Stdout:   []byte(`{"data":{"error":"query error: Error 1105 (HY000): branch not found: remotes/origin/main"}}`),
						Err:      errors.New("exit status 1"),
					},
				},
				localTimelineSQL: {
					out: []byte(`{"data":[{"commit_hash":"11111111111111111111111111111111","committer":"a","message":"local","date":"2026-05-18T00:00:00Z"}]}`),
				},
			},
			wantStatus: http.StatusOK,
			wantBody:   `"flattened":true,"total_commits":1`,
		},
		{
			name: "timeline_non_ref_error_does_not_fallback", method: "GET", path: "/api/projects/proj/timeline",
			results: map[string]fakeResult{
				remoteTimelineSQL: {
					err: &bdError{
						Args:     []string{"sql", "--json", "-q", remoteTimelineSQL},
						ExitCode: 1,
						Stdout:   []byte(`{"data":{"error":"dial tcp 127.0.0.1:3307: connect: connection refused"}}`),
						Err:      errors.New("exit status 1"),
					},
				},
				localTimelineSQL: {
					out: []byte(`{"data":[{"commit_hash":"11111111111111111111111111111111","committer":"a","message":"local","date":"2026-05-18T00:00:00Z"}]}`),
				},
			},
			wantStatus: http.StatusInternalServerError,
			wantBody:   `"bd command failed"`,
			wantArgs:   []string{"sql", "--json", "-q", remoteTimelineSQL},
		},
		{
			name: "graph_as_of_valid", method: "GET", path: "/api/projects/proj/graph?as_of=22222222222222222222222222222222",
			results: map[string]fakeResult{
				"SELECT id, title, status, priority, issue_type, assignee FROM issues AS OF '22222222222222222222222222222222';": {
					out: []byte(`{"data":[{"id":"proj-1","title":"T","status":"open","priority":2,"issue_type":"task","assignee":null}]}`),
				},
				"SELECT * FROM dependencies AS OF '22222222222222222222222222222222';": {
					out: []byte(`{"data":[]}`),
				},
			},
			wantStatus: http.StatusOK,
			wantBody:   `"nodes":[{"data":{"id":"proj-1"`,
		},
		{
			name: "graph_as_of_invalid_hash", method: "GET", path: "/api/projects/proj/graph?as_of=invalid-hash",
			wantStatus: http.StatusBadRequest,
			wantBody:   `"invalid as_of commit hash"`,
		},
		{
			name: "graph_as_of_table_not_found", method: "GET", path: "/api/projects/proj/graph?as_of=11111111111111111111111111111111",
			results: map[string]fakeResult{
				"SELECT id, title, status, priority, issue_type, assignee FROM issues AS OF '11111111111111111111111111111111';": {
					err: &bdError{
						Args:     []string{"sql"},
						ExitCode: 1,
						Stdout:   []byte(`{"data":{"error":"query error: Error 1146 (HY000): table not found: issues"}}`),
						Err:      errors.New("exit status 1"),
					},
				},
			},
			wantStatus: http.StatusOK,
			wantBody:   `{"nodes":[],"edges":[]}`,
		},
		{
			name: "graph_as_of_commit_not_found", method: "GET", path: "/api/projects/proj/graph?as_of=00000000000000000000000000000000",
			results: map[string]fakeResult{
				"SELECT id, title, status, priority, issue_type, assignee FROM issues AS OF '00000000000000000000000000000000';": {
					err: &bdError{
						Args:     []string{"sql"},
						ExitCode: 1,
						Stdout:   []byte(`{"data":{"error":"query error: Error 1105 (HY000): target commit not found"}}`),
						Err:      errors.New("exit status 1"),
					},
				},
			},
			wantStatus: http.StatusNotFound,
			wantBody:   `"commit not found"`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runner := &fakeRunner{results: tc.results}
			handler := newTestServer(t, runner).routes()

			req := httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			gotBody := rec.Body.String()
			if rec.Code != tc.wantStatus {
				t.Errorf("%s %s status = %d, want %d (body %q)", tc.method, tc.path, rec.Code, tc.wantStatus, gotBody)
			}
			if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("%s %s X-Content-Type-Options = %q, want %q", tc.method, tc.path, got, "nosniff")
			}
			if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
				t.Errorf("%s %s X-Frame-Options = %q, want %q", tc.method, tc.path, got, "DENY")
			}
			if got := rec.Header().Get("Referrer-Policy"); got != "no-referrer" {
				t.Errorf("%s %s Referrer-Policy = %q, want %q", tc.method, tc.path, got, "no-referrer")
			}
			if !strings.Contains(gotBody, tc.wantBody) {
				t.Errorf("%s %s body = %q, want substring %q", tc.method, tc.path, gotBody, tc.wantBody)
			}
			if strings.Contains(gotBody, "secret") {
				t.Errorf("%s %s body = %q leaks bd stderr", tc.method, tc.path, gotBody)
			}
			if tc.wantArgs != nil {
				calls := runner.callsTo(tc.wantArgs[0])
				if len(calls) != 1 {
					t.Fatalf("%s %s ran bd %s %d times, want 1 (all calls: %q)", tc.method, tc.path, tc.wantArgs[0], len(calls), runner.calls)
				}
				if diff := cmp.Diff(tc.wantArgs, calls[0]); diff != "" {
					t.Errorf("%s %s bd args mismatch (-want +got):\n%s", tc.method, tc.path, diff)
				}
			}
		})
	}
}

func TestHandleTimeline_QuerySequence(t *testing.T) {
	refMissingErr := &bdError{
		Args:     []string{"sql", "--json", "-q", remoteTimelineSQL},
		ExitCode: 1,
		Stdout:   []byte(`{"data":{"error":"query error: Error 1105 (HY000): branch not found: remotes/origin/main"}}`),
		Err:      errors.New("exit status 1"),
	}
	tests := []struct {
		name         string
		results      map[string]fakeResult
		wantStatus   int
		wantSQLCalls [][]string
	}{
		{
			name: "remote_ref_succeeds_without_fallback",
			results: map[string]fakeResult{
				remoteTimelineSQL: {out: []byte(`{"data":[{"commit_hash":"11111111111111111111111111111111","committer":"a","message":"shared","date":"2026-05-18T00:00:00Z"}]}`)},
			},
			wantStatus: http.StatusOK,
			wantSQLCalls: [][]string{
				{"sql", "--json", "-q", remoteTimelineSQL},
			},
		},
		{
			name: "missing_remote_ref_falls_back_to_local",
			results: map[string]fakeResult{
				remoteTimelineSQL: {err: refMissingErr},
				localTimelineSQL:  {out: []byte(`{"data":[{"commit_hash":"11111111111111111111111111111111","committer":"a","message":"local","date":"2026-05-18T00:00:00Z"}]}`)},
			},
			wantStatus: http.StatusOK,
			wantSQLCalls: [][]string{
				{"sql", "--json", "-q", remoteTimelineSQL},
				{"sql", "--json", "-q", localTimelineSQL},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runner := &fakeRunner{results: tc.results}
			handler := newTestServer(t, runner).routes()

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/projects/proj/timeline", nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("GET /api/projects/proj/timeline status = %d, want %d (body %q)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if diff := cmp.Diff(tc.wantSQLCalls, runner.callsTo("sql")); diff != "" {
				t.Errorf("GET /api/projects/proj/timeline sql calls mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestHandleGraphAsOf_StaleReplicaRefresh(t *testing.T) {
	const hash = "33333333333333333333333333333333"
	commitMissingErr := &bdError{
		Args:     []string{"sql"},
		ExitCode: 1,
		Stdout:   []byte(`{"data":{"error":"query error: Error 1105 (HY000): target commit not found"}}`),
		Err:      errors.New("exit status 1"),
	}

	tests := []struct {
		name       string
		initialRev string
		updatedRev string
		wantStatus int
		wantPulls  int
		wantBody   string
	}{
		{
			name:       "refreshes_when_remote_revision_advanced",
			initialRev: "rev-1",
			updatedRev: "rev-2",
			wantStatus: http.StatusOK,
			wantPulls:  1,
			wantBody:   `"id":"proj-1"`,
		},
		{
			name:       "skips_pull_when_remote_revision_unchanged",
			initialRev: "rev-1",
			updatedRev: "rev-1",
			wantStatus: http.StatusNotFound,
			wantPulls:  0,
			wantBody:   `"commit not found"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var (
				pulled bool
				pulls  int
			)
			runner := &staleReplicaRunner{
				onPull: func() {
					pulled = true
					pulls++
				},
				onIssuesAsOf: func() ([]byte, error) {
					if !pulled {
						return nil, commitMissingErr
					}
					return []byte(`{"data":[{"id":"proj-1","title":"New","status":"open","priority":1,"issue_type":"task","assignee":null}]}`), nil
				},
			}
			rev := tc.initialRev
			srv := &server{
				catalog: newProjectCatalog(&fakeLister{projects: []string{"proj"}}, time.Hour),
				workspaces: newWorkspaceManager(t.TempDir(),
					gcsLocation{Bucket: "bucket", Prefix: "base/"}.ProjectURI, runner, time.Hour),
				runner: runner,
				uiDir:  t.TempDir(),
			}
			srv.workspaces.remoteRevision = func(context.Context, string) (string, error) { return rev, nil }
			handler := srv.routes()

			// Warm the workspace at initialRev.
			warmReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/projects/proj/issues", nil)
			warmRec := httptest.NewRecorder()
			handler.ServeHTTP(warmRec, warmReq)
			if warmRec.Code != http.StatusOK {
				t.Fatalf("warm GET /issues status = %d, want 200", warmRec.Code)
			}

			// Advance (or keep) remote revision while still within pullInterval.
			rev = tc.updatedRev
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/projects/proj/graph?as_of="+hash, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Errorf("GET /graph?as_of=%s status = %d, want %d (body %q)", hash, rec.Code, tc.wantStatus, rec.Body.String())
			}
			if pulls != tc.wantPulls {
				t.Errorf("GET /graph?as_of=%s pull count = %d, want %d", hash, pulls, tc.wantPulls)
			}
			if !strings.Contains(rec.Body.String(), tc.wantBody) {
				t.Errorf("GET /graph?as_of=%s body = %q, want substring %q", hash, rec.Body.String(), tc.wantBody)
			}
		})
	}
}

type staleReplicaRunner struct {
	onPull       func()
	onIssuesAsOf func() ([]byte, error)
}

func (r *staleReplicaRunner) Run(_ context.Context, dir string, args ...string) ([]byte, error) {
	switch args[0] {
	case "init":
		return nil, os.MkdirAll(filepath.Join(dir, ".beads"), 0o755)
	case "list":
		return []byte(`{"data":[],"schema_version":1}`), nil
	case "dolt":
		r.onPull()
		return nil, nil
	case "sql":
		for i, a := range args {
			if a == "-q" && i+1 < len(args) && strings.Contains(args[i+1], "FROM issues AS OF") {
				return r.onIssuesAsOf()
			}
		}
		return []byte(`{"data":[]}`), nil
	default:
		return nil, nil
	}
}

func newTestServer(t *testing.T, runner *fakeRunner) *server {
	t.Helper()
	return &server{
		catalog: newProjectCatalog(&fakeLister{projects: []string{"proj"}}, time.Hour),
		workspaces: newWorkspaceManager(t.TempDir(),
			gcsLocation{Bucket: "bucket", Prefix: "base/"}.ProjectURI, runner, time.Hour),
		runner: runner,
		uiDir:  t.TempDir(),
	}
}

// fakeRunner is a bdRunner that records invocations and returns canned
// results keyed by the bd subcommand (args[0]).
type fakeRunner struct {
	mu      sync.Mutex
	calls   [][]string
	results map[string]fakeResult
}

type fakeResult struct {
	out []byte
	err error
}

func (f *fakeRunner) Run(_ context.Context, dir string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, slices.Clone(args))
	if args[0] == "init" {
		if res, ok := f.results["init"]; ok && res.err != nil {
			return nil, res.err
		}
		// Simulate a successful clone.
		if err := os.MkdirAll(filepath.Join(dir, ".beads"), 0o755); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if args[0] == "sql" {
		for i, a := range args {
			if a == "-q" && i+1 < len(args) {
				if qres, ok := f.results[args[i+1]]; ok {
					return qres.out, qres.err
				}
			}
		}
	}
	res := f.results[args[0]]
	return res.out, res.err
}

func (f *fakeRunner) callsTo(sub string) [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var got [][]string
	for _, c := range f.calls {
		if c[0] == sub {
			got = append(got, c)
		}
	}
	return got
}

func TestServerSchemaErrorResponses(t *testing.T) {
	const (
		secretBucket = "gs://secret-bucket/base/proj"
		secretPath   = "/tmp/secret-workspace/proj/.beads"
	)

	tests := []struct {
		name            string
		method          string
		path            string
		results         map[string]fakeResult
		wantStatus      int
		wantCode        string
		wantErrorSubstr string
		wantHasGuidance bool
	}{
		{
			name:   "schema_migration_required_on_clone",
			method: http.MethodGet,
			path:   "/api/projects/proj/issues",
			results: map[string]fakeResult{
				"init": {
					err: &bdError{
						Args:   []string{"init", "--remote", secretBucket},
						Stderr: "Error: refusing to auto-apply 2 pending schema migrations at " + secretPath,
						Err:    errors.New("exit status 1"),
					},
				},
			},
			wantStatus:      http.StatusConflict,
			wantCode:        errCodeSchemaMigrationRequired,
			wantErrorSubstr: "schema migration",
			wantHasGuidance: true,
		},
		{
			name:   "schema_version_mismatch_on_list",
			method: http.MethodGet,
			path:   "/api/projects/proj/issues",
			results: map[string]fakeResult{
				"list": {
					err: &bdError{
						Args:   []string{"list", "--json"},
						Stderr: "Error 1105: table has unknown fields in " + secretBucket + " (" + secretPath + ")",
						Err:    errors.New("exit status 1"),
					},
				},
			},
			wantStatus:      http.StatusServiceUnavailable,
			wantCode:        errCodeSchemaVersionMismatch,
			wantErrorSubstr: "newer bd or Dolt schema",
			wantHasGuidance: true,
		},
		{
			name:   "schema_version_mismatch_on_show_not_404",
			method: http.MethodGet,
			path:   "/api/projects/proj/issues/proj-1",
			results: map[string]fakeResult{
				"show": {
					err: &bdError{
						Args:   []string{"show", "--json", "--", "proj-1"},
						Stdout: []byte(`{"data":{"error":"table issues does not have column 'new_col' in ` + secretPath + `"}}`),
						Err:    errors.New("exit status 1"),
					},
				},
			},
			wantStatus:      http.StatusServiceUnavailable,
			wantCode:        errCodeSchemaVersionMismatch,
			wantErrorSubstr: "newer bd or Dolt schema",
			wantHasGuidance: true,
		},
		{
			name:   "schema_migration_required_on_sync",
			method: http.MethodPost,
			path:   "/api/projects/proj/sync",
			results: map[string]fakeResult{
				"sync": {
					err: &bdError{
						Args:     []string{"sync", "--json"},
						ExitCode: 1,
						Stderr:   "refusing to auto-apply 1 pending schema migration for " + secretBucket,
						Err:      errors.New("exit status 1"),
					},
				},
			},
			wantStatus:      http.StatusConflict,
			wantCode:        errCodeSchemaMigrationRequired,
			wantErrorSubstr: "schema migration",
			wantHasGuidance: true,
		},
		{
			name:   "timeout_returns_504",
			method: http.MethodGet,
			path:   "/api/projects/proj/issues",
			results: map[string]fakeResult{
				"list": {
					err: &bdError{
						Args:   []string{"list", "--json"},
						Stderr: "timed out reading " + secretPath,
						Err:    context.DeadlineExceeded,
					},
				},
			},
			wantStatus:      http.StatusGatewayTimeout,
			wantErrorSubstr: "bd command timed out",
		},
		{
			name:   "generic_failure_returns_500",
			method: http.MethodGet,
			path:   "/api/projects/proj/issues",
			results: map[string]fakeResult{
				"list": {
					err: &bdError{
						Args:   []string{"list", "--json"},
						Stderr: "unexpected failure in " + secretBucket + " " + secretPath,
						Err:    errors.New("exit status 1"),
					},
				},
			},
			wantStatus:      http.StatusInternalServerError,
			wantErrorSubstr: "bd command failed",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runner := &fakeRunner{results: tc.results}
			handler := newTestServer(t, runner).routes()

			req := httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			gotBody := rec.Body.String()
			if rec.Code != tc.wantStatus {
				t.Fatalf("%s %s status = %d, want %d (body %q)", tc.method, tc.path, rec.Code, tc.wantStatus, gotBody)
			}
			if strings.Contains(gotBody, "secret-bucket") || strings.Contains(gotBody, "secret-workspace") {
				t.Errorf("%s %s response leaked internal path or bucket: %s", tc.method, tc.path, gotBody)
			}

			var payload struct {
				Error       string `json:"error"`
				Code        string `json:"code"`
				Hint        string `json:"hint"`
				Remediation string `json:"remediation"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("unmarshaling error response %q: %v", gotBody, err)
			}
			if !strings.Contains(payload.Error, tc.wantErrorSubstr) {
				t.Errorf("payload.Error = %q, want substring %q", payload.Error, tc.wantErrorSubstr)
			}
			if payload.Code != tc.wantCode {
				t.Errorf("payload.Code = %q, want %q", payload.Code, tc.wantCode)
			}
			if tc.wantHasGuidance {
				if payload.Hint == "" {
					t.Errorf("payload.Hint is empty, want non-empty guidance")
				}
				if payload.Remediation == "" {
					t.Errorf("payload.Remediation is empty, want non-empty remediation")
				}
			}
		})
	}
}

func TestHandleSummary_SchemaErrorCode(t *testing.T) {
	runner := &fakeRunner{
		results: map[string]fakeResult{
			"list": {
				err: &bdError{
					Args:   []string{"list", "--all", "--limit", "0", "--brief", "--json"},
					Stderr: "refusing to auto-apply 2 pending schema migrations in gs://secret-bucket/proj",
					Err:    errors.New("exit status 1"),
				},
			},
		},
	}
	srv := newTestServer(t, runner)
	// Pre-create cached workspace marker so summarizeGCSProject queries bd list.
	if err := os.MkdirAll(filepath.Join(srv.workspaces.root, "proj", ".beads"), 0o755); err != nil {
		t.Fatalf("creating cached workspace dir: %v", err)
	}
	handler := srv.routes()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/summary", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/summary status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "secret-bucket") {
		t.Errorf("GET /api/summary leaked internal bucket URI: %s", rec.Body.String())
	}

	var resp struct {
		Projects []projectSummaryEntry `json:"projects"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshaling /api/summary: %v", err)
	}
	if len(resp.Projects) != 1 {
		t.Fatalf("len(projects) = %d, want 1", len(resp.Projects))
	}
	got := resp.Projects[0]
	if got.ErrorCode != errCodeSchemaMigrationRequired {
		t.Errorf("project.ErrorCode = %q, want %q", got.ErrorCode, errCodeSchemaMigrationRequired)
	}
	if !strings.Contains(got.Error, "schema migration") {
		t.Errorf("project.Error = %q, want substring %q", got.Error, "schema migration")
	}
}

func TestParseToolVersion(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "bd_version_output", raw: "bd version 1.5.1 (cdca88866: main@cdca88866aa1)\n", want: "v1.5.1"},
		{name: "dolt_version_output", raw: "dolt version 2.9.1\n", want: "v2.9.1"},
		{name: "v_prefixed_semver", raw: "v1.5.1", want: "v1.5.1"},
		{name: "prerelease_semver", raw: "bd version 1.6.0-rc.1", want: "v1.6.0-rc.1"},
		{name: "empty", raw: "", want: ""},
		{name: "no_semver", raw: "unknown build", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseToolVersion(tc.raw); got != tc.want {
				t.Errorf("parseToolVersion(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestResolveRuntimeVersion(t *testing.T) {
	tests := []struct {
		name     string
		detected string
		fallback string
		want     string
	}{
		{name: "prefers_detected", detected: "1.5.1", fallback: "v1.5.0", want: "v1.5.1"},
		{name: "falls_back_to_build_ldflags", detected: "", fallback: "v2.9.1", want: "v2.9.1"},
		{name: "normalizes_fallback_semver", detected: "", fallback: "2.9.1", want: "v2.9.1"},
		{name: "preserves_non_semver_fallback", detected: "", fallback: "dev", want: "dev"},
		{name: "both_empty", detected: "", fallback: "", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveRuntimeVersion(tc.detected, tc.fallback); got != tc.want {
				t.Errorf("resolveRuntimeVersion(%q, %q) = %q, want %q", tc.detected, tc.fallback, got, tc.want)
			}
		})
	}
}

func TestHandleInfo_RuntimeVersions(t *testing.T) {
	tests := []struct {
		name        string
		srvBD       string
		srvDolt     string
		buildBD     string
		buildDolt   string
		wantBD      string
		wantDolt    string
		wantHasKeys bool
	}{
		{
			name:        "server_detected_versions",
			srvBD:       "v1.5.1",
			srvDolt:     "v2.9.1",
			buildBD:     "v1.4.0",
			buildDolt:   "v2.8.0",
			wantBD:      "v1.5.1",
			wantDolt:    "v2.9.1",
			wantHasKeys: true,
		},
		{
			name:        "falls_back_to_build_ldflags",
			buildBD:     "v1.5.1",
			buildDolt:   "v2.9.1",
			wantBD:      "v1.5.1",
			wantDolt:    "v2.9.1",
			wantHasKeys: true,
		},
		{
			name:        "omits_when_unknown",
			wantHasKeys: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			origBD, origDolt := bdVersion, doltVersion
			bdVersion, doltVersion = tc.buildBD, tc.buildDolt
			t.Cleanup(func() {
				bdVersion, doltVersion = origBD, origDolt
			})

			srv := newTestServer(t, &fakeRunner{})
			srv.baseGCSURI = "gs://test-bucket/beads"
			srv.bdVersion = tc.srvBD
			srv.doltVersion = tc.srvDolt

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/info", nil)
			rec := httptest.NewRecorder()
			srv.routes().ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("GET /api/info status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
			}

			var got serviceInfo
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("unmarshaling /api/info: %v", err)
			}
			want := serviceInfo{
				Service:                 "beads-run",
				Version:                 version,
				BdVersion:               tc.wantBD,
				DoltVersion:             tc.wantDolt,
				BaseGCSURI:              srv.baseGCSURI,
				FederatedRemoteTemplate: srv.baseGCSURI + "/<project_id>",
				OnboardingCommand:       "bd dolt remote add origin " + srv.baseGCSURI + "/<project_id> && bd dolt push --no-adopt",
				Capabilities: serviceCapabilities{
					GCSFederated:   true,
					GitHubJSONL:    true,
					DoltTimeTravel: true,
					MCPHTTP:        true,
				},
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("GET /api/info mismatch (-want +got):\n%s", diff)
			}

			body := rec.Body.String()
			if tc.wantHasKeys {
				if !strings.Contains(body, `"bd_version"`) || !strings.Contains(body, `"dolt_version"`) {
					t.Errorf("GET /api/info body = %s, want bd_version and dolt_version keys", body)
				}
			} else {
				if strings.Contains(body, `"bd_version"`) || strings.Contains(body, `"dolt_version"`) {
					t.Errorf("GET /api/info body = %s, want bd_version and dolt_version omitted when empty", body)
				}
			}
		})
	}
}

func TestDockerfileRuntimeVersionMetadata(t *testing.T) {
	data, err := os.ReadFile("Dockerfile")
	if err != nil {
		t.Fatalf("reading Dockerfile: %v", err)
	}
	content := string(data)

	var gotBD, gotDolt string
	for line := range strings.SplitSeq(content, "\n") {
		if v, ok := strings.CutPrefix(line, "ARG BD_VERSION="); ok {
			gotBD = strings.TrimSpace(v)
		}
		if v, ok := strings.CutPrefix(line, "ARG DOLT_VERSION="); ok {
			gotDolt = strings.TrimSpace(v)
		}
	}
	if gotBD == "" || parseToolVersion(gotBD) != gotBD {
		t.Errorf("Dockerfile ARG BD_VERSION = %q, want v-prefixed semver", gotBD)
	}
	if gotDolt == "" || parseToolVersion(gotDolt) != gotDolt {
		t.Errorf("Dockerfile ARG DOLT_VERSION = %q, want v-prefixed semver", gotDolt)
	}
	for _, wantSubstr := range []string{
		`io.beads-run.bd-version="${BD_VERSION}"`,
		`io.beads-run.dolt-version="${DOLT_VERSION}"`,
		`-X main.bdVersion=${BD_VERSION}`,
		`-X main.doltVersion=${DOLT_VERSION}`,
	} {
		if !strings.Contains(content, wantSubstr) {
			t.Errorf("Dockerfile missing expected metadata wiring %q", wantSubstr)
		}
	}
}

func TestHandleListProjects_Refresh(t *testing.T) {
	tests := []struct {
		name         string
		path         string
		wantProjects []string
		wantCalls    int
	}{
		{
			name:         "default_uses_cache",
			path:         "/api/projects",
			wantProjects: []string{"alpha"},
			wantCalls:    1,
		},
		{
			name:         "refresh_zero_uses_cache",
			path:         "/api/projects?refresh=0",
			wantProjects: []string{"alpha"},
			wantCalls:    1,
		},
		{
			name:         "refresh_one_bypasses_cache",
			path:         "/api/projects?refresh=1",
			wantProjects: []string{"alpha", "beta"},
			wantCalls:    2,
		},
		{
			name:         "refresh_true_bypasses_cache",
			path:         "/api/projects?refresh=true",
			wantProjects: []string{"alpha", "beta"},
			wantCalls:    2,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			lister := &fakeLister{projects: []string{"alpha"}}
			srv := &server{
				catalog: newProjectCatalog(lister, time.Hour),
				uiDir:   t.TempDir(),
			}
			handler := srv.routes()

			// Warm the cache.
			warmReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/projects", nil)
			warmRec := httptest.NewRecorder()
			handler.ServeHTTP(warmRec, warmReq)
			if warmRec.Code != http.StatusOK {
				t.Fatalf("warm GET /api/projects status = %d, want 200", warmRec.Code)
			}

			// Add a new project in the backing lister while still within TTL.
			lister.projects = []string{"alpha", "beta"}

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d, want 200 (body %q)", tc.path, rec.Code, rec.Body.String())
			}
			var got struct {
				Projects []string `json:"projects"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("unmarshaling response: %v", err)
			}
			if diff := cmp.Diff(tc.wantProjects, got.Projects); diff != "" {
				t.Errorf("GET %s projects mismatch (-want +got):\n%s", tc.path, diff)
			}
			if lister.calls != tc.wantCalls {
				t.Errorf("GET %s lister.calls = %d, want %d", tc.path, lister.calls, tc.wantCalls)
			}
		})
	}
}

func TestHandleSync_InvalidatesProjectCatalog(t *testing.T) {
	lister := &fakeLister{projects: []string{"proj"}}
	runner := &fakeRunner{results: map[string]fakeResult{"sync": {out: []byte(`{"data":{}}`)}}}
	srv := &server{
		catalog: newProjectCatalog(lister, time.Hour),
		workspaces: newWorkspaceManager(t.TempDir(),
			gcsLocation{Bucket: "bucket", Prefix: "base/"}.ProjectURI, runner, time.Hour),
		runner: runner,
		uiDir:  t.TempDir(),
	}
	handler := srv.routes()

	// Warm catalog cache.
	warmReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/projects", nil)
	warmRec := httptest.NewRecorder()
	handler.ServeHTTP(warmRec, warmReq)
	if warmRec.Code != http.StatusOK {
		t.Fatalf("warm GET /api/projects status = %d, want 200", warmRec.Code)
	}

	// Simulate newly onboarded project in GCS and trigger sync.
	lister.projects = []string{"proj", "new-proj"}
	syncReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/projects/proj/sync", nil)
	syncRec := httptest.NewRecorder()
	handler.ServeHTTP(syncRec, syncReq)
	if syncRec.Code != http.StatusOK {
		t.Fatalf("POST /api/projects/proj/sync status = %d, want 200 (body %q)", syncRec.Code, syncRec.Body.String())
	}

	// Subsequent GET /api/projects without ?refresh=1 should now see new-proj.
	listReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/projects", nil)
	listRec := httptest.NewRecorder()
	handler.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/projects status = %d, want 200", listRec.Code)
	}
	var got struct {
		Projects []string `json:"projects"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshaling response: %v", err)
	}
	if diff := cmp.Diff([]string{"proj", "new-proj"}, got.Projects); diff != "" {
		t.Errorf("GET /api/projects after sync mismatch (-want +got):\n%s", diff)
	}
}
