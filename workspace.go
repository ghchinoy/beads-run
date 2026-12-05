package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// workspaceManager lazily clones federated projects into local bd workspaces
// and serializes bd access per project.
//
// bd's embedded Dolt engine holds a per-database lock, so every bd invocation
// for a project runs under that project's mutex. Different projects proceed
// in parallel.
type workspaceManager struct {
	root           string
	remoteURI      func(projectID string) string
	remoteRevision func(ctx context.Context, projectID string) (string, error)
	runner         bdRunner
	pullInterval   time.Duration
	now            func() time.Time

	mu       sync.Mutex
	projects map[string]*projectWorkspace
}

// projectWorkspace is the per-project state guarded by its own mutex.
type projectWorkspace struct {
	mu           sync.Mutex
	lastPull     time.Time
	lastRevision string
	schemaDrift  bool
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
		m.pullOrReclone(ctx, dir, projectID, rev, p)
		p.lastPull = m.now()
		return dir, nil
	case !errors.Is(err, fs.ErrNotExist):
		return "", fmt.Errorf("checking workspace for %q: %w", projectID, err)
	}

	rev := m.fetchRevision(ctx, projectID)
	if err := m.cloneInto(ctx, dir, projectID); err != nil {
		return "", err
	}
	p.lastRevision = rev
	p.lastPull = m.now()
	return dir, nil
}

// pullOrReclone refreshes an existing workspace with a Dolt pull, falling back
// to a clean re-clone when local schema drift blocks the pull. Failures are
// logged and non-fatal so callers can serve the last cached state.
// Must be called with p.mu held.
func (m *workspaceManager) pullOrReclone(ctx context.Context, dir, projectID, rev string, p *projectWorkspace) {
	_, pullErr := m.runner.Run(ctx, dir, "dolt", "pull")
	if pullErr == nil {
		p.schemaDrift = false
		p.lastRevision = rev
		return
	}
	if !isPullStompedError(pullErr) {
		slog.WarnContext(ctx, "pull failed; serving cached state", "project", projectID, "error", pullErr)
		return
	}
	p.schemaDrift = true
	slog.WarnContext(ctx, "pull blocked by local schema drift; re-cloning workspace", "project", projectID, "error", pullErr)
	if recloneErr := m.reclone(ctx, dir, projectID); recloneErr != nil {
		slog.WarnContext(ctx, "re-clone failed; serving cached state", "project", projectID, "error", recloneErr)
		return
	}
	p.lastRevision = rev
	slog.InfoContext(ctx, "workspace refreshed via clean re-clone", "project", projectID)
}

func (m *workspaceManager) cloneInto(ctx context.Context, dir, projectID string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating workspace for %q: %w", projectID, err)
	}
	// bd init --remote clones the Dolt database from the bucket and records
	// it as sync.remote, so later `bd dolt pull` / `bd sync` need no flags.
	remote := m.remoteURI(projectID)
	if _, err := m.runner.Run(ctx, dir, "init", "--non-interactive", "--skip-agents", "--remote", remote); err != nil {
		// Remove the partial clone so the next request retries from scratch.
		if rmErr := os.RemoveAll(dir); rmErr != nil {
			slog.ErrorContext(ctx, "removing failed workspace", "project", projectID, "error", rmErr)
		}
		return fmt.Errorf("cloning %q from %s: %w", projectID, remote, err)
	}
	return nil
}

// reclone stages a fresh clone in a sibling directory and swaps it into dir so
// a failed clone never destroys the existing cached workspace.
func (m *workspaceManager) reclone(ctx context.Context, dir, projectID string) error {
	staging := dir + ".reclone"
	if err := os.RemoveAll(staging); err != nil {
		return fmt.Errorf("cleaning staging workspace for %q: %w", projectID, err)
	}
	if err := m.cloneInto(ctx, staging, projectID); err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		if rmErr := os.RemoveAll(staging); rmErr != nil {
			slog.ErrorContext(ctx, "removing staging workspace", "project", projectID, "error", rmErr)
		}
		return fmt.Errorf("removing stale workspace for %q: %w", projectID, err)
	}
	if err := os.Rename(staging, dir); err != nil {
		return fmt.Errorf("activating re-cloned workspace for %q: %w", projectID, err)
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
