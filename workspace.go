package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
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
	root         string
	remoteURI    func(projectID string) string
	runner       bdRunner
	pullInterval time.Duration
	now          func() time.Time

	mu       sync.Mutex
	projects map[string]*projectWorkspace
}

// projectWorkspace is the per-project state guarded by its own mutex.
type projectWorkspace struct {
	mu       sync.Mutex
	lastPull time.Time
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
		// A failed pull is not fatal: serve the last known state.
		if _, err := m.runner.Run(ctx, dir, "dolt", "pull"); err != nil {
			slog.WarnContext(ctx, "pull failed; serving cached state", "project", projectID, "error", err)
		}
		p.lastPull = m.now()
		return dir, nil
	case !errors.Is(err, fs.ErrNotExist):
		return "", fmt.Errorf("checking workspace for %q: %w", projectID, err)
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("creating workspace for %q: %w", projectID, err)
	}
	// bd init --remote clones the Dolt database from the bucket and records
	// it as sync.remote, so later `bd dolt pull` / `bd sync` need no flags.
	remote := m.remoteURI(projectID)
	if _, err := m.runner.Run(ctx, dir, "init", "--non-interactive", "--skip-agents", "--remote", remote); err != nil {
		// Remove the partial clone so the next request retries from scratch.
		if rmErr := os.RemoveAll(dir); rmErr != nil {
			slog.ErrorContext(ctx, "removing failed workspace", "project", projectID, "error", rmErr)
		}
		return "", fmt.Errorf("cloning %q from %s: %w", projectID, remote, err)
	}
	p.lastPull = m.now()
	return dir, nil
}
