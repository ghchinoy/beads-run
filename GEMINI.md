# Beads Run API - Operational Guidelines

This file serves as the core context and operational directive for AI agents working on the `beads-run` repository. It outlines the overarching objectives, architectural techniques, and strict operational rules.

## Overall Objectives
The primary goal of this project is to build and maintain a lightweight, stateless Cloud Run service that wraps the `bd` (Beads) CLI and synchronizes its underlying Dolt database with Google Cloud Storage (GCS) via Federation. The API supports dynamic, path-based access to multiple beads federated projects backed by a single GCS bucket.

## Technical Architecture & Techniques

### Backend (Go + http.ServeMux)
* **API Wrapper:** The Go backend serves as a stateless HTTP API proxy. It uses the `os/exec` package to invoke the `bd` CLI binary locally against dynamic workspaces. Code is split by responsibility in `package main`: `main.go` (config/startup), `server.go` (routes, validation), `workspace.go` (clone/pull, per-project locks), `bd.go` (subprocess runner), `gcs.go` (bucket listing), `graph.go` (Cytoscape graph).
* **Style:** Go code follows the go-readability guidelines (gofmt, slog, wrapped errors, table-driven tests with `cmp.Diff`). Run `make check` before committing.
* **Lazy Initialization:** When a known project (one listed in the bucket) is requested, the API checks if a local workspace exists in `$WORKSPACE_DIR/{project_id}`. If not, it clones it with `bd init --remote`; afterwards it pulls at most once per `PULL_INTERVAL`. Unknown projects return 404; onboarding is documented in `docs/onboarding.md`.
* **GCS Interaction:** The API uses the native `cloud.google.com/go/storage` Go SDK to perform operations like listing directories (projects) directly from the GCS bucket (`BASE_GCS_URI`), avoiding the need to install the heavy `gcloud` CLI in the container.
* **Statelessness:** No background Dolt server is needed. The `bd` CLI is invoked with the `-C` flag (or `cmd.Dir`) to run queries directly against the local Dolt database files.

## Operational Rules

1. **Issue Tracking (`bd` / beads):**
   * **MANDATORY:** You must use `bd` for all task tracking. Do NOT use markdown TODO lists.
   * **REFER TO `AGENTS.md`:** See `AGENTS.md` for tactical, day-to-day workflow instructions regarding `bd` commands (e.g., claiming, closing, pushing to remote, and session completion rules).
   * When closing an epic or completing significant work, ensure all tracking is resolved and synced.

2. **Shell Commands & Interactivity:**
   * **NEVER** use interactive flags for shell commands. Commands like `cp`, `rm`, `mv` must be run with force flags (e.g., `rm -rf`, `cp -f`) to prevent the agent from hanging indefinitely on hidden prompts.
   * If a command is prone to blocking or pagination, pipe it or use appropriate flags (`--no-pager`).

3. **Git Workflow:**
   * Validate your changes with `make check` (Go) and `make build` (UI + binary) before committing.
   * Write descriptive, conventional commit messages.
   * Always run `git pull --rebase`, followed by `bd dolt push`, and finally `git push` to ensure remote tracking stays perfectly synchronized.

4. **Testing:**
   * Rely on the provided native and container validation scripts (`scripts/validate_native.sh`, `scripts/validate_local.sh`) to test the API locally before committing changes.
