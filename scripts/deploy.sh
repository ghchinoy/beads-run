#!/bin/bash
# Deploy Beads Run to Cloud Run
#
# Usage:
#   ./scripts/deploy.sh
#
# Optional Environment Variable Overrides (or configure via .env):
#   PROJECT_ID           Google Cloud Project ID (default: reads from .env or gcloud)
#   REGION               Google Cloud Region (default: 'us-central1')
#   BASE_GCS_URI         GCS Bucket for beads federation (required; reads from .env or env)
#   USE_IAP              "true" or "false" to enable Identity-Aware Proxy (default: "true")
#   IAP_GROUP            Google Group email to grant IAP access to (required when USE_IAP=true)
#   MAX_INSTANCES        Maximum Cloud Run instances (default: 10)
#   GITHUB_REPOS         Optional comma-separated watched GitHub repos (e.g. owner/repo)
#   GITHUB_TOKEN_SECRET  Optional Secret Manager secret name mounted as GITHUB_TOKEN

set -euo pipefail

# Always run from the project root
cd "$(dirname "$0")/.."

# Source .env file if it exists for deployment defaults
if [ -f .env ]; then
    set -a
    # shellcheck disable=SC1091
    source .env
    set +a
fi

PROJECT_ID="${PROJECT_ID:-${GOOGLE_CLOUD_PROJECT:-}}"
if [ -z "$PROJECT_ID" ]; then
    PROJECT_ID="$(gcloud config get-value project 2>/dev/null || true)"
fi

export USE_IAP="${USE_IAP:-true}"
REGION="${REGION:-us-central1}"
MAX_INSTANCES="${MAX_INSTANCES:-10}"

missing_vars=()
if [ -z "${PROJECT_ID:-}" ]; then
    missing_vars+=("PROJECT_ID (or set via 'gcloud config set project <id>')")
fi
if [ -z "${BASE_GCS_URI:-}" ]; then
    missing_vars+=("BASE_GCS_URI (e.g. gs://my-beads-bucket)")
fi
if [ "${USE_IAP}" = "true" ] && [ -z "${IAP_GROUP:-}" ]; then
    missing_vars+=("IAP_GROUP (e.g. my-team@example.com, or set USE_IAP=false)")
fi

if [ "${#missing_vars[@]}" -gt 0 ]; then
    echo "Error: Missing required deployment configuration:" >&2
    for v in "${missing_vars[@]}"; do
        echo "  - ${v}" >&2
    done
    if [ ! -f .env ]; then
        echo "" >&2
        echo "Hint: No .env file was found in $(pwd)." >&2
        echo "      Copy .env.example to .env and fill in your values:" >&2
        echo "        cp .env.example .env" >&2
    else
        echo "" >&2
        echo "Hint: Add the missing variable(s) to .env or export them before running ./scripts/deploy.sh." >&2
    fi
    exit 1
fi

SERVICE_NAME="beads-run-api"
APP_IMAGE="gcr.io/${PROJECT_ID}/beads-run:latest"
SERVICE_ACCOUNT="${SERVICE_NAME}-sa@${PROJECT_ID}.iam.gserviceaccount.com"

echo "====================================================="
echo " Deploying ${SERVICE_NAME} to Cloud Run in ${REGION}"
echo " Project: ${PROJECT_ID}"
echo " Remote Base: ${BASE_GCS_URI}"
echo " Use IAP: ${USE_IAP}"
echo "====================================================="

echo "1. Building Application Image..."
gcloud builds submit --project "${PROJECT_ID}" --tag "${APP_IMAGE}" .

echo "2. Checking Service Account..."
if ! gcloud iam service-accounts describe "${SERVICE_ACCOUNT}" --project "${PROJECT_ID}" >/dev/null 2>&1; then
    echo "Creating Service Account: ${SERVICE_ACCOUNT}"
    gcloud iam service-accounts create "${SERVICE_NAME}-sa" \
        --display-name="Beads Run Service Account" \
        --project="${PROJECT_ID}"
    
    echo "Waiting for Service Account propagation..."
    for i in {1..12}; do
        if gcloud iam service-accounts describe "${SERVICE_ACCOUNT}" --project "${PROJECT_ID}" >/dev/null 2>&1; then
            echo "Service account is ready."
            break
        fi
        echo "Waiting 5s..."
        sleep 5
    done
fi

echo "Granting bucket roles..."
BUCKET_URI="gs://$(echo "${BASE_GCS_URI#gs://}" | cut -d/ -f1)"
gcloud storage buckets add-iam-policy-binding "${BUCKET_URI}" \
    --member="serviceAccount:${SERVICE_ACCOUNT}" \
    --role="roles/storage.objectAdmin" \
    --quiet >/dev/null

echo "Granting Service Account User role (to self for OIDC)..."
gcloud iam service-accounts add-iam-policy-binding "${SERVICE_ACCOUNT}" \
    --member="serviceAccount:${SERVICE_ACCOUNT}" \
    --role="roles/iam.serviceAccountUser" \
    --condition=None --quiet >/dev/null

if [ "${USE_IAP}" = "true" ]; then
    echo "Using IAP for service..."
    IAP_FLAGS="--no-allow-unauthenticated"
else
    echo "Deploying public service..."
    IAP_FLAGS="--allow-unauthenticated"
fi

# Use custom delimiter '^@^' so commas inside GITHUB_REPOS are preserved.
ENV_VARS="^@^BASE_GCS_URI=${BASE_GCS_URI}"
if [ -n "${GITHUB_REPOS:-}" ]; then
    ENV_VARS="${ENV_VARS}@GITHUB_REPOS=${GITHUB_REPOS}"
fi

SECRET_FLAGS=()
if [ -n "${GITHUB_TOKEN_SECRET:-}" ]; then
    echo "Granting Secret Manager access for ${GITHUB_TOKEN_SECRET}..."
    gcloud secrets add-iam-policy-binding "${GITHUB_TOKEN_SECRET}" \
        --project="${PROJECT_ID}" \
        --member="serviceAccount:${SERVICE_ACCOUNT}" \
        --role="roles/secretmanager.secretAccessor" \
        --quiet >/dev/null
    SECRET_FLAGS=(--set-secrets="GITHUB_TOKEN=${GITHUB_TOKEN_SECRET}:latest")
fi

echo "3. Deploying to Cloud Run..."
gcloud run deploy "${SERVICE_NAME}" \
    --image="${APP_IMAGE}" \
    --region="${REGION}" \
    --project="${PROJECT_ID}" \
    --service-account="${SERVICE_ACCOUNT}" \
    ${IAP_FLAGS} \
    --port=8080 \
    --memory="1Gi" \
    --cpu="1" \
    --max-instances="${MAX_INSTANCES}" \
    --set-env-vars="${ENV_VARS}" \
    "${SECRET_FLAGS[@]}" \
    --quiet

NEW_SERVICE_URL=$(gcloud run services describe ${SERVICE_NAME} --project ${PROJECT_ID} --region ${REGION} --format='value(status.url)')

if [ "${USE_IAP}" = "true" ]; then
    echo "🔐 Configuring IAP Access for ${IAP_GROUP}..."
    gcloud iap web add-iam-policy-binding \
        --member="group:${IAP_GROUP}" \
        --role="roles/iap.httpsResourceAccessor" \
        --resource-type="cloud-run" \
        --region="${REGION}" \
        --service="${SERVICE_NAME}" \
        --project="${PROJECT_ID}" \
        --condition=None \
        --quiet
fi

echo "Deployment completed successfully! Your app is live at: ${NEW_SERVICE_URL}"
