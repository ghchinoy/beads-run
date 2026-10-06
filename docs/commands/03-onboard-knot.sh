#!/usr/bin/env bash
# Run ON THE MAC HOST, from the beads-run repo root, AFTER knot is onboarded:
#   bash docs/commands/03-onboard-knot.sh
#
# Prerequisite (in ~/projects/knot):
#   bd vc status                       # see the pending Dolt working-set changes
#   bd dolt commit -m "commit pending working-set changes before sync"   # if legitimate and no agent is mid-write
#   bd sync
#   BASE_GCS_URI=gs://genai-blackbelt-fishfooding-ghchinoy-beads ~/projects/beads-run/scripts/onboard_project.sh
#
# Note: bd comment is not idempotent; re-running duplicates the comment.
set -u
test -d .beads || { echo "Run from the beads-run repo root on the Mac."; exit 1; }

AUTHOR="agent:container:implementer"
CLOSER="${BEADS_ACTOR:-agent:host:verifier}"

if ! gcloud storage ls gs://genai-blackbelt-fishfooding-ghchinoy-beads/knot/ >/dev/null 2>&1; then
  echo "knot is not in the bucket yet; run onboard_project.sh in ~/projects/knot first."
  exit 1
fi

bd comment beads-run-knt "Onboarded knot (Case B: origin = refs/dolt/data on GitHub, plus remote 'beads-run' = gs://genai-blackbelt-fishfooding-ghchinoy-beads/knot). First attempt hit 'bd sync: cannot merge with uncommitted changes': the Dolt working set had uncommitted writes, unrelated to the dirty git tree. Fixed with bd vc status, then bd dolt commit, then bd sync. Added a troubleshooting row to docs/onboarding.md. knot/AGENTS.md now says bd sync && bd sync --remote beads-run." --actor "$AUTHOR" || true

bd close beads-run-knt --reason "knot onboarded and visible in the Explorer" --actor "$CLOSER" || true

bd export -o .beads/issues.jsonl
git status --short .beads/issues.jsonl
echo "Suggested: git add .beads/issues.jsonl && git commit -m 'bd: onboard knot' && bd sync && git push"
