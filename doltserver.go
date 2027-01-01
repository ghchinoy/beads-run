package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	doltModeServer   = "server"
	doltModeEmbedded = "embedded"

	defaultExternalDoltPort = 3307
	doltStartupTimeout      = 15 * time.Second
	doltShutdownTimeout     = 5 * time.Second
	doltDropTimeout         = 10 * time.Second
)

// doltServerEndpoint identifies a running dolt sql-server that bd workspaces
// connect to in external server mode.
type doltServerEndpoint struct {
	host string
	port int
}

// DropDatabase removes dbName from the running dolt sql-server if it exists.
// It connects directly via the dolt CLI so cleanup still succeeds when a
// failed bd init left no usable workspace or hit bd's schema migration gate.
func (e *doltServerEndpoint) DropDatabase(ctx context.Context, dbName string) error {
	if e == nil {
		return nil
	}
	if !validDoltDatabaseName(dbName) {
		return fmt.Errorf("invalid dolt database name %q", dbName)
	}
	dropCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), doltDropTimeout)
	defer cancel()
	query := fmt.Sprintf("DROP DATABASE IF EXISTS `%s`;", dbName)
	cmd := exec.CommandContext(
		dropCtx,
		"dolt",
		"--host", e.host,
		"--port", strconv.Itoa(e.port),
		"--user", "root",
		"--no-tls",
		"sql", "-q", query,
	)
	cmd.Env = append(os.Environ(), "DOLT_CLI_PASSWORD=")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("dropping dolt database %q: %w: %s", dbName, err, msg)
		}
		return fmt.Errorf("dropping dolt database %q: %w", dbName, err)
	}
	return nil
}

func validDoltDatabaseName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !isAlnum && r != '_' {
			return false
		}
	}
	return true
}

// managedDoltServer supervises a local dolt sql-server child process shared
// across all cloned workspaces. Using the external Dolt CLI server lets bd
// v1.3.x read both Dolt 1.x and Dolt 2.x federated GCS remotes without hitting
// embeddeddolt format mismatches.
type managedDoltServer struct {
	endpoint doltServerEndpoint
	cmd      *exec.Cmd

	done chan struct{}
	err  error

	closeOnce sync.Once
	stderr    bytes.Buffer
}

// startManagedDoltServer launches a local dolt sql-server bound to 127.0.0.1
// serving databases under dataDir and waits until it accepts TCP connections.
// If port is 0, an available loopback port is selected automatically.
func startManagedDoltServer(ctx context.Context, dataDir string, port int) (*managedDoltServer, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("creating dolt server data dir %q: %w", dataDir, err)
	}
	if port == 0 {
		var err error
		port, err = pickFreeLoopbackPort()
		if err != nil {
			return nil, fmt.Errorf("selecting dolt server port: %w", err)
		}
	}

	srv := &managedDoltServer{
		endpoint: doltServerEndpoint{host: "127.0.0.1", port: port},
		done:     make(chan struct{}),
	}
	cmd := exec.Command(
		"dolt", "sql-server",
		"--host", srv.endpoint.host,
		"--port", strconv.Itoa(srv.endpoint.port),
		"--data-dir", dataDir,
		"--loglevel", "warning",
	)
	cmd.Stderr = &srv.stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("starting dolt sql-server: %w", err)
	}
	srv.cmd = cmd

	go func() {
		srv.err = cmd.Wait()
		close(srv.done)
	}()

	if err := srv.waitReady(ctx, doltStartupTimeout); err != nil {
		_ = srv.Close()
		return nil, err
	}
	slog.InfoContext(ctx, "managed dolt sql-server started",
		"host", srv.endpoint.host,
		"port", srv.endpoint.port,
		"data_dir", dataDir,
		"pid", cmd.Process.Pid,
	)
	return srv, nil
}

func (s *managedDoltServer) Endpoint() doltServerEndpoint {
	return s.endpoint
}

