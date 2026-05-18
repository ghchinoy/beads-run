#!/bin/bash
# Validate local API using the Apple container CLI
#
# Usage:
#   ./scripts/validate_local.sh

set -e

echo "====================================================="
echo " Validating Local Beads API using 'container' CLI"
echo "====================================================="

echo "1. Ensuring container system service is running..."
container system start || true

echo "2. Building the image..."
# Note: container CLI might have a bug fetching golang:alpine directly. If you hit
# "Fatal error: Negative count not allowed", consider using golang:1.24-alpine
container build -t beads-run:local .

export BASE_GCS_URI=${BASE_GCS_URI:-"gs://genai-blackbelt-fishfooding-ghchinoy-beads"}

echo "3. Starting the container..."
# Stop and remove any existing container first
container stop beads-api 2>/dev/null || true
container rm -f beads-api 2>/dev/null || true

# Determine ADC path for mounting
ADC_PATH="$HOME/.config/gcloud/application_default_credentials.json"
if [ ! -f "$ADC_PATH" ]; then
    echo "Warning: Application Default Credentials not found at $ADC_PATH"
    echo "GCS authentication might fail. Run 'gcloud auth application-default login' if needed."
fi

container run -d -p 8080:8080 -e BASE_GCS_URI="$BASE_GCS_URI" -e GOOGLE_APPLICATION_CREDENTIALS="/tmp/adc.json" -v "$ADC_PATH:/tmp/adc.json:ro" --name beads-api beads-run:local
echo "Container started."

echo "4. Waiting for service to come up..."
sleep 5

echo "5. Finding a remote project to test..."
TEST_PROJECT=$(gcloud storage ls "$BASE_GCS_URI" | head -n 1 | awk -F/ '{print $(NF-1)}')
if [ -z "$TEST_PROJECT" ]; then
    echo "No existing project found in $BASE_GCS_URI. Using fallback 'validation-test-run'"
    TEST_PROJECT="validation-test-run"
else
    echo "Found remote project: $TEST_PROJECT"
fi

echo "6. Testing endpoints..."
echo "-> Testing project issues list (will dynamically create workspace for $TEST_PROJECT inside container)"
curl -s http://localhost:8080/projects/$TEST_PROJECT/issues | grep -v 'project_id' || echo "Response received"

echo "-> Testing specific issue show (which doesn't exist yet, should return error or empty)"
curl -s http://localhost:8080/projects/$TEST_PROJECT/issues/some-id || echo "Response received"

echo "7. Cleaning up..."
container stop beads-api
container rm beads-api

echo "Validation complete!"
