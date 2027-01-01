# Beads Run

[![CI](https://github.com/ghchinoy/beads-run/actions/workflows/ci.yml/badge.svg)](https://github.com/ghchinoy/beads-run/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/ghchinoy/beads-run)](https://github.com/ghchinoy/beads-run/releases)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

A lightweight, stateless Cloud Run service that serves a web UI (`Beads Explorer`)
and an HTTP / MCP API over [beads](https://github.com/steveyegge/beads) (`bd`) issue
trackers across two sources:

1. **GCS Federated Projects**: Dolt remotes under `$BASE_GCS_URI/<project_id>`,
   discovered dynamically from the bucket, lazily cloned with `bd init --remote`,
   and queried with `bd` (including Dolt `AS OF` commit history replay).
2. **GitHub `.beads/issues.jsonl` Repositories**: Configured via `GITHUB_REPOS`
   ("Watched GitHub Repos") or opened on demand (`gh:<owner>:<repo>[:<ref>]` or
   `/?github=owner/repo`) and parsed purely in Go memory without invoking `bd`.

**New project?** See **[docs/onboarding.md](docs/onboarding.md)** to federate a
beads project to the bucket, or **[docs/architecture.md](docs/architecture.md)**
for how GCS discovery, GitHub ingestion, and private repo authentication work.

## Contents

- [Quick Start](#quick-start)
- [Features](#features)
- [Architecture](#architecture)
- [API](#api)
- [Configuration](#configuration)
- [Development](#development)
- [Deployment to Cloud Run (with Native IAP)](#deployment-to-cloud-run-with-native-iap)
- [Testing](#testing)
- [Releases](#releases)
- [Related Projects](#related-projects)
- [Contributing](#contributing)
- [License](#license)

## Quick Start

Pull the multi-arch container image (`linux/amd64`, `linux/arm64` for Cloud Run & Apple Silicon) from GitHub Container Registry, download a prebuilt archive from [GitHub Releases](https://github.com/ghchinoy/beads-run/releases), or build from source:

```bash
git clone https://github.com/ghchinoy/beads-run.git
cd beads-run
make build
```

Run locally against a GCS bucket (using your Application Default Credentials) and open `http://localhost:8080`:

```bash
BASE_GCS_URI="gs://my-bucket/beads" ./bin/beads-api
```

## Features

- **Beads Explorer UI** (Lit 3 + Lustrous `@ghchinoy/lustrous-lit`) at `/`. A
  responsive detail side panel shows the selected issue's dependencies and
  dependents. It has five views:
  - **Tree**: parent/child hierarchy, color-coded by priority with animated
    disclosure chevrons. Expanded nodes stay expanded across auto-refreshes.
  - **Graph**: dependency graph built with Cytoscape.js and an ELK layered
    layout, plus an interactive **Dolt commit time-scrubber** (`1x` / `2x` / `4x`
    playback) for federated projects. Epics are drawn as boxes around their
    children; *blocks* edges point in execution order, *relates-to* edges are
    dashed, and nodes are colored by status.
  - **Board**: Kanban columns by status.
  - **Dispatch**: execution-surface classification (`surface:*`), readiness filtering,
    and role × surface matrix.
  - **Timeline**: epic progress bars, daily created/closed throughput, and a
    created → started → closed Gantt chart.
- **GitHub `.beads/issues.jsonl` & Private Repo Support**: open any public or
  private GitHub repository with a `.beads/issues.jsonl` export. Private ad-hoc
  repos support per-repo/org Personal Access Tokens (`X-GitHub-Token`) stored in
  `sessionStorage` (or optionally remembered in `localStorage`) with SHA-256
  isolated server cache keys.
- **Shareable URLs**: the project, view, filter, and selected issue are kept
  in the query string, e.g. `/?project=my-proj&view=graph&issue=my-proj-abc`
  or `/?github=owner/repo`.
- **Lazy, cached workspaces & schema-drift recovery**: each federated project is
  cloned on first request and checks the remote GCS `manifest` generation before
  pulling (at most once per `PULL_INTERVAL`). `bd` calls for one project run one
  at a time; different projects run in parallel. If an unmigrated remote triggers
  a Dolt `local changes would be stomped by merge` error, the server recovers via
  a clean staging re-clone and emits `X-Beads-Schema-Drift: true` so the UI shows
  a dismissible migration banner.
- **Auto-refresh cadences**: defaults to 1 minute (`60s`), with selectable
  intervals (`5s`, `10s`, `30s`, `1m`, `2m`, `5m`, `10m`, or `Off`).
- **Mostly read-only**: the only write is `POST /sync`, which runs `bd sync` for
  federated projects or forces a fresh `.beads/issues.jsonl` fetch for GitHub
  projects.

## Architecture

![Architecture](docs/architecture-light.webp)

Source: [docs/architecture.dot](docs/architecture.dot). Full design notes:
[docs/architecture.md](docs/architecture.md).

| File | Responsibility |
|---|---|
| `main.go` | Configuration, startup, graceful shutdown |
| `server.go` | Routes, input validation, Dolt `AS OF` time-travel, error mapping |
| `workspace.go` | Lazy clone + throttled pull, per-project locking |
| `bd.go` | `bd` subprocess runner (timeouts, captured stderr), JSON types |
| `gcs.go` | `gs://` parsing, dynamic bucket prefix listing and cache |
| `github.go` | GitHub `.beads/issues.jsonl` fetcher, in-memory parser, auth & LRU cache |
| `graph.go` | `bd` issues → Cytoscape elements |
| `mcp.go` | Dual-transport MCP server (`POST`/`GET`/`DELETE /mcp`, `beads://` resources, `mcpkit`) |
| `ui/` | Explorer web app (`ui/src/beads-*.ts`, Lit 3 + `@ghchinoy/lustrous-lit`) |

## API

Project IDs are either federated bucket IDs (`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
or GitHub project IDs (`gh:<owner>:<repo>[:<ref>]`). An invalid ID returns `400`;
an unknown project or missing `.beads/issues.jsonl` returns `404` (`401` if GitHub
rejects a token). Error responses look like `{"error": "..."}`, and server-side
details are only logged. `bd` responses use `bd`'s envelope:
`{"data": ..., "schema_version": 1}`.

For private ad-hoc GitHub repositories, pass a GitHub Personal Access Token via
the `X-GitHub-Token` request header.

| Method & path | Description |
|---|---|
| `GET /` | Beads Explorer UI |
| `GET /healthz` | Liveness check (`{"status":"ok","version":"..."}`, local/internal) |
| `GET /api/info` | Cloud Run-safe service discovery (`version`, `bd_version`, `dolt_version`, `base_gcs_uri`, `onboarding_command`, `capabilities`) |
| `GET /api/summary` | Single-call portfolio rollup (`open`, `ready`, `in_progress`, `blocked`, `cached`, `schema_drift`) across federated & watched projects |
| `GET /api/projects` | `{"projects": [...], "github_projects": [...]}` from `BASE_GCS_URI` and `GITHUB_REPOS` |
| `GET /api/projects/{id}/issues` | Open, in-progress, blocked, and deferred issues (`bd list`, no row limit) |
| `GET /api/projects/{id}/issues/all` | All issues, including closed |
| `GET /api/projects/{id}/ready[?surface=&assignee=&limit=]` | Unblocked open issues ready for work, classified by `surface:*` label and sorted by `(priority, id)` |
| `GET /api/projects/{id}/issues/{issue_id}` | One issue with its dependencies and dependents (`bd show`); `404` if not found |
| `GET /api/projects/{id}/graph[?all=true&as_of=<hash>]` | Cytoscape elements: `{"nodes": [...], "edges": [...]}` (supports Dolt `AS OF` commit hash) |
| `GET /api/projects/{id}/timeline` | Dolt commit history (`{"commits": [...], "total_commits": N, "flattened": bool}`) |
| `GET /api/projects/{id}/epics` | Epic completion (`bd epic status`) |
| `GET /api/projects/{id}/status` | Summary counts (`bd status`) |
| `POST /api/projects/{id}/sync` | Runs `bd sync` (federated) or refreshes `.beads/issues.jsonl` cache (GitHub) |
| `POST`/`GET` `/mcp` | Dual-transport Streamable HTTP (SSE-framed) & legacy SSE MCP endpoint via `mcpkit` — 6 annotated tools (`beads_info`, `beads_list_projects`, `beads_list_issues`, `beads_show_issue`, `beads_project_status`, `beads_sync_project`) with typed `structuredContent` and read-only `beads://` resources (`beads://info`, `beads://projects`, `beads://projects/{project_id}/issues`) |

## Configuration

| Variable | Default | Description |
|---|---|---|
| `BASE_GCS_URI` | *(required)* | `gs://bucket[/prefix]` holding one Dolt remote per project |
| `GITHUB_REPOS` | *(optional)* | Comma-separated watched GitHub repos (`owner/repo` or `owner/repo@ref`) |
| `GITHUB_TOKEN` | *(optional)* | GitHub PAT used strictly for repositories listed in `GITHUB_REPOS` |
| `PORT` | `8080` | Listen port |
| `WORKSPACE_DIR` | `/tmp/beads-workspaces` | Where federated projects are cloned |
| `UI_DIR` | `ui/dist` | Built UI assets |
| `PULL_INTERVAL` | `30s` | Minimum time between pulls/fetches per project |
| `BD_TIMEOUT` | `2m` | Deadline for each `bd` invocation |
| `PROJECT_CACHE_TTL` | `1m` | How long the bucket listing is cached |

The server exits at startup if `BASE_GCS_URI` is unset or no Google
credentials are available.

## Development

Prerequisites: Go 1.27+, Node 24+, `bd` ≥ 1.5.1 and `dolt` ≥ 2.6.0 on `PATH`, and
Application Default Credentials (`gcloud auth application-default login`).

```bash
make build                                    # UI + Go binary
BASE_GCS_URI=gs://my-bucket/beads make run    # http://localhost:8080
BASE_GCS_URI=gs://my-bucket/beads make run PORT=8081  # custom port (or ./bin/beads-api -port 8081)
make check                                    # gofmt, vet, golangci-lint, tests
cd ui && npm run dev                          # UI hot reload, proxies /api to :8080
```

All UI fonts (`Google Sans Flex`, `Google Sans Code`) and icons are bundled
hermetically via `@ghchinoy/lustrous-lit` (`ui/vendor/ghchinoy-lustrous-lit-0.2.0.tgz`)
with no external CDN dependencies.

## Deployment to Cloud Run (with Native IAP)

Copy `.env.example` to `.env` (gitignored) and configure your project, bucket,
and IAP principals, or export the variables directly:

```bash
cp .env.example .env
# Edit .env with your PROJECT_ID, BASE_GCS_URI, IAP_MEMBERS, and optional CREATE_CALLER_SA
./scripts/deploy.sh
```

What `scripts/deploy.sh` automates:

- **Runtime service account:** creates `beads-run-api-sa@<PROJECT_ID>.iam.gserviceaccount.com`
  and grants it `roles/storage.objectAdmin` on the GCS bucket (plus
  `roles/secretmanager.secretAccessor` if `GITHUB_TOKEN_SECRET` is set).
- **Optional caller service account:** set `CREATE_CALLER_SA="true"` to also create
  `beads-run-api-caller@<PROJECT_ID>.iam.gserviceaccount.com`, grant it IAP access,
  and grant `roles/iam.serviceAccountTokenCreator` to each `user:` principal in
  `IAP_MEMBERS` (and optional `DEPLOY_USER`) so local tools can mint short-lived
  OIDC tokens via impersonation without static keys.
- **Cloud Run native IAP (`USE_IAP="true"`):** enables `iap.googleapis.com`, deploys
  with `--no-allow-unauthenticated --iap`, grants `roles/run.invoker` to the IAP
  service agent (`service-<PROJECT_NUMBER>@gcp-sa-iap.iam.gserviceaccount.com`),
  and binds `roles/iap.httpsResourceAccessor` for every comma-separated principal
  in `IAP_MEMBERS` (supports `user:`, `serviceAccount:`, and `group:`; legacy
  `IAP_GROUP` is also still supported).
- **Fast re-deploys:** pass `SKIP_BUILD=true ./scripts/deploy.sh` to update Cloud
  Run configuration or IAM/IAP bindings without rebuilding the container image.

### Non-Organization Projects: Custom OAuth Client for Cloud Run IAP

If your GCP project is **outside a Google Cloud Organization**, IAP cannot
auto-provision an organization-managed OAuth client and browser requests will
fail with `Empty Google Account OAuth client ID(s)/secret(s)` (`HTTP 502`) until
you attach a custom OAuth 2.0 Web Client once:

1. **Create an OAuth 2.0 Web Client** in **APIs & Services → Credentials**
   (`+ Create Credentials → OAuth client ID → Web application`), download the
   client JSON, and add this **Authorized redirect URI** on the client:
   ```text
   https://iap.googleapis.com/v1/oauth/clientIds/<YOUR_CLIENT_ID>:handleRedirect
   ```
2. **Allow your account on the OAuth Consent Screen:** in **Google Auth Platform →
   Audience**, if the app is in **Testing** mode (default for External/personal
   projects), add your email under **Test users**.
3. **Attach the OAuth Client to the Cloud Run IAP resource:**
   ```bash
   cat <<'EOF' > /tmp/iap-settings.yaml
   accessSettings:
     oauthSettings:
       clientId: '<YOUR_CLIENT_ID>.apps.googleusercontent.com'
       clientSecret: '<YOUR_CLIENT_SECRET>'
   EOF
   gcloud iap settings set /tmp/iap-settings.yaml \
     --resource-type=cloud-run \
     --region=us-central1 \
     --service=beads-run-api \
     --project="<PROJECT_ID>"
   rm -f /tmp/iap-settings.yaml
   ```
   Wait ~30–60 seconds for propagation, then open the Cloud Run URL in a browser
   to verify it redirects (`HTTP 302`) to Google Sign-In.

The `Dockerfile` pins Node, Go, Debian (`DEBIAN_VERSION`), bd (`BD_VERSION`),
and Dolt (`DOLT_VERSION`) as build arguments. The Debian slim runtime installs
the official prebuilt `bd` Linux release tarball (verified against
`checksums.txt`, built upstream with CGO and `gms_pure_go` for no ICU
dependency) alongside `dolt` for the managed local `dolt sql-server`, avoiding
slow source compilation of `bd` during container builds.

## Testing

- Unit tests: `make test`
- Native end-to-end: [docs/native-testing.md](docs/native-testing.md) (`scripts/validate_native.sh`)
- Container end-to-end with Apple `container`: [docs/manual-testing.md](docs/manual-testing.md) (`scripts/validate_local.sh`)

The deployed service requires IAM/IAP authentication (`--no-allow-unauthenticated --iap`),
so pass an **audience-scoped OIDC identity token** via the caller service account
(use your **IAP OAuth Client ID** as `--audiences` for custom OAuth IAP on
non-Organization projects, or `${SERVICE_URL}` for direct Cloud Run IAM):

```bash
export SERVICE_URL=$(gcloud run services describe beads-run-api --region us-central1 --format='value(status.url)')
export CALLER_SA="beads-run-api-caller@${PROJECT_ID}.iam.gserviceaccount.com"
TOKEN=$(gcloud auth print-identity-token \
  --impersonate-service-account="${CALLER_SA}" \
  --audiences="${IAP_CLIENT_ID_OR_SERVICE_URL}")
curl -s -H "Authorization: Bearer ${TOKEN}" "${SERVICE_URL}/api/info" | jq .
```

## Releases

Versioning and releases are automated via `release-please`
([.github/workflows/release-please.yml](.github/workflows/release-please.yml)) and
GoReleaser v2 ([.goreleaser.yaml](.goreleaser.yaml)):

- Conventional commits on `main` maintain `CHANGELOG.md`, bump
  `.release-please-manifest.json` and `ui/package.json` in lockstep, and open a
  Release PR.
- Merging the Release PR creates the `vX.Y.Z` tag & GitHub Release and triggers:
  - **GoReleaser** to publish cross-platform `beads-api` binaries bundled with
    `ui/dist/` and `checksums.txt`, and append the pinned `bd` and `dolt`
    versions to the GitHub Release notes.
  - **Docker Buildx** to publish multi-arch (`linux/amd64`, `linux/arm64`)
    container images to `ghcr.io/ghchinoy/beads-run:latest` and `:X.Y.Z` with
    OCI image labels (`io.beads-run.bd-version`, `io.beads-run.dolt-version`).
- Check the built binary and runtime versions anytime with
  `./bin/beads-api -version` or `GET /api/info`.

## Related Projects

- **[watcher](https://github.com/ghchinoy/watcher)** — Native macOS desktop
  sister app for local `.beads/` workspaces with full issue CRUD, live
  `bd events` streaming, and local AI-agent workflows.

## Contributing

`beads-run` follows an **Issues-Only** contribution policy and does not accept unsolicited external pull requests. Please open an [Issue](../../issues/new/choose) for bug reports or feature requests, or fork freely under the Apache-2.0 license. See [CONTRIBUTING.md](CONTRIBUTING.md) for details.

## License

[Apache-2.0](LICENSE).