func (s *managedDoltServer) waitReady(ctx context.Context, timeout time.Duration) error {
	addr := net.JoinHostPort(s.endpoint.host, strconv.Itoa(s.endpoint.port))
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	for {
		dialer := net.Dialer{Timeout: 250 * time.Millisecond}
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		select {
		case <-s.done:
			msg := strings.TrimSpace(s.stderr.String())
			if msg != "" {
				return fmt.Errorf("dolt sql-server exited during startup (%w): %s", s.err, msg)
			}
			return fmt.Errorf("dolt sql-server exited during startup: %w", s.err)
		case <-ctx.Done():
			return fmt.Errorf("waiting for dolt sql-server on %s: %w", addr, ctx.Err())
		case <-deadline.C:
			return fmt.Errorf("timed out waiting for dolt sql-server on %s", addr)
		case <-ticker.C:
		}
	}
}

// Close gracefully terminates the managed dolt sql-server process.
func (s *managedDoltServer) Close() error {
	var closeErr error
	s.closeOnce.Do(func() {
		if s.cmd == nil || s.cmd.Process == nil {
			return
		}
		select {
		case <-s.done:
			return
		default:
		}
		if err := s.cmd.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
			closeErr = fmt.Errorf("signaling dolt sql-server: %w", err)
		}
		timer := time.NewTimer(doltShutdownTimeout)
		defer timer.Stop()
		select {
		case <-s.done:
		case <-timer.C:
			if killErr := s.cmd.Process.Kill(); killErr != nil && !errors.Is(killErr, os.ErrProcessDone) && closeErr == nil {
				closeErr = fmt.Errorf("killing dolt sql-server: %w", killErr)
			}
			<-s.done
		}
	})
	return closeErr
}

// resolveDoltServer returns the doltServerEndpoint and a cleanup function for
// the configured Dolt mode. In embedded mode it returns (nil, noop, nil).
func resolveDoltServer(ctx context.Context, cfg config) (*doltServerEndpoint, func(), error) {
	noop := func() {}
	if cfg.doltMode != doltModeServer {
		return nil, noop, nil
	}
	if cfg.doltServerHost != "" {
		port := cfg.doltServerPort
		if port == 0 {
			port = defaultExternalDoltPort
		}
		ep := doltServerEndpoint{host: cfg.doltServerHost, port: port}
		return &ep, noop, nil
	}
	dataDir := filepath.Join(cfg.workspaceDir, ".dolt-server")
	managed, err := startManagedDoltServer(ctx, dataDir, cfg.doltServerPort)
	if err != nil {
		return nil, noop, err
	}
	ep := managed.Endpoint()
	cleanup := func() {
		if err := managed.Close(); err != nil {
			slog.Warn("closing managed dolt sql-server", "error", err)
		}
	}
	return &ep, cleanup, nil
}

func pickFreeLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = ln.Close() }()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return 0, errors.New("unexpected listener address type")
	}
	return addr.Port, nil
}

// doltDatabaseName returns a deterministic, collision-free SQL database name
// for projectID and clone generation. The prefix avoids SQL reserved words and
// leading digits, and the short hash prevents collisions between project IDs
// that normalize to the same slug (e.g., "foo-bar" vs "foo_bar").
func doltDatabaseName(projectID string, generation int) string {
	var b strings.Builder
	prevUnderscore := false
	for _, r := range strings.ToLower(projectID) {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if isAlnum {
			b.WriteRune(r)
			prevUnderscore = false
			continue
		}
		if !prevUnderscore && b.Len() > 0 {
			b.WriteByte('_')
			prevUnderscore = true
		}
	}
	slug := strings.Trim(b.String(), "_")
	if len(slug) > 32 {
		slug = strings.TrimRight(slug[:32], "_")
	}
	if slug == "" {
		slug = "proj"
	}
	sum := sha256.Sum256([]byte(projectID))
	shortHash := hex.EncodeToString(sum[:4])
	if generation <= 0 {
		generation = 1
	}
	return fmt.Sprintf("beads_%s_%s_g%d", slug, shortHash, generation)
}
