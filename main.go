// Command beads-api serves a web UI and an HTTP API over bd (beads) issue
// trackers federated through a Google Cloud Storage bucket.
//
// Each project is a Dolt remote at $BASE_GCS_URI/<project_id>. On first use
// the service clones it into a local workspace with `bd init --remote`, then
// answers requests by running bd against that workspace.
//
// Configuration (environment variables):
//
//	BASE_GCS_URI       gs://bucket[/prefix] holding one Dolt remote per project (required)
//	GITHUB_REPOS       comma-separated watched GitHub repos, e.g. owner/repo (optional)
//	GITHUB_TOKEN       GitHub personal access token for private repos / rate limits (optional)
//	PORT               listen port (default 8080)
//	WORKSPACE_DIR      root for local workspaces (default /tmp/beads-workspaces)
//	UI_DIR             directory of built UI assets (default ui/dist)
//	PULL_INTERVAL      minimum time between pulls per project (default 30s)
//	BD_TIMEOUT         deadline for each bd invocation (default 2m)
//	PROJECT_CACHE_TTL  how long the GCS project listing is cached (default 1m)
//	DOLT_MODE          Dolt engine mode: "server" (default, shared local dolt sql-server) or "embedded"
//	DOLT_SERVER_HOST   optional externally managed dolt sql-server host (skips starting a local server)
//	DOLT_SERVER_PORT   optional dolt sql-server TCP port (default: ephemeral for managed, 3307 for external)
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"cloud.google.com/go/storage"
	"github.com/ghchinoy/mcpkit/telemetry"
	"github.com/ghchinoy/mcpkit/transport"
)

// Build metadata injected via -ldflags at build time (Makefile, Dockerfile, GoReleaser).
var (
	version     = "dev"
	commit      = "none"
	date        = "unknown"
	bdVersion   = ""
	doltVersion = ""
)

// config is the service configuration, read from the environment.
type config struct {
	baseURI         string
	githubRepos     []ghRepo
	githubToken     string
	port            string
	workspaceDir    string
	uiDir           string
	doltMode        string
	doltServerHost  string
	doltServerPort  int
	pullInterval    time.Duration
	bdTimeout       time.Duration
	projectCacheTTL time.Duration
}

func configFromEnv() (config, error) {
	cfg := config{
		baseURI:        os.Getenv("BASE_GCS_URI"),
		githubToken:    os.Getenv("GITHUB_TOKEN"),
		port:           envOr("PORT", "8080"),
		workspaceDir:   envOr("WORKSPACE_DIR", "/tmp/beads-workspaces"),
		uiDir:          envOr("UI_DIR", "ui/dist"),
		doltMode:       envOr("DOLT_MODE", doltModeServer),
		doltServerHost: os.Getenv("DOLT_SERVER_HOST"),
	}
	if cfg.baseURI == "" {
		return config{}, errors.New("BASE_GCS_URI is not set")
	}
	if cfg.doltMode != doltModeServer && cfg.doltMode != doltModeEmbedded {
		return config{}, fmt.Errorf("invalid DOLT_MODE=%q (must be %q or %q)", cfg.doltMode, doltModeServer, doltModeEmbedded)
	}
	if rawPort := os.Getenv("DOLT_SERVER_PORT"); rawPort != "" {
		port, err := strconv.Atoi(rawPort)
		if err != nil || port <= 0 || port > 65535 {
			return config{}, fmt.Errorf("invalid DOLT_SERVER_PORT=%q", rawPort)
		}
		cfg.doltServerPort = port
	}
	ghRepos, err := parseWatchedGitHubRepos(os.Getenv("GITHUB_REPOS"))
	if err != nil {
		return config{}, fmt.Errorf("parsing GITHUB_REPOS: %w", err)
	}
	cfg.githubRepos = ghRepos
	durations := []struct {
		name string
		def  time.Duration
		dst  *time.Duration
	}{
		{"PULL_INTERVAL", 30 * time.Second, &cfg.pullInterval},
		{"BD_TIMEOUT", 2 * time.Minute, &cfg.bdTimeout},
		{"PROJECT_CACHE_TTL", time.Minute, &cfg.projectCacheTTL},
	}
	for _, d := range durations {
		v, err := envDuration(d.name, d.def)
		if err != nil {
			return config{}, err
		}
		*d.dst = v
	}
	return cfg, nil
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func envDuration(name string, def time.Duration) (time.Duration, error) {
	v := os.Getenv(name)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("parsing %s=%q: %w", name, v, err)
	}
	return d, nil
}

