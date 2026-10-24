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
			name:   "owner/repo",
			input:  "ghchinoy/beads-run",
			want:   ghRepo{Owner: "ghchinoy", Repo: "beads-run", Ref: "HEAD"},
			wantID: "gh:ghchinoy:beads-run",
		},
		{
			name:   "owner/repo@ref",
			input:  "ghchinoy/beads-run@main",
			want:   ghRepo{Owner: "ghchinoy", Repo: "beads-run", Ref: "main"},
			wantID: "gh:ghchinoy:beads-run:main",
		},
		{
			name:   "full github URL",
			input:  "https://github.com/gastownhall/beads.git",
			want:   ghRepo{Owner: "gastownhall", Repo: "beads", Ref: "HEAD"},
			wantID: "gh:gastownhall:beads",
		},
		{
			name:   "github blob URL with branch",
			input:  "https://github.com/ghchinoy/beads-run/blob/dev/.beads/issues.jsonl",
			want:   ghRepo{Owner: "ghchinoy", Repo: "beads-run", Ref: "dev"},
			wantID: "gh:ghchinoy:beads-run:dev",
		},
		{
			name:   "canonical gh project ID",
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
			name:    "single segment",
			input:   "just-owner",
			wantErr: true,
		},
		{
			name:    "path traversal repo",
			input:   "owner/..",
			wantErr: true,
		},
		{
			name:    "arbitrary non-github URL",
			input:   "http://169.254.169.254/latest/meta-data",
			wantErr: true,
		},
		{
			name:    "malformed gh id",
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
			if got.ProjectID() != tc.wantID {
				t.Errorf("ProjectID() = %q, want %q", got.ProjectID(), tc.wantID)
			}
		})
	}
}

func TestParseWatchedGitHubRepos(t *testing.T) {
	got, err := parseWatchedGitHubRepos("ghchinoy/beads-run, https://github.com/gastownhall/beads , gh:ghchinoy:beads-run")
	if err != nil {
		t.Fatalf("parseWatchedGitHubRepos unexpected error: %v", err)
	}
	want := []ghRepo{
		{Owner: "ghchinoy", Repo: "beads-run", Ref: "HEAD"},
		{Owner: "gastownhall", Repo: "beads", Ref: "HEAD"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("parseWatchedGitHubRepos mismatch (-want +got):\n%s", diff)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestGitHubServerRoutes(t *testing.T) {
	const sampleJSONL = `
{"_type":"issue","id":"gh-epic","title":"Epic One","status":"open","priority":1,"issue_type":"epic"}
{"_type":"issue","id":"gh-1","title":"Open Task","status":"open","priority":2,"issue_type":"task","dependencies":[{"issue_id":"gh-1","depends_on_id":"gh-epic","type":"parent-child"},{"issue_id":"gh-1","depends_on_id":"gh-2","type":"blocks"}]}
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
		t.Fatalf("parseWatchedGitHubRepos: %v", err)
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
		name       string
		method     string
		path       string
		userToken  string
		wantStatus int
		wantBody   string
	}{
		{
			name:       "list projects includes watched github",
			method:     "GET",
			path:       "/api/projects",
			wantStatus: http.StatusOK,
			wantBody:   `"github_projects":["gh:acme:demo"]`,
		},
		{
			name:       "github open issues excludes closed",
			method:     "GET",
			path:       "/api/projects/gh:acme:demo/issues",
			wantStatus: http.StatusOK,
			wantBody:   `"gh-1"`,
		},
		{
			name:       "github all issues includes closed",
			method:     "GET",
			path:       "/api/projects/gh:acme:demo/issues/all",
			wantStatus: http.StatusOK,
			wantBody:   `"gh-2"`,
		},
		{
			name:       "github show issue includes synthesized parent and dependents",
			method:     "GET",
			path:       "/api/projects/gh:acme:demo/issues/gh-2",
			wantStatus: http.StatusOK,
			wantBody:   `"dependents":[{"id":"gh-1"`,
		},
		{
			name:       "github show missing issue",
			method:     "GET",
			path:       "/api/projects/gh:acme:demo/issues/gh-404",
			wantStatus: http.StatusNotFound,
			wantBody:   `"issue not found"`,
		},
		{
			name:       "github epics rollup",
			method:     "GET",
			path:       "/api/projects/gh:acme:demo/epics",
			wantStatus: http.StatusOK,
			wantBody:   `"total_children":2,"closed_children":1,"eligible_for_close":false`,
		},
		{
			name:       "github status summary",
			method:     "GET",
			path:       "/api/projects/gh:acme:demo/status",
			wantStatus: http.StatusOK,
			wantBody:   `"total_issues":3`,
		},
		{
			name:       "github graph",
			method:     "GET",
			path:       "/api/projects/gh:acme:demo/graph?all=true",
			wantStatus: http.StatusOK,
			wantBody:   `"source":"gh-2","target":"gh-1","type":"blocks"`,
		},
		{
			name:       "github timeline is flattened",
			method:     "GET",
			path:       "/api/projects/gh:acme:demo/timeline",
			wantStatus: http.StatusOK,
			wantBody:   `"flattened":true,"total_commits":1`,
		},
		{
			name:       "github ad-hoc one-off repo with fallback issues.jsonl",
			method:     "GET",
			path:       "/api/projects/gh:acme:fallback/issues",
			wantStatus: http.StatusOK,
			wantBody:   `"gh-epic"`,
		},
		{
			name:       "unwatched private repo does not use server GITHUB_TOKEN (confused deputy protection)",
			method:     "GET",
			path:       "/api/projects/gh:acme:secret/issues",
			wantStatus: http.StatusNotFound,
			wantBody:   `.beads/issues.jsonl not found`,
		},
		{
			name:       "unwatched private repo succeeds with valid user X-GitHub-Token",
			method:     "GET",
			path:       "/api/projects/gh:acme:secret/issues",
			userToken:  "user-secret-token",
			wantStatus: http.StatusOK,
			wantBody:   `"gh-1"`,
		},
		{
			name:       "unwatched private repo cache is isolated from unauthenticated caller",
			method:     "GET",
			path:       "/api/projects/gh:acme:secret/issues",
			wantStatus: http.StatusNotFound,
			wantBody:   `.beads/issues.jsonl not found`,
		},
		{
			name:       "unwatched private repo with bad user token returns 401",
			method:     "GET",
			path:       "/api/projects/gh:acme:secret/issues",
			userToken:  "wrong-token",
			wantStatus: http.StatusUnauthorized,
			wantBody:   `"github authentication failed`,
		},
		{
			name:       "github missing repo returns 404",
			method:     "GET",
			path:       "/api/projects/gh:acme:missing/issues",
			wantStatus: http.StatusNotFound,
			wantBody:   `.beads/issues.jsonl not found`,
		},
		{
			name:       "github invalid project id returns 400",
			method:     "GET",
			path:       "/api/projects/gh:bad/issues",
			wantStatus: http.StatusBadRequest,
			wantBody:   `"invalid project_id"`,
		},
		{
			name:       "github sync forces refresh",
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

			if rec.Code != tc.wantStatus {
				t.Errorf("%s %s status = %d, want %d (body %q)", tc.method, tc.path, rec.Code, tc.wantStatus, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.wantBody) {
				t.Errorf("%s %s body = %q, want substring %q", tc.method, tc.path, rec.Body.String(), tc.wantBody)
			}
		})
	}

	if len(runner.calls) != 0 {
		t.Errorf("github routes invoked bd runner %d times, want 0", len(runner.calls))
	}
}
