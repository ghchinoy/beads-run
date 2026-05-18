#!/bin/bash
# Validate local API by running it natively on macOS/Linux
#
# Usage:
#   ./scripts/validate_native.sh

set -e

echo "====================================================="
echo " Validating Local Beads API (Native Execution)"
echo "====================================================="

# Require bd to be installed
if ! command -v bd &> /dev/null; then
    echo "Error: 'bd' is not installed or not in PATH."
    exit 1
fi

echo "1. Building the API binary..."
make build

echo "2. Starting the API server natively in the background..."
export BASE_GCS_URI="gs://genai-blackbelt-fishfooding-ghchinoy-beads"
./bin/beads-api &
API_PID=$!

echo "API started with PID: $API_PID"

echo "3. Waiting for service to come up..."
sleep 2

echo "4. Testing endpoints..."
echo "-> Testing project issues list (will dynamically create /tmp/beads-workspaces/native-test-run)"
curl -s http://localhost:8080/projects/native-test-run/issues | grep -v 'project_id' || echo "Response received"

echo "-> Testing specific issue show (which doesn't exist yet, should return error or empty)"
curl -s http://localhost:8080/projects/native-test-run/issues/some-id || echo "Response received"

echo -e "\n5. Cleaning up..."
kill $API_PID || true
rm -rf /tmp/beads-workspaces/native-test-run

echo "Native Validation complete!"
