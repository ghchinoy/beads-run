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
* **Shared Managed Dolt Server (`DOLT_MODE=server`, default):** `beads-api` starts a single managed loopback `dolt sql-server` (`doltserver.go`, using container Dolt `v2.8.0`) serving `$WORKSPACE_DIR/.dolt-server` and initializes workspaces with `bd init --server --external --database <db> --remote <uri>`. This allows `bd v1.3.4` to read both Dolt 1.x and Dolt 2.x remotes without hitting `embeddeddolt`'s `Error 1105: table has unknown fields` format mismatch. Set `DOLT_MODE=embedded` for legacy in-process `embeddeddolt` mode (requires `CGO_ENABLED=1 -tags gms_pure_go`) or `DOLT_SERVER_HOST` / `DOLT_SERVER_PORT` to connect to an externally managed `dolt sql-server`.
* **Schema Migrations on `bd` Upgrades:** `bd` ≥ 1.3.1 refuses to auto-apply pending schema migrations on remote-backed databases (`bd init --remote` exits `1`). Whenever `BD_VERSION` is bumped in the `Dockerfile` to a release with new SQL migrations (note: `v1.3.1`–`v1.3.4` share schema `0066` with zero new migrations), each federated project in `BASE_GCS_URI` must be migrated once by a designated migrator (`bd migrate schema --force && bd migrate --force && bd dolt push --no-adopt`) before the service can clone and serve it.

## Operational Rules

1. **Issue Tracking (`bd` / beads):**
   * **MANDATORY:** You must use `bd` for all task tracking. Do NOT use markdown TODO lists.
   * **REFER TO `AGENTS.md`:** See `AGENTS.md` for tactical, day-to-day workflow instructions regarding `bd` commands (e.g., claiming, closing, pushing to remote, and session completion rules).
   * When closing an epic or completing significant work, ensure all tracking is resolved, exported (`bd export -o .beads/issues.jsonl`), and synced.

2. **Shell Commands & Interactivity:**
   * **NEVER** use interactive flags for shell commands. Commands like `cp`, `rm`, `mv` must be run with force flags (e.g., `rm -rf`, `cp -f`) to prevent the agent from hanging indefinitely on hidden prompts.
   * Always pass `--yes` to `bd doctor --fix` (`bd doctor --fix --yes`).
   * If a command is prone to blocking or pagination, pipe it or use appropriate flags (`--no-pager`).

3. **Git & Dolt Workflow:**
   * Validate your changes with `make check` (Go) and `make build` (UI + binary) before committing.
   * Write descriptive, conventional commit messages.
   * Always run `git pull --rebase`, followed by `bd sync` (preferred over raw `bd dolt push`, as it pulls remote changes pushed by the API's `/sync` endpoint, recomputes blocked flags, and pushes), and finally `git push` to ensure remote tracking stays perfectly synchronized.

4. **Testing:**
   * Rely on the provided native and container validation scripts (`scripts/validate_native.sh`, `scripts/validate_local.sh`) to test the API locally before committing changes.
   * Note: If `validate_native.sh` exercises `POST /api/projects/beads-run/sync` from its temporary clone, pulling that commit back into the main checkout via `bd sync` may cause `bd doctor` to flag `Repo Fingerprint` or `Clone-Local FKs`. Repair with: `bd migrate --update-repo-id --yes && bd doctor --fix --yes && bd vc commit -m "update repo_id metadata" && bd dolt push --no-adopt`.
