#!/bin/bash
# Deploy Beads Run to Cloud Run
#
# Usage:
#   ./scripts/deploy.sh
#
# Optional Environment Variable Overrides:
#   PROJECT_ID        Google Cloud Project ID (default: reads from .env or gcloud)
#   REGION            Google Cloud Region (default: 'us-central1')
#   BASE_GCS_URI      GCS Bucket for beads federation (default: reads from .env)
#   USE_IAP           "true" or "false" to force IAP enablement (default: "true")
#   IAP_GROUP         The Google Group email to grant IAP access to (default: aaie-preview@google.com)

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

BASE_GCS_URI=${BASE_GCS_URI:-"gs://genai-blackbelt-fishfooding-ghchinoy-beads"}
export USE_IAP=${USE_IAP:-"true"}
export IAP_GROUP=${IAP_GROUP:-"aaie-preview@google.com"}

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
    --set-env-vars="BASE_GCS_URI=${BASE_GCS_URI}" \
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
