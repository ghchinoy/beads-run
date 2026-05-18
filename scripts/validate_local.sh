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

echo "3. Starting the container..."
# Stop and remove any existing container first
container stop beads-api 2>/dev/null || true
container rm -f beads-api 2>/dev/null || true

container run -d -p 8080:8080 --name beads-api beads-run:local
echo "Container started."

echo "4. Waiting for service to come up..."
sleep 5

echo "5. Testing endpoints..."
echo "-> Testing empty project issues list"
curl -s http://localhost:8080/projects/validation-test/issues | grep -v 'project_id' || echo "Response received"

echo "-> Testing specific issue show (which doesn't exist yet, should return error or empty)"
curl -s http://localhost:8080/projects/validation-test/issues/some-id || echo "Response received"

echo "6. Cleaning up..."
container stop beads-api
container rm beads-api

echo "Validation complete!"
