package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestParseGitHubRepoSpec(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    ghRepo
		wantID  string
		wantErr bool
	}{
		{
			name:   "owner_repo",
			input:  "ghchinoy/beads-run",
			want:   ghRepo{Owner: "ghchinoy", Repo: "beads-run", Ref: "HEAD"},
			wantID: "gh:ghchinoy:beads-run",
		},
		{
			name:   "owner_repo_with_ref",
			input:  "ghchinoy/beads-run@main",
			want:   ghRepo{Owner: "ghchinoy", Repo: "beads-run", Ref: "main"},
			wantID: "gh:ghchinoy:beads-run:main",
		},
		{
			name:   "full_github_url",
			input:  "https://github.com/gastownhall/beads.git",
			want:   ghRepo{Owner: "gastownhall", Repo: "beads", Ref: "HEAD"},
			wantID: "gh:gastownhall:beads",
		},
		{
			name:   "github_blob_url_with_branch",
			input:  "https://github.com/ghchinoy/beads-run/blob/dev/.beads/issues.jsonl",
			want:   ghRepo{Owner: "ghchinoy", Repo: "beads-run", Ref: "dev"},
			wantID: "gh:ghchinoy:beads-run:dev",
		},
		{
			name:   "canonical_gh_project_id",
			input:  "gh:ghchinoy:beads-run",
			want:   ghRepo{Owner: "ghchinoy", Repo: "beads-run", Ref: "HEAD"},
			wantID: "gh:ghchinoy:beads-run",
		},
		{
			name:    "empty",
			input:   "   ",
			wantErr: true,
		},
		{
			name:    "single_segment",
			input:   "just-owner",
			wantErr: true,
		},
		{
			name:    "path_traversal_repo",
			input:   "owner/..",
			wantErr: true,
		},
		{
			name:    "arbitrary_non_github_url",
			input:   "http://169.254.169.254/latest/meta-data",
			wantErr: true,
		},
		{
			name:    "malformed_gh_id",
			input:   "gh:onlyone",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseGitHubRepoSpec(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseGitHubRepoSpec(%q) = %+v, want error", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseGitHubRepoSpec(%q) unexpected error: %v", tc.input, err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("parseGitHubRepoSpec(%q) mismatch (-want +got):\n%s", tc.input, diff)
			}
			if gotID := got.ProjectID(); gotID != tc.wantID {
				t.Errorf("%+v.ProjectID() = %q, want %q", got, gotID, tc.wantID)
			}
		})
	}
}

