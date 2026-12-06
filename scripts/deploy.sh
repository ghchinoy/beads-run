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
#   IAP_MEMBERS          Comma-separated IAM principals for IAP access, e.g.
#                        "user:you@example.com,serviceAccount:sa@proj.iam.gserviceaccount.com"
#   IAP_GROUP            Legacy shorthand for a single Google Group (mapped to group:<email>)
#   CREATE_CALLER_SA     "true" or "false" to create a dedicated caller SA and grant it IAP access
#   DEPLOY_USER          Optional user email granted roles/iam.serviceAccountTokenCreator on caller SA
#   MAX_INSTANCES        Maximum Cloud Run instances (default: 10)
#   MEMORY               Cloud Run container memory limit (default: "1Gi")
#   CPU                  Cloud Run container vCPU limit (default: "1")
#   RELEASE_TAG          Prebuilt GHCR release tag (e.g. "0.3.0", "v0.3.0", or "latest"); skips build
#   GHCR_IMAGE           GHCR image path without registry/tag (default: "ghchinoy/beads-run")
#   GHCR_AR_REPO         Optional Artifact Registry remote repo name in REGION proxying https://ghcr.io
#   APP_IMAGE            Optional full container image URI override; skips Cloud Build
#   SKIP_BUILD           "true" or "false" to skip Cloud Build (default: "false")
#   SKIP_IAM             "true" or "false" to skip idempotent SA/IAM/API-enable calls (default: "false")
#   BUILD_MACHINE_TYPE   Cloud Build worker machine type (default: "e2-highcpu-8")
#   BUILD_WORKER_RELEASE Cloud Build worker release channel (default: "regular")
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
MEMORY="${MEMORY:-1Gi}"
CPU="${CPU:-1}"
CREATE_CALLER_SA="${CREATE_CALLER_SA:-false}"
SKIP_BUILD="${SKIP_BUILD:-false}"
SKIP_IAM="${SKIP_IAM:-false}"
BUILD_MACHINE_TYPE="${BUILD_MACHINE_TYPE:-e2-highcpu-8}"
BUILD_WORKER_RELEASE="${BUILD_WORKER_RELEASE:-regular}"
RELEASE_TAG="${RELEASE_TAG:-}"
GHCR_IMAGE="${GHCR_IMAGE:-ghchinoy/beads-run}"
GHCR_AR_REPO="${GHCR_AR_REPO:-}"
APP_IMAGE="${APP_IMAGE:-}"

missing_vars=()
if [ -z "${PROJECT_ID:-}" ]; then
    missing_vars+=("PROJECT_ID (or set via 'gcloud config set project <id>')")
fi
if [ -z "${BASE_GCS_URI:-}" ]; then
    missing_vars+=("BASE_GCS_URI (e.g. gs://my-beads-bucket)")
fi
if [ "${USE_IAP}" = "true" ] && [ -z "${IAP_MEMBERS:-}" ] && [ -z "${IAP_GROUP:-}" ] && [ "${CREATE_CALLER_SA}" != "true" ]; then
    missing_vars+=("IAP_MEMBERS (e.g. user:you@example.com) or IAP_GROUP or CREATE_CALLER_SA=true (or set USE_IAP=false)")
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
if [ -n "${APP_IMAGE}" ]; then
    SKIP_BUILD="true"
elif [ -n "${RELEASE_TAG}" ]; then
    NORMALIZED_TAG="${RELEASE_TAG#v}"
    if [ -z "${NORMALIZED_TAG}" ]; then
        echo "Error: RELEASE_TAG '${RELEASE_TAG}' resolved to an empty tag." >&2
        exit 1
    fi
    if [ "${NORMALIZED_TAG}" = "latest" ]; then
        echo "Warning: Cloud Run caches mutable GHCR tags for up to 1 hour; prefer an explicit version tag (e.g. RELEASE_TAG=0.3.0)." >&2
    fi
    if [ -n "${GHCR_AR_REPO}" ]; then
        APP_IMAGE="${REGION}-docker.pkg.dev/${PROJECT_ID}/${GHCR_AR_REPO}/${GHCR_IMAGE}:${NORMALIZED_TAG}"
    else
        APP_IMAGE="ghcr.io/${GHCR_IMAGE}:${NORMALIZED_TAG}"
    fi
    SKIP_BUILD="true"
else
    APP_IMAGE="gcr.io/${PROJECT_ID}/beads-run:latest"
