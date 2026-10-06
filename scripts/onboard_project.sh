#!/usr/bin/env bash
# Federate an existing beads (bd) project to the beads-run bucket so the
# Beads Explorer can serve it.
#
# Run from the root of the repository whose .beads/ you want to publish, on the
# machine that owns its Dolt database (not from a container that shares the
# .beads/ directory with a host).
#
# Usage:
#   BASE_GCS_URI=gs://my-bucket/beads scripts/onboard_project.sh [project-id]
#
# project-id defaults to the repository directory name. The script:
#   1. checks prerequisites (bd >= 1.3.1, dolt, gcloud ADC, Dolt identity),
#   2. refuses to overwrite a bucket path that already holds a database,
#   3. registers the bucket as a Dolt remote and seeds it with `bd dolt push`,
#   4. verifies the upload.
#
# Environment:
#   BASE_GCS_URI   required; same value the service is deployed with
#   REMOTE_NAME    Dolt remote name to use (default: origin, or "beads-run" if
#                  origin already points somewhere else)
#   DRY_RUN=1      print what would happen without changing anything

set -euo pipefail

die() { echo "error: $*" >&2; exit 1; }
info() { echo "==> $*"; }
run() {
  echo "+ $*"
  if [ "${DRY_RUN:-0}" != 1 ]; then "$@"; fi
}

: "${BASE_GCS_URI:?Set BASE_GCS_URI, e.g. gs://my-bucket/beads}"
case "$BASE_GCS_URI" in gs://*) ;; *) die "BASE_GCS_URI must start with gs://" ;; esac

[ -d .beads ] || die "no .beads/ here; run from the project root (or 'bd init' first)"

PROJECT_ID="${1:-$(basename "$PWD")}"
# Must match the service's idPattern (server.go).
[[ "$PROJECT_ID" =~ ^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$ ]] \
  || die "project id '$PROJECT_ID' must match ^[A-Za-z0-9][A-Za-z0-9._-]{0,127}\$"
REMOTE_URL="${BASE_GCS_URI%/}/${PROJECT_ID}"

info "Project ${PROJECT_ID} -> ${REMOTE_URL}"

# --- 1. Prerequisites -------------------------------------------------------
for tool in bd dolt gcloud; do
  command -v "$tool" >/dev/null || die "'$tool' not found on PATH"
done

bd_version="$(bd version 2>/dev/null | awk '{print $3; exit}')"
lowest="$(printf '%s\n1.3.1\n' "$bd_version" | sort -V | head -n1)"
[ "$lowest" = "1.3.1" ] || die "bd ${bd_version} is too old; need >= 1.3.1"

gcloud auth application-default print-access-token >/dev/null 2>&1 \
  || die "no Application Default Credentials; run: gcloud auth application-default login"

if ! dolt config --global --get user.email >/dev/null 2>&1; then
  info "Dolt has no commit identity; copying it from git (required for pulls)"
  run dolt config --global --add user.name "$(git config user.name || echo "$USER")"
  run dolt config --global --add user.email "$(git config user.email || echo "$USER@localhost")"
fi

bd status >/dev/null || die "'bd status' failed; fix the local database first (bd doctor)"

# --- 2. Refuse to clobber an existing bucket path -----------------------------
if gcloud storage ls "${REMOTE_URL}/" >/dev/null 2>&1; then
  die "${REMOTE_URL} already exists. One bucket path holds exactly one database.
If this IS this project's database, it is already federated; just run 'bd sync'.
Otherwise pick a different project id."
fi

# --- 3. Register the remote and seed it ---------------------------------------
remotes="$(bd dolt remote list 2>/dev/null || true)"
url_of() { awk -v n="$1" '$1 == n { print $2 }' <<<"$remotes"; }

REMOTE_NAME="${REMOTE_NAME:-}"
if [ -z "$REMOTE_NAME" ]; then
  origin_url="$(url_of origin)"
  if [ -z "$origin_url" ] || [ "$origin_url" = "$REMOTE_URL" ]; then
    REMOTE_NAME=origin
  else
    REMOTE_NAME=beads-run
    info "origin already points at ${origin_url}; using remote name '${REMOTE_NAME}'"
  fi
fi

existing="$(url_of "$REMOTE_NAME")"
if [ -z "$existing" ]; then
  # bd (not raw dolt) so a running sql-server sees the remote immediately.
  run bd dolt remote add "$REMOTE_NAME" "$REMOTE_URL"
elif [ "$existing" != "$REMOTE_URL" ]; then
  die "remote '${REMOTE_NAME}' already points at ${existing}; set REMOTE_NAME to another name"
fi

info "Seeding the bucket (a cold push of a large database can take ~30s)"
if [ "$REMOTE_NAME" = origin ]; then
  run bd dolt push --no-adopt
else
  run bd dolt push --no-adopt --remote "$REMOTE_NAME"
fi

# --- 4. Verify ---------------------------------------------------------------
if [ "${DRY_RUN:-0}" != 1 ]; then
  gcloud storage ls "${REMOTE_URL}/" >/dev/null || die "push reported success but ${REMOTE_URL} is empty"
fi

if [ "${DRY_RUN:-0}" = 1 ]; then
  echo
  echo "Dry run: nothing was changed. Re-run without DRY_RUN=1 to federate ${PROJECT_ID}."
  exit 0
fi

sync_cmd="bd sync"
# With a separate origin, sync it first so the bucket receives everything.
[ "$REMOTE_NAME" = origin ] || sync_cmd="bd sync && bd sync --remote ${REMOTE_NAME}"

cat <<EOF

Done. ${PROJECT_ID} is federated at ${REMOTE_URL}.

Next steps:
  * Keep the bucket current: run '${sync_cmd}' at the end of each session
    (put it in AGENTS.md in place of 'bd dolt push'), or on a timer
    (see docs/onboarding.md, "Keep it in sync").
  * Commit any change to .beads/config.yaml (naming the remote 'origin'
    records sync.remote there).
  * Open the Explorer and pick '${PROJECT_ID}' (new projects appear within
    a few seconds).
EOF
