#!/bin/bash
# Validate the container image locally using Apple's 'container' CLI.
#
# Usage:
#   BASE_GCS_URI=gs://my-bucket/beads ./scripts/validate_local.sh
#
# Your Application Default Credentials (~/.config/gcloud) are mounted
# read-only so the container can list and clone projects from the bucket.

set -euo pipefail
cd "$(dirname "$0")/.."

: "${BASE_GCS_URI:?Set BASE_GCS_URI, e.g. gs://my-bucket/beads}"
ADC_DIR="${HOME}/.config/gcloud"

echo "====================================================="
echo " Validating Beads Run using Apple Container CLI"
echo "====================================================="

echo "1. Building the container image..."
container system start
container build -t beads-run:local .

echo "2. Starting the container..."
CONTAINER_ID=$(container run -d -p 8080:8080 \
  -e BASE_GCS_URI="$BASE_GCS_URI" \
  -e GOOGLE_APPLICATION_CREDENTIALS=/gcloud/application_default_credentials.json \
  -v "${ADC_DIR}:/gcloud:ro" \
  beads-run:local)
trap 'container stop "$CONTAINER_ID" >/dev/null; container rm "$CONTAINER_ID" >/dev/null' EXIT
echo "Container started: $CONTAINER_ID"

for _ in $(seq 1 30); do
  curl -sf http://localhost:8080/healthz >/dev/null && break
  sleep 1
done

echo "3. Validating the API..."
curl -sf http://localhost:8080/api/projects | jq .
TEST_PROJECT="${TEST_PROJECT:-$(curl -sf http://localhost:8080/api/projects | jq -r 'if (.projects | index("beads-run")) then "beads-run" else (.projects[0] // empty) end')}"
if [ -n "$TEST_PROJECT" ]; then
  echo "-> /api/projects/${TEST_PROJECT}/issues"
  curl -sf "http://localhost:8080/api/projects/${TEST_PROJECT}/issues" | jq '.data | length'
  echo "-> /api/projects/${TEST_PROJECT}/graph"
  curl -sf "http://localhost:8080/api/projects/${TEST_PROJECT}/graph" | jq '{nodes: (.nodes | length), edges: (.edges | length)}'
else
  echo "No projects found; see docs/onboarding.md"
fi

echo "Validation complete!"
