package main

import (
	"context"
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
