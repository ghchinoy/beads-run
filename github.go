package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	ghOwnerPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
	ghRepoPattern  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	ghRefPattern   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
)

// Limits for fetching and parsing .beads/issues.jsonl from GitHub.
const (
	maxJSONLBytes     = 10 << 20 // 10 MiB total response size
	maxJSONLLineBytes = 2 << 20  // 2 MiB single JSONL line
	maxCachedGHRepos  = 64
	defaultGHRawURL   = "https://raw.githubusercontent.com"
	defaultGHAPIURL   = "https://api.github.com"
	userTokenHeader   = "X-GitHub-Token"
)

var (
	errGitHubNotFound     = errors.New("github .beads/issues.jsonl not found")
	errGitHubUnauthorized = errors.New("github authentication failed")
	errInvalidGitHubToken = errors.New("invalid github token")
)

// ghRepo identifies a GitHub repository and git ref.
type ghRepo struct {
	Owner string
	Repo  string
	Ref   string
}

// ProjectID returns the canonical project_id used in API routes ("gh:owner:repo"
// or "gh:owner:repo:ref").
func (r ghRepo) ProjectID() string {
	if r.Ref == "" || r.Ref == "HEAD" {
		return "gh:" + r.Owner + ":" + r.Repo
	}
	return "gh:" + r.Owner + ":" + r.Repo + ":" + r.Ref
}

func validateGHRepo(r ghRepo) (ghRepo, error) {
	if r.Ref == "" {
		r.Ref = "HEAD"
	}
	if !ghOwnerPattern.MatchString(r.Owner) {
		return ghRepo{}, fmt.Errorf("invalid github owner %q", r.Owner)
	}
	if !ghRepoPattern.MatchString(r.Repo) || r.Repo == "." || r.Repo == ".." {
		return ghRepo{}, fmt.Errorf("invalid github repo %q", r.Repo)
	}
	if !ghRefPattern.MatchString(r.Ref) || r.Ref == "." || r.Ref == ".." {
		return ghRepo{}, fmt.Errorf("invalid github ref %q", r.Ref)
	}
	return r, nil
}

// parseGitHubProjectID parses a canonical "gh:owner:repo[:ref]" project ID.
func parseGitHubProjectID(id string) (ghRepo, bool) {
	rest, ok := strings.CutPrefix(id, "gh:")
	if !ok {
		return ghRepo{}, false
	}
	parts := strings.Split(rest, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return ghRepo{}, false
	}
	ref := "HEAD"
	if len(parts) == 3 {
		ref = parts[2]
	}
	r, err := validateGHRepo(ghRepo{Owner: parts[0], Repo: parts[1], Ref: ref})
	if err != nil {
		return ghRepo{}, false
	}
	return r, true
}

// parseGitHubRepoSpec parses a user- or config-supplied GitHub reference such as
// "owner/repo", "owner/repo@branch", "gh:owner:repo", or
// "https://github.com/owner/repo" into a validated ghRepo.
func parseGitHubRepoSpec(raw string) (ghRepo, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ghRepo{}, errors.New("empty github repo spec")
	}
	if strings.HasPrefix(s, "gh:") {
		r, ok := parseGitHubProjectID(s)
		if !ok {
			return ghRepo{}, fmt.Errorf("invalid github project ID %q", raw)
		}
		return r, nil
	}

	// Strip optional scheme and github.com host.
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimPrefix(s, "www.github.com/")
	s = strings.TrimPrefix(s, "github.com/")
	s = strings.Trim(s, "/")

	var ref string
	if idx := strings.IndexByte(s, '@'); idx != -1 {
		ref = s[idx+1:]
		s = s[:idx]
	}

	segs := strings.Split(s, "/")
	if len(segs) < 2 {
		return ghRepo{}, fmt.Errorf("github spec %q must be owner/repo", raw)
	}
	owner := segs[0]
	repo := strings.TrimSuffix(segs[1], ".git")
	if len(segs) >= 4 && (segs[2] == "tree" || segs[2] == "blob") && ref == "" {
		ref = segs[3]
	}
	return validateGHRepo(ghRepo{Owner: owner, Repo: repo, Ref: ref})
}

// parseWatchedGitHubRepos parses a comma-separated list of GitHub repo specs
// (from GITHUB_REPOS) into deduplicated canonical ghRepo values.
func parseWatchedGitHubRepos(csv string) ([]ghRepo, error) {
	if strings.TrimSpace(csv) == "" {
		return nil, nil
	}
	seen := make(map[string]bool)
	var out []ghRepo
	for part := range strings.SplitSeq(csv, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		r, err := parseGitHubRepoSpec(part)
		if err != nil {
			return nil, err
		}
		id := r.ProjectID()
		if !seen[id] {
			seen[id] = true
			out = append(out, r)
		}
	}
	return out, nil
}

