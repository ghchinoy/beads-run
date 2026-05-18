#!/bin/bash
# Deploy Beads Run to Cloud Run
#
# Usage:
#   ./scripts/deploy.sh
#
# Optional Environment Variable Overrides:
#   PROJECT_ID        Google Cloud Project ID (default: reads from .env or gcloud)
#   REGION            Google Cloud Region (default: 'us-central1')
#   FEDERATION_REMOTE GCS Bucket for beads federation (default: reads from .env)

set -e

# Always run from the project root
cd "$(dirname "$0")/.."

# Source .env file if it exists for deployment defaults
if [ -f .env ]; then
  export $(grep -v '^#' .env | xargs)
fi

PROJECT_ID=${PROJECT_ID:-$GOOGLE_CLOUD_PROJECT}
if [ -z "$PROJECT_ID" ]; then
    echo "PROJECT_ID or GOOGLE_CLOUD_PROJECT env var is not set. Falling back to gcloud config..."
    PROJECT_ID=$(gcloud config get-value project)
fi

REGION=${REGION:-"us-central1"}
SERVICE_NAME="beads-run-api"
APP_IMAGE="gcr.io/${PROJECT_ID}/beads-run:latest"
SERVICE_ACCOUNT="${SERVICE_NAME}-sa@${PROJECT_ID}.iam.gserviceaccount.com"

FEDERATION_REMOTE=${FEDERATION_REMOTE:-"gs://genai-blackbelt-fishfooding-ghchinoy-beads/abra-go-backup"}

echo "====================================================="
echo " Deploying ${SERVICE_NAME} to Cloud Run in ${REGION}"
echo " Project: ${PROJECT_ID}"
echo " Remote: ${FEDERATION_REMOTE}"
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

echo "Granting roles..."
# Uploading/pulling media requires storage admin/objectAdmin
gcloud projects add-iam-policy-binding "${PROJECT_ID}" \
    --member="serviceAccount:${SERVICE_ACCOUNT}" \
    --role="roles/storage.admin" \
    --condition=None --quiet >/dev/null

echo "Granting Service Account User role (to self for OIDC)..."
gcloud iam service-accounts add-iam-policy-binding "${SERVICE_ACCOUNT}" \
    --member="serviceAccount:${SERVICE_ACCOUNT}" \
    --role="roles/iam.serviceAccountUser" \
    --condition=None --quiet >/dev/null

echo "3. Deploying to Cloud Run..."
gcloud run deploy "${SERVICE_NAME}" \
    --image="${APP_IMAGE}" \
    --region="${REGION}" \
    --project="${PROJECT_ID}" \
    --service-account="${SERVICE_ACCOUNT}" \
    --allow-unauthenticated \
    --port=8080 \
    --memory="1Gi" \
    --cpu="1" \
    --set-env-vars="FEDERATION_REMOTE=${FEDERATION_REMOTE}" \
    --quiet

NEW_SERVICE_URL=$(gcloud run services describe ${SERVICE_NAME} --project ${PROJECT_ID} --region ${REGION} --format='value(status.url)')

echo "Deployment completed successfully! Your app is live at: ${NEW_SERVICE_URL}"
