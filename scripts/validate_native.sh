#!/bin/bash
# Validate the API by running it natively on macOS/Linux against a real bucket.
#
# Usage:
#   BASE_GCS_URI=gs://my-bucket/beads ./scripts/validate_native.sh
#
# Requires: bd and dolt on PATH, Application Default Credentials
# (gcloud auth application-default login) with read access to the bucket.

set -euo pipefail
cd "$(dirname "$0")/.."

: "${BASE_GCS_URI:?Set BASE_GCS_URI, e.g. gs://my-bucket/beads}"
PORT="${PORT:-8080}"
BASE_URL="http://localhost:${PORT}"
WORKSPACE_DIR="$(mktemp -d)"

echo "====================================================="
echo " Validating Beads Run API (native)"
echo "   BASE_GCS_URI=${BASE_GCS_URI}"
echo "   WORKSPACE_DIR=${WORKSPACE_DIR}"
echo "====================================================="

for tool in bd dolt curl jq; do
  command -v "$tool" >/dev/null || { echo "Error: '$tool' is not on PATH."; exit 1; }
done

echo "1. Building..."
make build

echo "2. Starting the server..."
BASE_GCS_URI="$BASE_GCS_URI" WORKSPACE_DIR="$WORKSPACE_DIR" PORT="$PORT" ./bin/beads-api &
API_PID=$!
trap 'kill "$API_PID" 2>/dev/null || true; rm -rf "$WORKSPACE_DIR"' EXIT

for _ in $(seq 1 20); do
  curl -sf "${BASE_URL}/healthz" >/dev/null && break
  sleep 0.5
done

echo "3. Listing projects..."
curl -sf "${BASE_URL}/api/projects" | jq .
TEST_PROJECT="${TEST_PROJECT:-$(curl -sf "${BASE_URL}/api/projects" | jq -r 'if (.projects | index("beads-run")) then "beads-run" else (.projects[0] // empty) end')}"
if [ -z "$TEST_PROJECT" ]; then
  echo "No projects under ${BASE_GCS_URI}. Onboard one first: docs/onboarding.md"
  exit 1
fi
echo "Using project: ${TEST_PROJECT}"

echo "4. Exercising endpoints (first call clones the project)..."
curl -sf "${BASE_URL}/api/projects/${TEST_PROJECT}/issues" | jq '.data | length' | sed 's/^/   open issues: /'
curl -sf "${BASE_URL}/api/projects/${TEST_PROJECT}/issues/all" | jq '.data | length' | sed 's/^/   all issues:  /'
curl -sf "${BASE_URL}/api/projects/${TEST_PROJECT}/graph?all=true" | jq '{nodes: (.nodes | length), edges: (.edges | length)}'
curl -sf "${BASE_URL}/api/projects/${TEST_PROJECT}/epics" | jq '.data | length' | sed 's/^/   epics:       /'
curl -sf -X POST "${BASE_URL}/api/projects/${TEST_PROJECT}/sync" | jq -c . | sed 's/^/   sync:        /'

echo "5. Negative cases..."
status() { curl -s -o /dev/null -w '%{http_code}' "$@"; }
[ "$(status "${BASE_URL}/api/projects/does-not-exist-$$/issues")" = 404 ] && echo "   unknown project -> 404"
[ "$(status "${BASE_URL}/api/projects/${TEST_PROJECT}/issues/no-such-issue-$$")" = 404 ] && echo "   unknown issue   -> 404"
[ "$(status "${BASE_URL}/api/projects/${TEST_PROJECT}/issues/--help")" = 400 ] && echo "   flag-like id    -> 400"

echo "Native validation complete."
