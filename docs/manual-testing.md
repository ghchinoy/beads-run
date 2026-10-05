# Manual Testing with Apple Container

Build and run the production image locally with the macOS `container` CLI.

## Prerequisites

- macOS with the `container` CLI, and `container system start` run once
- Application Default Credentials in `~/.config/gcloud`
  (`gcloud auth application-default login`)
- A bucket with at least one onboarded project (see [onboarding.md](onboarding.md))

## Validation script

```bash
BASE_GCS_URI="gs://my-bucket/beads" ./scripts/validate_local.sh
```

The script builds `beads-run:local`, starts it with your ADC mounted read-only,
waits for `/healthz`, calls the projects, issues, and graph endpoints, and
removes the container on exit.

## Manual steps

```bash
container system start
container build -t beads-run:local .
container run -d -p 8080:8080 --name beads-api \
  -e BASE_GCS_URI="gs://my-bucket/beads" \
  -e GOOGLE_APPLICATION_CREDENTIALS=/gcloud/application_default_credentials.json \
  -v "$HOME/.config/gcloud:/gcloud:ro" \
  beads-run:local

curl -s localhost:8080/healthz
curl -s localhost:8080/api/projects | jq
open http://localhost:8080/
```

The image pins `bd`, `dolt`, Go, Node, and Alpine versions as build arguments
at the top of the `Dockerfile`; override one with
`container build --build-arg BD_VERSION=v1.3.2 ...`.

## Cleanup

```bash
container stop beads-api
container rm beads-api
```