// githubComment matches the comment objects stored in .beads/issues.jsonl and
// returned by `bd show --json`.
type githubComment struct {
	ID        any    `json:"id,omitempty"`
	IssueID   string `json:"issue_id,omitempty"`
	Author    string `json:"author,omitempty"`
	Text      string `json:"text,omitempty"`
	Body      string `json:"body,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

// jsonlIssue is the full issue record stored in .beads/issues.jsonl and served
// to the UI for GitHub-backed projects.
type jsonlIssue struct {
	ID                 string            `json:"id"`
	Title              string            `json:"title"`
	Description        string            `json:"description,omitempty"`
	Notes              string            `json:"notes,omitempty"`
	Design             string            `json:"design,omitempty"`
	AcceptanceCriteria string            `json:"acceptance_criteria,omitempty"`
	Status             string            `json:"status"`
	Priority           int               `json:"priority"`
	IssueType          string            `json:"issue_type"`
	Assignee           string            `json:"assignee,omitempty"`
	Owner              string            `json:"owner,omitempty"`
	CreatedBy          string            `json:"created_by,omitempty"`
	CreatedAt          string            `json:"created_at,omitempty"`
	UpdatedAt          string            `json:"updated_at,omitempty"`
	StartedAt          string            `json:"started_at,omitempty"`
	ClosedAt           string            `json:"closed_at,omitempty"`
	CloseReason        string            `json:"close_reason,omitempty"`
	Parent             string            `json:"parent,omitempty"`
	Labels             []string          `json:"labels,omitempty"`
	Dependencies       []issueDependency `json:"dependencies,omitempty"`
	Comments           []githubComment   `json:"comments,omitempty"`
	DependencyCount    int               `json:"dependency_count"`
	DependentCount     int               `json:"dependent_count"`
	CommentCount       int               `json:"comment_count"`
}

// relatedIssue matches the dependency/dependent objects returned by `bd show --json`.
type relatedIssue struct {
	ID             string `json:"id"`
	Title          string `json:"title"`
	Description    string `json:"description,omitempty"`
	Status         string `json:"status"`
	Priority       int    `json:"priority"`
	IssueType      string `json:"issue_type"`
	DependencyType string `json:"dependency_type,omitempty"`
}

// jsonlIssueDetails matches the `bd show --json` record for a single issue.
type jsonlIssueDetails struct {
	jsonlIssue
	Dependencies []relatedIssue `json:"dependencies,omitempty"`
	Dependents   []relatedIssue `json:"dependents,omitempty"`
}

// epicStatusRow matches one element of `bd epic status --json`.
type epicStatusRow struct {
	Epic             jsonlIssue `json:"epic"`
	TotalChildren    int        `json:"total_children"`
	ClosedChildren   int        `json:"closed_children"`
	EligibleForClose bool       `json:"eligible_for_close"`
}

// jsonlSnapshot holds a parsed .beads/issues.jsonl file in memory.
type jsonlSnapshot struct {
	all     []jsonlIssue
	open    []jsonlIssue
	byID    map[string]jsonlIssue
	details map[string]jsonlIssueDetails
	epics   []epicStatusRow
}

func parseIssuesJSONL(r io.Reader) (*jsonlSnapshot, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), maxJSONLLineBytes)

	type rawDep struct {
		IssueID          string `json:"issue_id"`
		DependsOnID      string `json:"depends_on_id"`
		DependsOnIssueID string `json:"depends_on_issue_id"`
		Type             string `json:"type"`
	}
	type rawLine struct {
		jsonlIssue
		RawDeps []rawDep `json:"dependencies"`
	}

	var all []jsonlIssue
	byID := make(map[string]jsonlIssue)

	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var raw rawLine
		if err := json.Unmarshal(line, &raw); err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNum, err)
		}
		iss := raw.jsonlIssue
		if iss.ID == "" {
			continue
		}
		iss.Dependencies = nil
		for _, d := range raw.RawDeps {
			target := d.DependsOnID
			if target == "" {
				target = d.DependsOnIssueID
			}
			if target == "" {
				continue
			}
			issueID := d.IssueID
			if issueID == "" {
				issueID = iss.ID
			}
			depType := d.Type
			if depType == "" {
				depType = depBlocks
			}
			iss.Dependencies = append(iss.Dependencies, issueDependency{
				IssueID:     issueID,
				DependsOnID: target,
				Type:        depType,
			})
			if depType == depParentChild && iss.Parent == "" {
				iss.Parent = target
			}
		}
		if iss.Parent != "" && !hasParentDep(iss.Dependencies, iss.Parent) {
			iss.Dependencies = append(iss.Dependencies, issueDependency{
				IssueID:     iss.ID,
				DependsOnID: iss.Parent,
				Type:        depParentChild,
			})
		}
		if len(iss.Comments) > iss.CommentCount {
			iss.CommentCount = len(iss.Comments)
		}
		if _, exists := byID[iss.ID]; !exists {
			all = append(all, iss)
		}
		byID[iss.ID] = iss
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scanning jsonl: %w", err)
	}

	slices.SortFunc(all, func(a, b jsonlIssue) int {
		if c := cmp.Compare(a.Priority, b.Priority); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})

	open := make([]jsonlIssue, 0, len(all))
	for _, iss := range all {
		if isOpenStatus(iss.Status) {
			open = append(open, iss)
		}
	}

	// Build IssueDetails (dependencies + reverse dependents) and epic rollups.
	dependentsMap := make(map[string][]relatedIssue)
	childTotal := make(map[string]int)
	childClosed := make(map[string]int)

	for _, iss := range all {
		if iss.Parent != "" {
			childTotal[iss.Parent]++
			if iss.Status == "closed" {
				childClosed[iss.Parent]++
			}
		}
		for _, dep := range iss.Dependencies {
			dependentsMap[dep.DependsOnID] = append(dependentsMap[dep.DependsOnID], relatedIssue{
				ID:             iss.ID,
				Title:          iss.Title,
				Description:    iss.Description,
				Status:         iss.Status,
				Priority:       iss.Priority,
				IssueType:      iss.IssueType,
				DependencyType: dep.Type,
			})
		}
	}

	details := make(map[string]jsonlIssueDetails, len(all))
	var epics []epicStatusRow
	for _, iss := range all {
		relDeps := make([]relatedIssue, 0, len(iss.Dependencies))
		for _, dep := range iss.Dependencies {
			relDeps = append(relDeps, resolveRelatedDependency(dep, byID))
		}
		depsForID := dependentsMap[iss.ID]
		issCopy := iss
		issCopy.DependencyCount = len(relDeps)
		issCopy.DependentCount = len(depsForID)
		details[iss.ID] = jsonlIssueDetails{
			jsonlIssue:   issCopy,
			Dependencies: relDeps,
			Dependents:   depsForID,
		}

		if iss.IssueType == "epic" && iss.Status != "closed" {
			tot := childTotal[iss.ID]
			cls := childClosed[iss.ID]
			epics = append(epics, epicStatusRow{
				Epic:             issCopy,
				TotalChildren:    tot,
				ClosedChildren:   cls,
				EligibleForClose: tot > 0 && tot == cls,
			})
		}
	}
	if epics == nil {
		// Non-nil so JSON serialization produces [] rather than null.
		epics = []epicStatusRow{}
	}

	// Omit free-form descriptions, notes, design, acceptance criteria, and
	// comments on list responses to match `bd list --brief`, while details
	// (/issues/{id}) and epics keep the full record.
	briefAll := make([]jsonlIssue, len(all))
	briefOpen := make([]jsonlIssue, 0, len(open))
	for i, iss := range all {
		iss.Description = ""
		iss.Notes = ""
		iss.Design = ""
		iss.AcceptanceCriteria = ""
		iss.Comments = nil
		briefAll[i] = iss
		if isOpenStatus(iss.Status) {
			briefOpen = append(briefOpen, iss)
		}
	}

	return &jsonlSnapshot{
		all:     briefAll,
		open:    briefOpen,
		byID:    byID,
		details: details,
		epics:   epics,
	}, nil
}

func resolveRelatedDependency(dep issueDependency, byID map[string]jsonlIssue) relatedIssue {
	if target, ok := byID[dep.DependsOnID]; ok {
		return relatedIssue{
			ID:             target.ID,
			Title:          target.Title,
			Description:    target.Description,
			Status:         target.Status,
			Priority:       target.Priority,
			IssueType:      target.IssueType,
			DependencyType: dep.Type,
		}
	}
	return relatedIssue{
		ID:             dep.DependsOnID,
		Title:          dep.DependsOnID,
		Status:         "unknown",
		Priority:       2,
		IssueType:      "task",
		DependencyType: dep.Type,
	}
}

func hasParentDep(deps []issueDependency, parentID string) bool {
	for _, d := range deps {
		if d.Type == depParentChild && d.DependsOnID == parentID {
			return true
		}
	}
	return false
}

func isOpenStatus(status string) bool {
	switch status {
	case "open", "in_progress", "blocked", "deferred":
		return true
	default:
		return false
	}
}

func (s *jsonlSnapshot) graphIssues(includeAll bool) []issue {
	src := s.open
	if includeAll {
		src = s.all
	}
	out := make([]issue, len(src))
	for i, it := range src {
		out[i] = issue{
			ID:           it.ID,
			Title:        it.Title,
			Status:       it.Status,
			Priority:     it.Priority,
			IssueType:    it.IssueType,
			Assignee:     it.Assignee,
			Parent:       it.Parent,
			Labels:       slices.Clone(it.Labels),
			Dependencies: it.Dependencies,
		}
	}
	return out
}

func (s *jsonlSnapshot) statusSummary() map[string]any {
	var openCnt, inProgCnt, closedCnt, blockedCnt, deferredCnt, eligibleEpics int
	for _, iss := range s.all {
		switch iss.Status {
		case "open":
			openCnt++
		case "in_progress":
			inProgCnt++
		case "closed":
			closedCnt++
		case "blocked":
			blockedCnt++
		case "deferred":
			deferredCnt++
		}
	}
	for _, ep := range s.epics {
		if ep.EligibleForClose {
			eligibleEpics++
		}
	}
	return map[string]any{
		"summary": map[string]any{
			"total_issues":               len(s.all),
			"open_issues":                openCnt,
			"in_progress_issues":         inProgCnt,
			"closed_issues":              closedCnt,
			"blocked_issues":             blockedCnt,
			"deferred_issues":            deferredCnt,
			"ready_issues":               openCnt,
			"epics_eligible_for_closure": eligibleEpics,
		},
	}
}

type ghCacheEntry struct {
	mu        sync.Mutex
	snapshot  *jsonlSnapshot
	fetchedAt time.Time
	lastUsed  time.Time
}

// githubSource fetches, parses, and caches .beads/issues.jsonl snapshots from
// GitHub repositories.
type githubSource struct {
	client     *http.Client
	rawBaseURL string
	apiBaseURL string
	token      string
	ttl        time.Duration
	watched    []ghRepo
	now        func() time.Time

	mu      sync.Mutex
	entries map[string]*ghCacheEntry
}

func newGitHubSource(watched []ghRepo, token string, ttl time.Duration) *githubSource {
	return &githubSource{
		client: &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: checkGitHubRedirect,
		},
		rawBaseURL: defaultGHRawURL,
		apiBaseURL: defaultGHAPIURL,
		token:      strings.TrimSpace(token),
		ttl:        ttl,
		watched:    watched,
		now:        time.Now,
		entries:    make(map[string]*ghCacheEntry),
	}
}

// checkGitHubRedirect bounds redirect hops and strips Authorization headers if
// a redirect ever leaves the originating host.
func checkGitHubRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("stopped after 5 redirects")
	}
	if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
		req.Header.Del("Authorization")
	}
	return nil
}

// WatchedIDs returns the canonical project IDs ("gh:owner:repo") for all
// configured watched GitHub repositories.
func (g *githubSource) WatchedIDs() []string {
	if g == nil || len(g.watched) == 0 {
		return nil
	}
	ids := make([]string, len(g.watched))
	for i, r := range g.watched {
		ids[i] = r.ProjectID()
	}
	return ids
}

func (g *githubSource) isWatched(repo ghRepo) bool {
	for _, w := range g.watched {
		if strings.EqualFold(w.Owner, repo.Owner) && strings.EqualFold(w.Repo, repo.Repo) {
			return true
		}
	}
	return false
}

func isValidTokenString(s string) bool {
	if len(s) == 0 || len(s) > 512 {
		return false
	}
	for _, r := range s {
		if r <= 0x20 || r >= 0x7f {
			return false
		}
	}
	return true
}

func (g *githubSource) resolveAuth(repo ghRepo, userToken string) (effectiveToken, cacheKey string, isPrivate bool, err error) {
	userToken = strings.TrimSpace(userToken)
	if userToken != "" {
		if !isValidTokenString(userToken) {
			return "", "", false, errInvalidGitHubToken
		}
		sum := sha256.Sum256([]byte(userToken))
		return userToken, fmt.Sprintf("u:%x:%s", sum[:8], repo.ProjectID()), true, nil
	}
	// Only attach the server-wide GITHUB_TOKEN to explicitly watched
	// repositories, preventing Confused Deputy probing of arbitrary private repos.
	if g.token != "" && g.isWatched(repo) {
		return g.token, "w:" + repo.ProjectID(), true, nil
	}
	return "", repo.ProjectID(), false, nil
}

func (g *githubSource) entry(key string) *ghCacheEntry {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	if e, ok := g.entries[key]; ok {
		e.lastUsed = now
		return e
	}
	if len(g.entries) >= maxCachedGHRepos {
		var oldestKey string
		var oldestTime time.Time
		for k, v := range g.entries {
			if oldestKey == "" || v.lastUsed.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.lastUsed
			}
		}
		if oldestKey != "" {
			delete(g.entries, oldestKey)
		}
	}
	e := &ghCacheEntry{lastUsed: now}
	g.entries[key] = e
	return e
}

// Snapshot returns the parsed JSONL snapshot for repo, fetching it from GitHub
// when not cached, expired, or forceRefresh is true.
func (g *githubSource) Snapshot(ctx context.Context, repo ghRepo, userToken string, forceRefresh bool) (*jsonlSnapshot, bool, error) {
	token, key, isPrivate, err := g.resolveAuth(repo, userToken)
	if err != nil {
		return nil, false, err
	}
	e := g.entry(key)
	e.mu.Lock()
	defer e.mu.Unlock()

	if !forceRefresh && e.snapshot != nil && g.now().Sub(e.fetchedAt) < g.ttl {
		return e.snapshot, isPrivate, nil
	}

	snap, err := g.fetchSnapshot(ctx, repo, token)
	if err != nil {
		if !forceRefresh && e.snapshot != nil {
			slog.WarnContext(ctx, "github fetch failed; serving cached snapshot", "repo", repo.ProjectID(), "error", err)
			e.fetchedAt = g.now()
			return e.snapshot, isPrivate, nil
		}
		return nil, isPrivate, err
	}
	e.snapshot = snap
	e.fetchedAt = g.now()
	return snap, isPrivate, nil
}

func (g *githubSource) fetchSnapshot(ctx context.Context, repo ghRepo, token string) (*jsonlSnapshot, error) {
	ref := repo.Ref
	if ref == "" {
		ref = "HEAD"
	}

	candidates := []string{".beads/issues.jsonl", "issues.jsonl"}
	for _, relPath := range candidates {
		snap, err := g.fetchCandidate(ctx, repo, ref, relPath, token)
		if errors.Is(err, errGitHubNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return snap, nil
	}
	return nil, errGitHubNotFound
}

func (g *githubSource) fetchCandidate(ctx context.Context, repo ghRepo, ref, relPath, token string) (*jsonlSnapshot, error) {
	req, err := g.buildFetchRequest(ctx, repo, ref, relPath, token)
	if err != nil {
		return nil, fmt.Errorf("building github request: %w", err)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching %s/%s: %w", repo.Owner, repo.Repo, err)
	}
	defer func() {
		// Response body close errors on read-only HTTP GETs are non-actionable.
		_ = resp.Body.Close()
	}()

	switch resp.StatusCode {
	case http.StatusOK:
		snap, err := parseIssuesJSONL(io.LimitReader(resp.Body, maxJSONLBytes))
		if err != nil {
			return nil, fmt.Errorf("parsing %s in %s/%s: %w", relPath, repo.Owner, repo.Repo, err)
		}
		return snap, nil
	case http.StatusNotFound:
		return nil, errGitHubNotFound
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, errGitHubUnauthorized
	default:
		return nil, fmt.Errorf("github returned HTTP %d for %s/%s", resp.StatusCode, repo.Owner, repo.Repo)
	}
}

func (g *githubSource) buildFetchRequest(ctx context.Context, repo ghRepo, ref, relPath, token string) (*http.Request, error) {
	if token != "" {
		apiBase := strings.TrimSuffix(g.apiBaseURL, "/")
		if apiBase == "" {
			apiBase = defaultGHAPIURL
		}
		apiURL := fmt.Sprintf("%s/repos/%s/%s/contents/%s",
			apiBase,
			url.PathEscape(repo.Owner),
			url.PathEscape(repo.Repo),
			relPath,
		)
		if ref != "" && ref != "HEAD" {
			apiURL += "?ref=" + url.QueryEscape(ref)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "beads-run/1.0")
		req.Header.Set("Accept", "application/vnd.github.raw+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		req.Header.Set("Authorization", "Bearer "+token)
		return req, nil
	}

	rawBase := strings.TrimSuffix(g.rawBaseURL, "/")
	if rawBase == "" {
		rawBase = defaultGHRawURL
	}
	rawURL := fmt.Sprintf("%s/%s/%s/%s/%s",
		rawBase,
		url.PathEscape(repo.Owner),
		url.PathEscape(repo.Repo),
		url.PathEscape(ref),
		relPath,
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "beads-run/1.0")
	return req, nil
}
