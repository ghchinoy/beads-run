package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// workspaceManager lazily clones federated projects into local bd workspaces
// and serializes bd access per project.
//
// Each project runs under its own mutex so concurrent requests cannot race on
// clone/pull or Dolt database locks. Different projects proceed in parallel.
type workspaceManager struct {
	root           string
	remoteURI      func(projectID string) string
	remoteRevision func(ctx context.Context, projectID string) (string, error)
	runner         bdRunner
	doltServer     *doltServerEndpoint
	dropDatabase   func(ctx context.Context, dbName string) error
	pullInterval   time.Duration
	now            func() time.Time

	mu       sync.Mutex
	projects map[string]*projectWorkspace
}

// projectWorkspace is the per-project state guarded by its own mutex.
type projectWorkspace struct {
	mu            sync.Mutex
	lastPull      time.Time
	lastRevision  string
	schemaDrift   bool
	generation    int
	lastFailedGen int
}

func newWorkspaceManager(root string, remoteURI func(string) string, runner bdRunner, pullInterval time.Duration) *workspaceManager {
	return &workspaceManager{
		root:         root,
		remoteURI:    remoteURI,
		runner:       runner,
		pullInterval: pullInterval,
		now:          time.Now,
		projects:     make(map[string]*projectWorkspace),
	}
}

func (m *workspaceManager) project(projectID string) *projectWorkspace {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.projects[projectID]
	if !ok {
		p = &projectWorkspace{}
		m.projects[projectID] = p
	}
	return p
}

