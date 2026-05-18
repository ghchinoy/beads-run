# Manual Testing (Native)

This document outlines how to manually test the Beads Run API locally by running it directly on your host machine without containerization.

Since the API is a lightweight Go wrapper around the `bd` binary, it runs blazingly fast natively.

## Prerequisites

- Go 1.23+
- The `bd` CLI installed and available in your `$PATH`.

## Running the Validation Script

The easiest way to test the API locally is to use the provided validation script:

```bash
./scripts/validate_native.sh
```

This script will:
1. Ensure `bd` is available on your system.
2. Build the API binary via `make build`.
3. Start the API locally on port 8080 in the background.
4. Use `curl` to hit the API endpoints and dynamically provision a test workspace in `/tmp/beads-workspaces/native-test-run`.
5. Kill the API process and clean up the test workspace.

## Manual Steps

If you want to run the server and test it interactively:

### 1. Start the API

Set the `BASE_GCS_URI` to a GCS bucket (you can use a dummy bucket if you just want to test local initialization, though Dolt push/pull will fail gracefully and still return the local data):

```bash
BASE_GCS_URI="gs://my-bucket/beads-remotes" make run
```

### 2. Test the API

In a separate terminal, trigger the initialization of a project:

**Test dynamic project creation (empty project):**

```bash
curl -s http://localhost:8080/api/projects/test-project-native/issues | jq
```

*Note: The API will create `/tmp/beads-workspaces/test-project-native`, run `bd init --skip-agents --non-interactive`, and then run `bd list` to return the current issues.*

**Test specific issue retrieval:**

```bash
curl -s http://localhost:8080/api/projects/test-project-native/issues/bd-1 | jq
```

**Test the UI Explorer:**

Open a web browser and navigate to:
```
http://localhost:8080/
```
This will load the static Web UI.

### 3. Cleanup

To stop the API, press `Ctrl+C` in the terminal where it is running.

You can clean up the dynamically generated workspaces manually:
```bash
rm -rf /tmp/beads-workspaces/test-project-native
```
