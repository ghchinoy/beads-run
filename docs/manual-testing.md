# Manual Testing with Apple Container

This document outlines how to manually test the Beads Run API locally using the macOS native `container` CLI.

## Prerequisites

- macOS with the `container` CLI available.
- The `container system` daemon must be running.

## Running the Validation Script

The easiest way to test the API locally is to use the provided validation script:

```bash
./scripts/validate_local.sh
```

This script will:
1. Ensure the container system is running.
2. Build the Docker image locally as `beads-run:local`.
3. Start the container in the background, bound to port 8080.
4. Use `curl` to hit the API endpoints and display the results.
5. Stop and clean up the container.

## Manual Steps

If you want to run the container manually and leave it running for interactive testing, follow these steps:

### 1. Start the Container Service

Ensure the Apple container backend is running:

```bash
container system start
```

### 2. Build the Image

Build the container image from the root of the repository:

```bash
container build -t beads-run:local .
```

*Note: The `Dockerfile` uses `golang:alpine` for the builder image to ensure compatibility with recent versions of `bd` that require Go 1.26+.*

### 3. Run the Container

Run the container, binding port 8080 to your localhost:

```bash
container run -d -p 8080:8080 --name beads-api beads-run:local
```

### 4. Test the API

With the container running, you can use `curl` or any HTTP client to test the endpoints.

**Test dynamic project creation (empty project):**

```bash
curl -s http://localhost:8080/api/projects/test-project-1/issues | jq
```

*Note: Since you haven't provided a valid `BASE_GCS_URI` with an existing dolt repository, the endpoint will initialize an empty database and return an empty JSON array `[]`.*

**Test specific issue retrieval (will likely be empty or fail if issue doesn't exist):**

```bash
curl -s http://localhost:8080/api/projects/test-project-1/issues/bd-1 | jq
```

**Test the UI Explorer:**

Open a web browser and navigate to:
```
http://localhost:8080/
```
This will load the Lit+Shoelace web application.

### 5. Cleanup

Once you are done testing, stop and remove the container:

```bash
container stop beads-api
container rm beads-api
```