func TestParseWatchedGitHubRepos(t *testing.T) {
	const input = "ghchinoy/beads-run, https://github.com/gastownhall/beads , gh:ghchinoy:beads-run"
	got, err := parseWatchedGitHubRepos(input)
	if err != nil {
		t.Fatalf("parseWatchedGitHubRepos(%q) unexpected error: %v", input, err)
	}
	want := []ghRepo{
		{Owner: "ghchinoy", Repo: "beads-run", Ref: "HEAD"},
		{Owner: "gastownhall", Repo: "beads", Ref: "HEAD"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("parseWatchedGitHubRepos(%q) mismatch (-want +got):\n%s", input, diff)
	}
}

func TestGitHubServerRoutes(t *testing.T) {
	const sampleJSONL = `
{"_type":"issue","id":"gh-epic","title":"Epic One","status":"open","priority":1,"issue_type":"epic"}
{"_type":"issue","id":"gh-1","title":"Open Task","description":"Detailed body omitted from list","status":"open","priority":2,"issue_type":"task","labels":["surface:local-only","verify:cloud-gated"],"dependencies":[{"issue_id":"gh-1","depends_on_id":"gh-epic","type":"parent-child"},{"issue_id":"gh-1","depends_on_id":"gh-2","type":"blocks"}]}
{"_type":"issue","id":"gh-2","title":"Closed Blocker","status":"closed","priority":1,"issue_type":"bug","dependencies":[{"issue_id":"gh-2","depends_on_id":"gh-epic","type":"parent-child"}]}
`
	var hits atomic.Int32
	ghHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		auth := r.Header.Get("Authorization")
		switch r.URL.Path {
		// Authenticated Contents API endpoint for watched repo acme/demo.
		case "/repos/acme/demo/contents/.beads/issues.jsonl":
			if auth != "Bearer server-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(sampleJSONL))
		// Authenticated Contents API endpoint for ad-hoc private repo acme/secret.
		// Even if server-token would work on GitHub, beads-run must NOT send
		// server-token for an unwatched repo (Confused Deputy protection).
		case "/repos/acme/secret/contents/.beads/issues.jsonl":
			if auth == "Bearer user-secret-token" || auth == "Bearer server-token" {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(sampleJSONL))
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		// Unauthenticated raw endpoint for public fallback repo.
		case "/acme/fallback/HEAD/issues.jsonl":
			if auth != "" {
				t.Errorf("unwatched public repo received unexpected Authorization header %q", auth)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(sampleJSONL))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	watched, err := parseWatchedGitHubRepos("acme/demo")
	if err != nil {
		t.Fatalf("parseWatchedGitHubRepos(%q): %v", "acme/demo", err)
	}
	ghSrc := newGitHubSource(watched, "server-token", time.Hour)
	ghSrc.rawBaseURL = "https://raw.github.test"
	ghSrc.apiBaseURL = "https://api.github.test"
	ghSrc.client = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			ghHandler.ServeHTTP(rec, r)
			return rec.Result(), nil
		}),
	}

	runner := &fakeRunner{}
	srv := newTestServer(t, runner)
	srv.github = ghSrc
	handler := srv.routes()

	tests := []struct {
		name           string
		method         string
		path           string
		userToken      string
		wantStatus     int
		wantBody       string
		wantNotContain string
	}{
		{
			name:       "list_projects_includes_watched_github",
			method:     "GET",
			path:       "/api/projects",
			wantStatus: http.StatusOK,
			wantBody:   `"github_projects":["gh:acme:demo"]`,
		},
		{
			name:           "github_open_issues_excludes_closed_and_omits_description",
			method:         "GET",
			path:           "/api/projects/gh:acme:demo/issues",
			wantStatus:     http.StatusOK,
			wantBody:       `"gh-1"`,
			wantNotContain: `Detailed body omitted from list`,
		},
		{
			name:           "github_all_issues_includes_closed_and_omits_description",
			method:         "GET",
			path:           "/api/projects/gh:acme:demo/issues/all",
			wantStatus:     http.StatusOK,
			wantBody:       `"gh-2"`,
			wantNotContain: `Detailed body omitted from list`,
		},
		{
			name:       "github_show_issue_preserves_description",
			method:     "GET",
			path:       "/api/projects/gh:acme:demo/issues/gh-1",
			wantStatus: http.StatusOK,
			wantBody:   `"description":"Detailed body omitted from list"`,
		},
		{
			name:       "github_show_issue_includes_synthesized_parent_and_dependents",
			method:     "GET",
			path:       "/api/projects/gh:acme:demo/issues/gh-2",
			wantStatus: http.StatusOK,
			wantBody:   `"dependents":[{"id":"gh-1"`,
		},
		{
			name:       "github_show_missing_issue",
			method:     "GET",
			path:       "/api/projects/gh:acme:demo/issues/gh-404",
			wantStatus: http.StatusNotFound,
			wantBody:   `"issue not found"`,
		},
		{
			name:       "github_epics_rollup",
			method:     "GET",
			path:       "/api/projects/gh:acme:demo/epics",
			wantStatus: http.StatusOK,
			wantBody:   `"total_children":2,"closed_children":1,"eligible_for_close":false`,
		},
		{
			name:       "github_status_summary",
			method:     "GET",
			path:       "/api/projects/gh:acme:demo/status",
			wantStatus: http.StatusOK,
			wantBody:   `"total_issues":3`,
		},
		{
			name:       "github_graph_includes_edges_and_labels",
			method:     "GET",
			path:       "/api/projects/gh:acme:demo/graph?all=true",
			wantStatus: http.StatusOK,
			wantBody:   `"labels":["surface:local-only","verify:cloud-gated"]`,
		},
		{
			name:       "github_timeline_is_flattened",
			method:     "GET",
			path:       "/api/projects/gh:acme:demo/timeline",
			wantStatus: http.StatusOK,
			wantBody:   `"flattened":true,"total_commits":1`,
		},
		{
			name:       "github_ad_hoc_one_off_repo_with_fallback_issues_jsonl",
			method:     "GET",
			path:       "/api/projects/gh:acme:fallback/issues",
			wantStatus: http.StatusOK,
			wantBody:   `"gh-epic"`,
		},
		{
			name:       "unwatched_private_repo_does_not_use_server_github_token",
			method:     "GET",
			path:       "/api/projects/gh:acme:secret/issues",
			wantStatus: http.StatusNotFound,
			wantBody:   `.beads/issues.jsonl not found`,
		},
		{
			name:       "unwatched_private_repo_succeeds_with_valid_user_token",
			method:     "GET",
			path:       "/api/projects/gh:acme:secret/issues",
			userToken:  "user-secret-token",
			wantStatus: http.StatusOK,
			wantBody:   `"gh-1"`,
		},
		{
			name:       "unwatched_private_repo_cache_is_isolated_from_unauthenticated_caller",
			method:     "GET",
			path:       "/api/projects/gh:acme:secret/issues",
			wantStatus: http.StatusNotFound,
			wantBody:   `.beads/issues.jsonl not found`,
		},
		{
			name:       "unwatched_private_repo_with_bad_user_token_returns_401",
			method:     "GET",
			path:       "/api/projects/gh:acme:secret/issues",
			userToken:  "wrong-token",
			wantStatus: http.StatusUnauthorized,
			wantBody:   `"github authentication failed`,
		},
		{
			name:       "github_missing_repo_returns_404",
			method:     "GET",
			path:       "/api/projects/gh:acme:missing/issues",
			wantStatus: http.StatusNotFound,
			wantBody:   `.beads/issues.jsonl not found`,
		},
		{
			name:       "github_invalid_project_id_returns_400",
			method:     "GET",
			path:       "/api/projects/gh:bad/issues",
			wantStatus: http.StatusBadRequest,
			wantBody:   `"invalid project_id"`,
		},
		{
			name:       "github_sync_forces_refresh",
			method:     "POST",
			path:       "/api/projects/gh:acme:demo/sync",
			wantStatus: http.StatusOK,
			wantBody:   `"status":"refreshed"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, nil)
			if tc.userToken != "" {
				req.Header.Set(userTokenHeader, tc.userToken)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			gotBody := rec.Body.String()
			if rec.Code != tc.wantStatus {
				t.Errorf("%s %s status = %d, want %d (body %q)", tc.method, tc.path, rec.Code, tc.wantStatus, gotBody)
			}
			if !strings.Contains(gotBody, tc.wantBody) {
				t.Errorf("%s %s body = %q, want substring %q", tc.method, tc.path, gotBody, tc.wantBody)
			}
			if tc.wantNotContain != "" && strings.Contains(gotBody, tc.wantNotContain) {
				t.Errorf("%s %s body = %q, unexpectedly contains %q", tc.method, tc.path, gotBody, tc.wantNotContain)
			}
		})
	}

	if len(runner.calls) != 0 {
		t.Errorf("github routes invoked bd runner %d times, want 0", len(runner.calls))
	}
}

func TestCheckGitHubRedirect(t *testing.T) {
	originReq := httptest.NewRequest(http.MethodGet, "https://api.github.com/repos/acme/demo/contents/.beads/issues.jsonl", nil)
	originReq.Header.Set("Authorization", "Bearer secret-token")

	crossHostReq := httptest.NewRequest(http.MethodGet, "https://objects.githubusercontent.com/blob", nil)
	crossHostReq.Header.Set("Authorization", "Bearer secret-token")
	if err := checkGitHubRedirect(crossHostReq, []*http.Request{originReq}); err != nil {
		t.Fatalf("checkGitHubRedirect(crossHost) error = %v, want nil", err)
	}
	if got := crossHostReq.Header.Get("Authorization"); got != "" {
		t.Errorf("checkGitHubRedirect(crossHost) Authorization = %q, want empty", got)
	}

	manyVia := []*http.Request{originReq, originReq, originReq, originReq, originReq}
	if err := checkGitHubRedirect(crossHostReq, manyVia); err == nil {
		t.Errorf("checkGitHubRedirect(5 hops) error = nil, want redirect limit error")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}
