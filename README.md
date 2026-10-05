# Beads Run

A lightweight, stateless Cloud Run service that serves a web UI and an HTTP
API over [beads](https://github.com/steveyegge/beads) (`bd`) issue trackers
federated through a Google Cloud Storage bucket.

Each project is a Dolt remote at `$BASE_GCS_URI/<project_id>`. The service
discovers projects by listing the bucket, clones each one on first use with
`bd init --remote`, and answers requests by running `bd` against that local
copy.

**New project?** See **[docs/onboarding.md](docs/onboarding.md)** to federate a
beads project to the bucket so it shows up here.

## Features

- **Beads Explorer UI** (Lit + Web Awesome) at `/`. A shared detail pane
  shows the selected issue's dependencies and dependents. It has four views:
  - **Tree**: parent/child hierarchy, color-coded by priority. Expanded
    nodes stay expanded across auto-refreshes.
  - **Graph**: dependency graph built with Cytoscape.js and an ELK layered
    layout. Epics are drawn as boxes around their children; *blocks* edges
    point in execution order, *relates-to* edges are dashed, and nodes are
    colored by status.
  - **Board**: Kanban columns by status.
  - **Timeline**: epic progress bars, daily created/closed throughput, and a
    created → started → closed Gantt chart.
- **Shareable URLs**: the project, view, filter, and selected issue are kept
  in the query string, e.g. `/?project=my-proj&view=graph&issue=my-proj-abc`.
- **Lazy, cached workspaces**: each project is cloned on first request and
  pulled at most once per `PULL_INTERVAL`. bd calls for one project run one
  at a time; different projects run in parallel.
- **Mostly read-only**: the only write is `POST /sync`, which runs
  `bd sync`.

## Architecture

![Architecture](docs/architecture.webp)

Source: [docs/architecture.dot](docs/architecture.dot).

| File | Responsibility |
|---|---|
| `main.go` | Configuration, startup, graceful shutdown |
| `server.go` | Routes, input validation, error mapping |
| `workspace.go` | Lazy clone + throttled pull, per-project locking |
| `bd.go` | `bd` subprocess runner (timeouts, captured stderr), JSON types |
| `gcs.go` | `gs://` parsing, project listing and cache |
| `graph.go` | bd issues → Cytoscape elements |
| `ui/` | Explorer web app (`ui/src/beads-*.ts`) |

## API

Project and issue IDs must match `^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`. An ID
that doesn't match returns `400`; a project that isn't in the bucket returns
`404`. Error responses look like `{"error": "..."}`, and server-side details
are only logged. bd responses use bd's envelope: `{"data": ..., "schema_version": 1}`.

| Method & path | Description |
|---|---|
| `GET /` | Beads Explorer UI |
| `GET /healthz` | Liveness check |
| `GET /api/projects` | `{"projects": [...]}` discovered under `BASE_GCS_URI` |
| `GET /api/projects/{id}/issues` | Open, in-progress, blocked, and deferred issues (`bd list`, no row limit) |
| `GET /api/projects/{id}/issues/all` | All issues, including closed |
| `GET /api/projects/{id}/issues/{issue_id}` | One issue with its dependencies (`bd show`); `404` if not found |
| `GET /api/projects/{id}/graph[?all=true]` | Cytoscape elements: `{"nodes": [...], "edges": [...]}` |
| `GET /api/projects/{id}/epics` | Epic completion (`bd epic status`) |
| `GET /api/projects/{id}/status` | Summary counts (`bd status`) |
| `POST /api/projects/{id}/sync` | One `bd sync` cycle; `409` on merge conflict, `503` + `Retry-After` when busy |

## Configuration

| Variable | Default | Description |
|---|---|---|
| `BASE_GCS_URI` | *(required)* | `gs://bucket[/prefix]` holding one Dolt remote per project |
| `PORT` | `8080` | Listen port |
| `WORKSPACE_DIR` | `/tmp/beads-workspaces` | Where projects are cloned |
| `UI_DIR` | `ui/dist` | Built UI assets |
| `PULL_INTERVAL` | `30s` | Minimum time between pulls per project |
| `BD_TIMEOUT` | `2m` | Deadline for each `bd` invocation |
| `PROJECT_CACHE_TTL` | `1m` | How long the bucket listing is cached |

The server exits at startup if `BASE_GCS_URI` is unset or no Google
credentials are available.

## Development

Prerequisites: Go 1.26+, Node 22+, `bd` ≥ 1.3.1 and `dolt` on `PATH`, and
Application Default Credentials (`gcloud auth application-default login`).

```bash
make build                                    # UI + Go binary
BASE_GCS_URI=gs://my-bucket/beads make run    # http://localhost:8080
make check                                    # gofmt, vet, golangci-lint, tests
cd ui && npm run dev                          # UI hot reload, proxies /api to :8080
```

The Explorer's icons come from the Font Awesome CDN, so the browser needs
internet access.

## Deployment to Cloud Run

```bash
export PROJECT_ID="my-gcp-project"
export BASE_GCS_URI="gs://my-bucket/beads-remotes"
./scripts/deploy.sh
```

The `Dockerfile` pins Node, Go, Alpine, bd (`BD_VERSION`), and Dolt
(`DOLT_VERSION`) as build arguments. bd is built with CGO and the
`gms_pure_go` tag, so it has an embedded Dolt engine and no ICU dependency.

## Testing

- Unit tests: `make test`
- Native end-to-end: [docs/native-testing.md](docs/native-testing.md) (`scripts/validate_native.sh`)
- Container end-to-end with Apple `container`: [docs/manual-testing.md](docs/manual-testing.md) (`scripts/validate_local.sh`)

The deployed service requires IAM authentication (`--no-allow-unauthenticated`),
so pass an **identity token**:

```bash
export SERVICE_URL=$(gcloud run services describe beads-run-api --region us-central1 --format='value(status.url)')
curl -s -H "Authorization: Bearer $(gcloud auth print-identity-token)" "${SERVICE_URL}/api/projects" | jq .
```