fi
SERVICE_ACCOUNT="${SERVICE_NAME}-sa@${PROJECT_ID}.iam.gserviceaccount.com"
CALLER_SA_NAME="${SERVICE_NAME}-caller"
CALLER_SERVICE_ACCOUNT="${CALLER_SA_NAME}@${PROJECT_ID}.iam.gserviceaccount.com"

ensure_service_account() {
    local sa_name="$1"
    local sa_email="$2"
    local display_name="$3"
    if ! gcloud iam service-accounts describe "${sa_email}" --project "${PROJECT_ID}" >/dev/null 2>&1; then
        echo "Creating Service Account: ${sa_email}"
        gcloud iam service-accounts create "${sa_name}" \
            --display-name="${display_name}" \
            --project="${PROJECT_ID}"

        echo "Waiting for Service Account propagation..."
        for _ in {1..12}; do
            if gcloud iam service-accounts describe "${sa_email}" --project "${PROJECT_ID}" >/dev/null 2>&1; then
                echo "Service account is ready."
                break
            fi
            echo "Waiting 5s..."
            sleep 5
        done
    fi
}

# Assemble normalized list of IAP IAM members.
IAP_MEMBER_LIST=()
if [ -n "${IAP_MEMBERS:-}" ]; then
    IFS=',' read -r -a raw_members <<< "${IAP_MEMBERS}"
    for m in "${raw_members[@]}"; do
        m="$(echo "${m}" | xargs)"
        if [ -n "${m}" ]; then
            IAP_MEMBER_LIST+=("${m}")
        fi
    done
fi
if [ -n "${IAP_GROUP:-}" ]; then
    IAP_MEMBER_LIST+=("group:${IAP_GROUP}")
fi
if [ "${CREATE_CALLER_SA}" = "true" ]; then
    IAP_MEMBER_LIST+=("serviceAccount:${CALLER_SERVICE_ACCOUNT}")
fi

echo "====================================================="
echo " Deploying ${SERVICE_NAME} to Cloud Run in ${REGION}"
echo " Project: ${PROJECT_ID}"
echo " Image: ${APP_IMAGE}"
echo " Remote Base: ${BASE_GCS_URI}"
echo " Use IAP: ${USE_IAP}"
if [ "${USE_IAP}" = "true" ]; then
    echo " IAP Members: ${IAP_MEMBER_LIST[*]}"
fi
if [ "${SKIP_IAM}" = "true" ]; then
    echo " Skip IAM: true"
fi
echo "====================================================="

if [ "${SKIP_BUILD}" = "true" ]; then
    echo "1. Skipping image build; using ${APP_IMAGE}..."
else
    echo "1. Building Application Image (${BUILD_MACHINE_TYPE}, worker=${BUILD_WORKER_RELEASE})..."
    gcloud builds submit \
        --project "${PROJECT_ID}" \
        --machine-type="${BUILD_MACHINE_TYPE}" \
        --worker-release="${BUILD_WORKER_RELEASE}" \
        --tag "${APP_IMAGE}" \
        .
fi

if [ "${SKIP_IAM}" = "true" ]; then
    echo "2. Skipping IAM and service account checks (SKIP_IAM=true)..."
else
    echo "2. Checking Runtime Service Account..."
    ensure_service_account "${SERVICE_NAME}-sa" "${SERVICE_ACCOUNT}" "Beads Run Service Account"

    if [ "${CREATE_CALLER_SA}" = "true" ]; then
        echo "Checking Caller Service Account..."
        ensure_service_account "${CALLER_SA_NAME}" "${CALLER_SERVICE_ACCOUNT}" "Beads Run Caller Service Account"

        # Allow individual IAP users (and optional DEPLOY_USER) to mint short-lived
        # OIDC identity tokens via impersonation without static JSON keys.
        TOKEN_CREATORS=()
        for member in "${IAP_MEMBER_LIST[@]}"; do
            if [[ "${member}" == user:* ]]; then
                TOKEN_CREATORS+=("${member}")
            fi
        done
        if [ -n "${DEPLOY_USER:-}" ]; then
            TOKEN_CREATORS+=("user:${DEPLOY_USER}")
        fi
        for creator in ${TOKEN_CREATORS[@]+"${TOKEN_CREATORS[@]}"}; do
            echo "Granting Service Account Token Creator on ${CALLER_SERVICE_ACCOUNT} to ${creator}..."
            gcloud iam service-accounts add-iam-policy-binding "${CALLER_SERVICE_ACCOUNT}" \
                --project="${PROJECT_ID}" \
                --member="${creator}" \
                --role="roles/iam.serviceAccountTokenCreator" \
                --condition=None --quiet >/dev/null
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
        --project="${PROJECT_ID}" \
        --member="serviceAccount:${SERVICE_ACCOUNT}" \
        --role="roles/iam.serviceAccountUser" \
        --condition=None --quiet >/dev/null
