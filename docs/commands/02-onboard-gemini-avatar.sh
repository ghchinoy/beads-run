#!/usr/bin/env bash
# Run ON THE MAC HOST, from the beads-run repo root:
#   bash docs/commands/02-onboard-gemini-avatar.sh
#
# Records that gemini-avatar was onboarded with scripts/onboard_project.sh
# (Case B: existing git origin + bucket remote 'beads-run') and verified in the
# deployed Explorer. Leaves the beads-run-onb epic open only if onb.3 fails to
# close. Note: bd comment is not idempotent; re-running duplicates the comment.
set -u
test -d .beads || { echo "Run from the beads-run repo root on the Mac."; exit 1; }

AUTHOR="agent:container:implementer"
CLOSER="${BEADS_ACTOR:-agent:host:verifier}"

bd comment beads-run-onb.3 "Onboarded gemini-avatar (236 issues, 48 MB .beads/dolt) with scripts/onboard_project.sh on the host. Case B: origin stays git+ssh (refs/dolt/data on GitHub), and the script added remote 'beads-run' -> gs://genai-blackbelt-fishfooding-ghchinoy-beads/gemini-avatar (21 MB in the bucket after the first push). Visible in the deployed beads-run-api Explorer.

Gaps found and fixed:
- My earlier instructions said to run 'git pull --rebase' first. Not needed: onboarding only touches the Dolt DB, and a dirty tree (knot) blocked it. onboarding.md now says so.
- Case B needs both remotes synced each session: 'bd sync && bd sync --remote beads-run'. Documented in onboarding.md, printed by the script, and put in gemini-avatar/AGENTS.md in place of 'bd dolt push'.
- onboarding.md warns against pushing from a container that shares .beads/ while Google credentials are set (bd hands GCS transfers to a local dolt process that works on .beads/dolt directly).

knot is next, using the same steps without git pull." --actor "$AUTHOR" || true

bd close beads-run-onb.3 --reason "gemini-avatar onboarded and visible in the Explorer; docs updated" --actor "$CLOSER" || true
bd close beads-run-onb --reason "Guide and script written and proven on a real project (gemini-avatar)" --actor "$CLOSER" || true

if ! bd show beads-run-knt >/dev/null 2>&1; then
  bd create "Onboard knot to the beads-run bucket" --id beads-run-knt \
    --type task --priority 3 --actor "$AUTHOR" --silent \
    --description "Same as gemini-avatar (Case B). On the host in ~/projects/knot: bd sync, then BASE_GCS_URI=gs://genai-blackbelt-fishfooding-ghchinoy-beads ~/projects/beads-run/scripts/onboard_project.sh (DRY_RUN=1 first). No git pull is needed. Then replace 'bd dolt push' in knot/AGENTS.md with 'bd sync && bd sync --remote beads-run'. Expect 159 issues in the Explorer." || true
fi

bd export -o .beads/issues.jsonl
git status --short .beads/issues.jsonl
echo "Suggested: git add .beads/issues.jsonl && git commit -m 'bd: onboard gemini-avatar; close onb' && bd sync && git push"