func main() {
	portFlag := flag.String("port", "", "listen port (overrides PORT environment variable)")
	versionFlag := flag.Bool("version", false, "print version information and exit")
	flag.Parse()

	if *versionFlag {
		fmt.Printf("beads-api %s (commit %s, built %s", version, commit, date)
		if bdVersion != "" {
			fmt.Printf(", bd %s", bdVersion)
		}
		if doltVersion != "" {
			fmt.Printf(", dolt %s", doltVersion)
		}
		fmt.Println(")")
		return
	}

	slog.SetDefault(wrapRedactingLogger(telemetry.NewLogger()))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *portFlag); err != nil {
		slog.Error("fatal error", "error", err)
		os.Exit(1)
	}
}

func wrapRedactingLogger(base *slog.Logger, redactedLiterals ...string) *slog.Logger {
	if base == nil {
		base = telemetry.NewLogger()
	}
	return slog.New(telemetry.NewRedactingHandler(
		base.Handler(),
		telemetry.WithRedactedLiterals(redactedLiterals...),
	))
}

func run(ctx context.Context, portOverride string) error {
	cfg, err := configFromEnv()
	if err != nil {
		return err
	}
	logger := wrapRedactingLogger(telemetry.NewLogger(), cfg.githubToken)
	slog.SetDefault(logger)
	if portOverride != "" {
		cfg.port = portOverride
	}
	loc, err := parseGCSURI(cfg.baseURI)
	if err != nil {
		return err
	}
	client, err := storage.NewClient(ctx)
	if err != nil {
		return fmt.Errorf("creating storage client: %w", err)
	}
	defer func() {
		if err := client.Close(); err != nil {
			slog.Warn("closing storage client", "error", err)
		}
	}()

	lister := &gcsProjectLister{client: client, loc: loc}
	runner := execRunner{binary: "bd", timeout: cfg.bdTimeout}
	doltEndpoint, cleanupDolt, err := resolveDoltServer(ctx, cfg)
	if err != nil {
		return err
	}
	defer cleanupDolt()
	if doltEndpoint != nil {
		runner.extraEnv = []string{
			"BEADS_DOLT_SERVER_HOST=" + doltEndpoint.host,
			"BEADS_DOLT_SERVER_PORT=" + strconv.Itoa(doltEndpoint.port),
		}
	}
	runtimeBDVer := resolveRuntimeVersion(detectToolVersion(ctx, "bd", "version"), bdVersion)
	runtimeDoltVer := resolveRuntimeVersion(detectToolVersion(ctx, "dolt", "version"), doltVersion)

	workspaces := newWorkspaceManager(cfg.workspaceDir, loc.ProjectURI, runner, cfg.pullInterval)
	workspaces.doltServer = doltEndpoint
	if doltEndpoint != nil {
		workspaces.dropDatabase = doltEndpoint.DropDatabase
	}
	workspaces.remoteRevision = lister.RemoteRevision
	srv := &server{
		baseGCSURI:  cfg.baseURI,
		bdVersion:   runtimeBDVer,
		doltVersion: runtimeDoltVer,
		catalog:     newProjectCatalog(lister, cfg.projectCacheTTL),
		workspaces:  workspaces,
		runner:      runner,
		github:      newGitHubSource(cfg.githubRepos, cfg.githubToken, cfg.pullInterval),
		uiDir:       cfg.uiDir,
		logger:      logger,
	}
	srv.mcpServer = srv.newMCPServer()
	httpServer := transport.NewHTTPServer(":"+cfg.port, srv.routes())

	errCh := make(chan error, 1)
	go func() {
		slog.Info("server listening",
			"port", cfg.port,
			"base_gcs_uri", cfg.baseURI,
			"version", version,
			"bd_version", runtimeBDVer,
			"dolt_version", runtimeDoltVer,
		)
		errCh <- httpServer.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		return fmt.Errorf("serving HTTP: %w", err)
	case <-ctx.Done():
	}
	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return httpServer.Shutdown(shutdownCtx)
}
