#!/bin/bash
# Validate Beads Run locally using Apple 'container' CLI
set -e

# Always run from the project root
cd "$(dirname "$0")/.."

echo "====================================================="
echo " Validating Beads Run using Apple Container CLI"
echo "====================================================="

echo "1. Building the container image..."
# Ensure the container service is started
container system start

# Build the image
container build -t beads-run:local .

echo "2. Starting the container..."
# Run the container in the background, mapping port 8080 and providing a dummy GCS URI
CONTAINER_ID=$(container run -d -p 8080:8080 -e BASE_GCS_URI="gs://example-bucket/beads" beads-run:local)

echo "Container started with ID: $CONTAINER_ID"
echo "Waiting 5 seconds for the server to spin up..."
sleep 5

echo "3. Validating the API with cURL..."
# Test 1: Fetching all projects (should be empty or return an error if bucket doesn't exist, but tests routing)
echo "-> Testing /api/projects"
curl -s -D - http://localhost:8080/api/projects | head -n 5

echo ""
# Test 2: Fetching issues for a specific project
echo "-> Testing /api/projects/test-project/issues"
curl -s -D - http://localhost:8080/api/projects/test-project/issues | head -n 5

echo ""
echo "4. Stopping the container..."
container stop "$CONTAINER_ID"
container rm "$CONTAINER_ID"

echo "Validation complete!"
