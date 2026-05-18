# Beads Run on Cloud Run

## Objective
To deploy a lightweight, stateless web API on Google Cloud Run that wraps the `bd` (Beads) CLI and synchronizes its underlying Dolt database with Google Cloud Storage (GCS) via Federation.

## Architecture
- **Stateless Cloud Run Service:** Handles web requests (e.g., `/issues`, `/sync`) using a Go binary (`main.go`).
- **Local Embedded State:** On container startup, `start.sh` initializes a local Beads workspace (`bd init --server`) in the container's ephemeral file system.
- **GCS Federation:** The startup script sets the `federation.remote` to a provided GCS bucket and runs `bd dolt pull` to fetch the current database state into the local container.
- **Dolt Server:** The container runs a background `bd dolt start` server to accept local queries from the `bd` CLI.
- **Go API Wrapper:** A lightweight Go HTTP server provides endpoints that shell out to the `bd` CLI to retrieve or sync data.

## Next Steps for Deployment

1. **Verify Binary Access:** The `Dockerfile` currently attempts to `go install` the `bd` binary from GitHub. If the Beads repository is private, you will need to adjust the Dockerfile to either use a GitHub token during the build, or copy a pre-built local `bd` binary into the container.
2. **Build the Container:**
   ```bash
   gcloud builds submit --tag gcr.io/YOUR_PROJECT_ID/beads-run
   ```
3. **Deploy to Cloud Run:**
   Deploy the container, ensuring you pass the `FEDERATION_REMOTE` environment variable so the container knows where to pull its state from on startup.
   ```bash
   gcloud run deploy beads-run-api \
     --image gcr.io/YOUR_PROJECT_ID/beads-run \
     --platform managed \
     --allow-unauthenticated \
     --set-env-vars="FEDERATION_REMOTE=gs://genai-blackbelt-fishfooding-ghchinoy-beads/abra-go-backup"
   ```
4. **IAM Permissions:** Ensure that the default compute service account (or the specific service account attached to the Cloud Run service) has the **Storage Object Admin** role on the target GCS bucket.

## Usage
- **List Issues:** `GET /issues` -> Returns JSON of the current local state.
- **Sync:** `GET /sync` -> Pulls latest changes from GCS and pushes any new local changes back to GCS.
