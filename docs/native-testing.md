# Manual Testing (Native)

Run the API directly on your machine, without a container.

## Prerequisites

- Go 1.26+, Node 22+
- `bd` v1.3.1+ and `dolt` on your `PATH` (`bd` shells out to `dolt` to clone remotes)
- That `bd` must be built with CGO (`brew install beads` and the release binaries are). A
  `CGO_ENABLED=0` build can't open the embedded Dolt engine, so every clone fails with
  `embeddeddolt: requires CGO` and the API returns 500s
- Application Default Credentials with read access to the bucket:
  `gcloud auth application-default login`
- At least one onboarded project under `BASE_GCS_URI` (see [onboarding.md](onboarding.md))

## Validation script

```bash
BASE_GCS_URI="gs://my-bucket/beads" ./scripts/validate_native.sh
```

The script builds the binary, starts it with a throwaway `WORKSPACE_DIR`,
lists projects, exercises every read endpoint against the first project, checks
the 404/400 cases, and cleans up.

## Manual steps

### 1. Start the API

```bash
BASE_GCS_URI="gs://my-bucket/beads" make run
```

`BASE_GCS_URI` is required; the server exits at startup if it is missing or if
no Google credentials are available. Optional settings (`WORKSPACE_DIR`,
`PULL_INTERVAL`, `BD_TIMEOUT`, `PROJECT_CACHE_TTL`, `UI_DIR`) are documented in
the `main.go` package comment.

### 2. Exercise the API

```bash
curl -s localhost:8080/api/projects | jq
curl -s localhost:8080/api/projects/my-project/issues | jq '.data | length'
curl -s localhost:8080/api/projects/my-project/issues/my-project-abc | jq '.data[0].title'
curl -s 'localhost:8080/api/projects/my-project/graph?all=true' | jq '.edges'
curl -s localhost:8080/api/projects/my-project/epics | jq
```

The first request for a project clones it into
`$WORKSPACE_DIR/my-project` with `bd init --remote`; later requests pull at
most once per `PULL_INTERVAL`. Projects that are not in the bucket return
`404 {"error":"unknown project"}`; the service never creates them.

Open <http://localhost:8080/> for the UI.

### 3. Cleanup

Stop the server with `Ctrl+C`, then remove cached clones:

```bash
rm -rf /tmp/beads-workspaces
```

## Developing the UI

```bash
cd ui && npm ci && npm run dev
```

Vite serves the UI with hot reload and proxies `/api` to the Go server on
`localhost:8080` (see `ui/vite.config.ts`), so run `make run` alongside it.
