# Beads Run API

A lightweight, stateless Cloud Run service that provides a read-only HTTP API wrapper around the `bd` (Beads) CLI.

This service supports dynamic, path-based access to multiple beads federated projects backed by a Google Cloud Storage (GCS) bucket.

## Features

- **Built-in UI Explorer:** A lightweight Lit + Web Awesome web application served at the root (`/`) for visually browsing project issue trees. It features an adjustable split-panel layout, dynamic project selection, auto-refresh polling, and rich, color-coded metadata badges.
- **Stateless & Serverless:** Designed to run on Google Cloud Run.
- **Dynamic Routing:** Supports multiple beads projects via `/api/projects/{project_id}/...` endpoints.
- **Lazy Initialization:** Workspaces are automatically initialized and pulled from GCS on the first request.
- **Read-Only Access:** Exposes `list` and `show` commands to retrieve issue tracking data in JSON format.

## Architecture

![Architecture](docs/architecture.webp)

See [docs/architecture.dot](docs/architecture.dot) for the source.

## Endpoints

- `GET /` - Serves the static Beads Explorer Web UI.
- `GET /api/projects` - List all projects found dynamically within the `BASE_GCS_URI` bucket.

Given a `project_id` that maps to a directory in your `BASE_GCS_URI`:

- `GET /api/projects/{project_id}/issues` - List open, in-progress, blocked, and deferred issues (hierarchical).
- `GET /api/projects/{project_id}/issues/all` - List all issues, including closed (hierarchical).
- `GET /api/projects/{project_id}/issues/{issue_id}` - Get details for a specific issue.
- `POST /api/projects/{project_id}/sync` - Force push local changes (if any) to the remote GCS bucket. Note: The service pulls latest changes automatically on requests.

## Setup & Deployment

### Prerequisites

- Go 1.23+
- A Google Cloud Project
- A GCS bucket to store your beads federation data (e.g., `gs://my-bucket/beads-remotes`)

### Local Development

1. Run the local build:
   ```bash
   make build
   ```
2. Start the server (ensure you have `BASE_GCS_URI` set, though it will warn and skip if not):
   ```bash
   BASE_GCS_URI="gs://my-bucket/beads-remotes" make run
   ```

### Deployment to Cloud Run

Use the provided deployment script:

```bash
export PROJECT_ID="my-gcp-project"
export BASE_GCS_URI="gs://my-bucket/beads-remotes"
./scripts/deploy.sh
```

## Testing

### Local Validation
For local validation using Apple's `container` CLI, see [docs/manual-testing.md](docs/manual-testing.md).

### Cloud Run (Deployed) Validation
Because the deployed service uses Identity-Aware Proxy (IAP) / IAM authentication (`--no-allow-unauthenticated`), you must pass an **Identity Token** (not an Access Token) to authenticate.

```bash
# Get the URL of your deployed service
export SERVICE_URL=$(gcloud run services describe beads-run-api --region us-central1 --format='value(status.url)')

# Call the endpoint using your Identity Token
curl -s -H "Authorization: Bearer $(gcloud auth print-identity-token)" "${SERVICE_URL}/projects" | jq .
```