// WorkspaceStatus reports whether projectID already has a local clone on disk,
// when it was last pulled, and whether it recently hit schema drift.
func (m *workspaceManager) WorkspaceStatus(projectID string) (cached bool, lastPull time.Time, schemaDrift bool) {
	if _, err := os.Stat(filepath.Join(m.root, projectID, ".beads")); err == nil {
		cached = true
	}
	m.mu.Lock()
	p, ok := m.projects[projectID]
	m.mu.Unlock()
	if !ok {
		return cached, time.Time{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return cached, p.lastPull, p.schemaDrift
}

// HasSchemaDrift reports whether projectID's remote recently triggered a
// stomped-merge schema-drift recovery on pull.
func (m *workspaceManager) HasSchemaDrift(projectID string) bool {
	m.mu.Lock()
	p, ok := m.projects[projectID]
	m.mu.Unlock()
	if !ok {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.schemaDrift
}

// Do prepares the workspace for projectID (cloning it on first use and pulling
// at most once per pull interval) and then calls fn with the workspace
// directory while holding the project's lock.
//
// projectID must already be validated; it is used as a path element.
func (m *workspaceManager) Do(ctx context.Context, projectID string, fn func(dir string) error) error {
	p := m.project(projectID)
	p.mu.Lock()
	defer p.mu.Unlock()

	dir, err := m.prepare(ctx, projectID, p)
	if err != nil {
		return err
	}
	return fn(dir)
}

// Refresh checks the remote for updates regardless of pullInterval and pulls
// (or re-clones on schema drift) if the remote revision changed or cannot be
// determined. It reports whether a refresh succeeded so callers can retry
// lookups against newly pulled commits.
func (m *workspaceManager) Refresh(ctx context.Context, projectID string) (bool, error) {
	p := m.project(projectID)
	p.mu.Lock()
	defer p.mu.Unlock()

	dir := filepath.Join(m.root, projectID)
	if _, err := os.Stat(filepath.Join(dir, ".beads")); err != nil {
		if _, prepErr := m.prepare(ctx, projectID, p); prepErr != nil {
			return false, prepErr
		}
		return true, nil
	}
	rev := m.fetchRevision(ctx, projectID)
	if rev != "" && rev == p.lastRevision {
		p.lastPull = m.now()
		return false, nil
	}
	updated := m.pullOrReclone(ctx, dir, projectID, rev, p)
	p.lastPull = m.now()
	return updated, nil
}

// prepare must be called with p.mu held.
func (m *workspaceManager) prepare(ctx context.Context, projectID string, p *projectWorkspace) (string, error) {
	dir := filepath.Join(m.root, projectID)
	_, err := os.Stat(filepath.Join(dir, ".beads"))
	switch {
	case err == nil:
		if m.now().Sub(p.lastPull) < m.pullInterval {
			return dir, nil
		}
		rev := m.fetchRevision(ctx, projectID)
		if rev != "" && rev == p.lastRevision {
			p.lastPull = m.now()
			return dir, nil
		}
		// A failed pull is not fatal: serve the last known state.
		_ = m.pullOrReclone(ctx, dir, projectID, rev, p)
		p.lastPull = m.now()
		return dir, nil
	case !errors.Is(err, fs.ErrNotExist):
		return "", fmt.Errorf("checking workspace for %q: %w", projectID, err)
	}

	rev := m.fetchRevision(ctx, projectID)
	gen := max(p.generation, p.lastFailedGen) + 1
	if err := m.cloneInto(ctx, dir, projectID, gen, p); err != nil {
		return "", err
	}
	p.generation = gen
	p.lastRevision = rev
	p.lastPull = m.now()
	return dir, nil
}

// pullOrReclone refreshes an existing workspace with a Dolt pull, falling back
// to a clean re-clone when local schema drift blocks the pull. Failures are
// logged and non-fatal so callers can serve the last cached state. It reports
// whether the pull or re-clone succeeded.
// Must be called with p.mu held.
func (m *workspaceManager) pullOrReclone(ctx context.Context, dir, projectID, rev string, p *projectWorkspace) bool {
	_, pullErr := m.runner.Run(ctx, dir, "dolt", "pull")
	if pullErr == nil {
		p.schemaDrift = false
		p.lastRevision = rev
		return true
	}
	if !isPullStompedError(pullErr) {
		slog.WarnContext(ctx, "pull failed; serving cached state", "project", projectID, "error", pullErr)
		return false
	}
	p.schemaDrift = true
	slog.WarnContext(ctx, "pull blocked by local schema drift; re-cloning workspace", "project", projectID, "error", pullErr)
	if recloneErr := m.reclone(ctx, dir, projectID, p); recloneErr != nil {
		slog.WarnContext(ctx, "re-clone failed; serving cached state", "project", projectID, "error", recloneErr)
		return false
	}
	p.lastRevision = rev
	slog.InfoContext(ctx, "workspace refreshed via clean re-clone", "project", projectID)
	return true
}

func (m *workspaceManager) cloneInto(ctx context.Context, dir, projectID string, generation int, p *projectWorkspace) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating workspace for %q: %w", projectID, err)
	}
	// bd init --remote clones the Dolt database from the bucket and records
	// it as sync.remote, so later `bd dolt pull` / `bd sync` need no flags.
	remote := m.remoteURI(projectID)
	args := []string{"init", "--non-interactive", "--skip-agents", "--remote", remote}
	if m.doltServer != nil {
		args = []string{
			"init", "--non-interactive", "--skip-agents", "--skip-hooks",
			"--server", "--external",
			"--server-host", m.doltServer.host,
			"--server-port", strconv.Itoa(m.doltServer.port),
			"--database", doltDatabaseName(projectID, generation),
			"--remote", remote,
		}
	}
	_, err := m.runner.Run(ctx, dir, args...)
	dropFailed := false
	if err != nil && m.doltServer != nil && isDatabaseExistsError(err) {
		// An external dolt sql-server may still hold a database with this name
		// from a prior crashed instance. Drop it and retry once before failing.
		if rmErr := os.RemoveAll(dir); rmErr != nil {
			slog.ErrorContext(ctx, "removing workspace before retry", "project", projectID, "error", rmErr)
		}
		if m.cleanupFailedDatabase(ctx, projectID, generation) {
			if mkErr := os.MkdirAll(dir, 0o755); mkErr != nil {
				return fmt.Errorf("recreating workspace for %q: %w", projectID, mkErr)
			}
			_, err = m.runner.Run(ctx, dir, args...)
		} else {
			dropFailed = true
		}
	}
	if err != nil {
		// Remove the partial clone so the next request retries from scratch.
		if rmErr := os.RemoveAll(dir); rmErr != nil {
			slog.ErrorContext(ctx, "removing failed workspace", "project", projectID, "error", rmErr)
		}
		if dropFailed || !m.cleanupFailedDatabase(ctx, projectID, generation) {
			if p != nil {
				p.lastFailedGen = max(p.lastFailedGen, generation)
			}
		}
		return fmt.Errorf("cloning %q from %s: %w", projectID, remote, err)
	}
	return nil
}

// cleanupFailedDatabase drops a partially cloned SQL database from the shared
// dolt sql-server after a failed bd init. It returns true when no database was
// left behind (embedded mode or drop succeeded), and false if the database may
// still exist so callers advance the generation counter on retry.
func (m *workspaceManager) cleanupFailedDatabase(ctx context.Context, projectID string, generation int) bool {
	if m.doltServer == nil {
		return true
	}
	if m.dropDatabase == nil {
		return false
	}
	dbName := doltDatabaseName(projectID, generation)
	if err := m.dropDatabase(ctx, dbName); err != nil {
		slog.WarnContext(ctx, "dropping orphaned dolt database after failed clone",
			"project", projectID, "database", dbName, "error", err)
		return false
	}
	return true
}

// reclone stages a fresh clone in a sibling directory and swaps it into dir so
// a failed clone never destroys the existing cached workspace.
func (m *workspaceManager) reclone(ctx context.Context, dir, projectID string, p *projectWorkspace) error {
	staging := dir + ".reclone"
	if err := os.RemoveAll(staging); err != nil {
		return fmt.Errorf("cleaning staging workspace for %q: %w", projectID, err)
	}
	prevGen := p.generation
	nextGen := max(p.generation, p.lastFailedGen) + 1
	if nextGen <= 1 {
		nextGen = 2
	}
	if err := m.cloneInto(ctx, staging, projectID, nextGen, p); err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		if rmErr := os.RemoveAll(staging); rmErr != nil {
			slog.ErrorContext(ctx, "removing staging workspace", "project", projectID, "error", rmErr)
		}
		if !m.cleanupFailedDatabase(ctx, projectID, nextGen) {
			p.lastFailedGen = max(p.lastFailedGen, nextGen)
		}
		return fmt.Errorf("removing stale workspace for %q: %w", projectID, err)
	}
	if err := os.Rename(staging, dir); err != nil {
		return fmt.Errorf("activating re-cloned workspace for %q: %w", projectID, err)
	}
	p.generation = nextGen
	if m.doltServer != nil && prevGen > 0 {
		oldDB := doltDatabaseName(projectID, prevGen)
		if m.dropDatabase != nil {
			if dropErr := m.dropDatabase(ctx, oldDB); dropErr != nil {
				slog.WarnContext(ctx, "dropping replaced dolt database", "project", projectID, "database", oldDB, "error", dropErr)
			}
		} else if _, dropErr := m.runner.Run(ctx, dir, "sql", "-q", fmt.Sprintf("DROP DATABASE IF EXISTS `%s`;", oldDB)); dropErr != nil {
			slog.WarnContext(ctx, "dropping replaced dolt database", "project", projectID, "database", oldDB, "error", dropErr)
		}
	}
	return nil
}

func (m *workspaceManager) fetchRevision(ctx context.Context, projectID string) string {
	if m.remoteRevision == nil {
		return ""
	}
	rev, err := m.remoteRevision(ctx, projectID)
	if err != nil {
		slog.DebugContext(ctx, "checking remote revision failed; falling back to pull", "project", projectID, "error", err)
		return ""
	}
	return rev
}

// isPullStompedError reports whether err is Dolt refusing to merge because a
// local working-set table (such as an ignored events table created by local
// schema migrations) would be overwritten by a versioned table on origin/main.
func isPullStompedError(err error) bool {
	const needle = "local changes would be stomped by merge"
	if bdErr, ok := errors.AsType[*bdError](err); ok {
		return strings.Contains(bdErr.Stderr, needle) || strings.Contains(bdErr.EnvelopeError(), needle)
	}
	return err != nil && strings.Contains(err.Error(), needle)
}

// isDatabaseExistsError reports whether err is Dolt rejecting a clone because
// the target SQL database name already exists on the shared dolt sql-server
// (MySQL/Dolt Error 1007).
func isDatabaseExistsError(err error) bool {
	if err == nil {
		return false
	}
	return containsAnyFold(bdErrorTexts(err), "error 1007", "database exists")
}