fi

IAP_FLAGS=()
RUN_DEPLOY_CMD=(gcloud run deploy)
if [ "${USE_IAP}" = "true" ]; then
    if [ "${SKIP_IAM}" != "true" ]; then
        echo "Enabling Cloud Run native IAP..."
        gcloud services enable iap.googleapis.com --project="${PROJECT_ID}" --quiet
        gcloud beta services identity create --service=iap.googleapis.com --project="${PROJECT_ID}" --quiet >/dev/null 2>&1 || true
    fi
    IAP_FLAGS=(--no-allow-unauthenticated --iap)
    if ! gcloud run deploy --help 2>&1 | grep -q -- '--iap'; then
        RUN_DEPLOY_CMD=(gcloud beta run deploy)
    fi
else
    echo "Deploying public service..."
    IAP_FLAGS=(--allow-unauthenticated)
fi

# Use custom delimiter '^@^' so commas inside GITHUB_REPOS are preserved.
ENV_VARS="^@^BASE_GCS_URI=${BASE_GCS_URI}"
if [ -n "${GITHUB_REPOS:-}" ]; then
    ENV_VARS="${ENV_VARS}@GITHUB_REPOS=${GITHUB_REPOS}"
fi

SECRET_FLAGS=()
if [ -n "${GITHUB_TOKEN_SECRET:-}" ]; then
    if [ "${SKIP_IAM}" != "true" ]; then
        echo "Granting Secret Manager access for ${GITHUB_TOKEN_SECRET}..."
        gcloud secrets add-iam-policy-binding "${GITHUB_TOKEN_SECRET}" \
            --project="${PROJECT_ID}" \
            --member="serviceAccount:${SERVICE_ACCOUNT}" \
            --role="roles/secretmanager.secretAccessor" \
            --quiet >/dev/null
    fi
    SECRET_FLAGS=(--set-secrets="GITHUB_TOKEN=${GITHUB_TOKEN_SECRET}:latest")
fi

echo "3. Deploying to Cloud Run..."
"${RUN_DEPLOY_CMD[@]}" "${SERVICE_NAME}" \
    --image="${APP_IMAGE}" \
    --region="${REGION}" \
    --project="${PROJECT_ID}" \
    --service-account="${SERVICE_ACCOUNT}" \
    "${IAP_FLAGS[@]}" \
    --port=8080 \
    --memory="${MEMORY}" \
    --cpu="${CPU}" \
    --max-instances="${MAX_INSTANCES}" \
    --set-env-vars="${ENV_VARS}" \
    ${SECRET_FLAGS[@]+"${SECRET_FLAGS[@]}"} \
    --quiet

NEW_SERVICE_URL=$(gcloud run services describe "${SERVICE_NAME}" --project "${PROJECT_ID}" --region "${REGION}" --format='value(status.url)')

if [ "${USE_IAP}" = "true" ] && [ "${SKIP_IAM}" != "true" ]; then
    PROJECT_NUMBER=$(gcloud projects describe "${PROJECT_ID}" --format='value(projectNumber)')
    IAP_SA="service-${PROJECT_NUMBER}@gcp-sa-iap.iam.gserviceaccount.com"
    echo "Granting Cloud Run Invoker to IAP Service Agent (${IAP_SA})..."
    gcloud run services add-iam-policy-binding "${SERVICE_NAME}" \
        --region="${REGION}" \
        --project="${PROJECT_ID}" \
        --member="serviceAccount:${IAP_SA}" \
        --role="roles/run.invoker" \
        --quiet >/dev/null

    for member in "${IAP_MEMBER_LIST[@]}"; do
        echo "Configuring IAP Access for ${member}..."
        gcloud iap web add-iam-policy-binding \
            --member="${member}" \
            --role="roles/iap.httpsResourceAccessor" \
            --resource-type="cloud-run" \
            --region="${REGION}" \
            --service="${SERVICE_NAME}" \
            --project="${PROJECT_ID}" \
            --condition=None \
            --quiet >/dev/null
    done
fi

echo "Deployment completed successfully! Your app is live at: ${NEW_SERVICE_URL}"
if [ "${CREATE_CALLER_SA}" = "true" ]; then
    echo "Caller Service Account: ${CALLER_SERVICE_ACCOUNT}"
fi
