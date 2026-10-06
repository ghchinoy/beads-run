#!/usr/bin/env bash
# Run ON THE MAC HOST, from the beads-run repo root:
#
#   bash docs/commands/01-code-health-bd131-visualizations.sh            # 1) record work
#   # ... run the verification steps listed in beads-run-vfy ...
#   VERIFIED=1 bash docs/commands/01-code-health-bd131-visualizations.sh # 2) close it
#
# Why a script: the work was done in the opencode-dev container, which must not
# start a Dolt server against the bind-mounted .beads/ (the host owns the lock),
# and the TCP bridge to the host server was closed. So the container stages
# every bd write here for the host to run.
#
# Re-runnable: each epic is created with a fixed --id, and its children and deps
# are only written when the epic is new. Each implemented child depends on
# beads-run-vfy, so it shows as blocked until the host has verified it. Closes only run with
# VERIFIED=1, and `bd close` on an already-closed issue fails harmlessly.
#
# Checks the container DID run: gofmt -l, go vet, golangci-lint (0 issues),
# go test -race (all pass), npm ci && npm run build (tsc + vite), a live smoke
# test of every endpoint against bd v1.3.1, headless-Chromium screenshots of all
# four UI views, and bash -n on every script.
# Checks the container could NOT run (host must): the container image build,
# validate_native.sh against the real bucket, a Cloud Run deploy.
set -u
test -d .beads || { echo "Run from the beads-run repo root on the Mac."; exit 1; }

AUTHOR="agent:container:implementer"
CLOSER="${BEADS_ACTOR:-agent:host:verifier}"

# create_epic ID TITLE DESCRIPTION -> returns 0 only if the epic was created now.
create_epic() {
  local id=$1 title=$2 desc=$3 prio=${4:-2}
  if bd show "$id" >/dev/null 2>&1; then
    echo "   = $id exists; skipping its children/comments"
    return 1
  fi
  bd create "$title" --id "$id" --type epic --priority "$prio" \
    --description "$desc" --actor "$AUTHOR" --silent
}

# child PARENT TYPE PRIO TITLE DESCRIPTION -> prints the new child ID.
child() {
  bd create "$4" --parent "$1" --type "$2" --priority "$3" \
    --description "$5" --actor "$AUTHOR" --silent
}

echo "==> 0. bd 1.3.1 host maintenance (hooks were v1.1.0; schema migration 1.1.0 -> 1.3.1)"
bd hooks install || true
bd migrate --force || true
bd doctor --fix --yes || true

echo "==> 1. Verification task (host responsibilities)"
if ! bd show beads-run-vfy >/dev/null 2>&1; then
  bd create "Verify code-health + visualization changes on host" --id beads-run-vfy \
    --type task --priority 1 --actor "$AUTHOR" --silent \
    --description "The container could not run these. Do them, then re-run this script with VERIFIED=1.

1. make check   (gofmt, go vet, golangci-lint, go test -race)
2. make build   (npm ci + tsc + vite build, Go binary)
3. container build -t beads-run:local .   (pinned bd v1.3.1 built with CGO and gms_pure_go, dolt v2.4.0; checks GOTOOLCHAIN=auto fetches go1.26.7 for bd)
4. BASE_GCS_URI=gs://genai-blackbelt-fishfooding-ghchinoy-beads ./scripts/validate_native.sh
5. BASE_GCS_URI=... ./scripts/validate_local.sh   (container clones from the bucket with mounted ADC)
6. Browser smoke test: open /?project=<p>&view=tree|graph|board|timeline. Check that expansion survives auto-refresh, Graph Fit/Re-layout/Top-down work, a Board card opens details, and the Timeline charts render.
7. POST /api/projects/<p>/sync returns 200 (or 409/503 with a clear message).
8. ./scripts/deploy.sh to the dev project and repeat steps 4 and 6 through IAP.

Acceptance: every step passes; record any failure as a bug linked to the relevant epic."
fi

echo "==> 2. E1: bd 1.3.1 integration"
if create_epic beads-run-bd13 "Upgrade bd integration to v1.3.1" \
  "The repo was set up for bd v1.1.0 (hooks marker), the image installed bd@latest unpinned, and the service used separate dolt pull/push. Upgrade to v1.3.1 and use its sync loop. Source: Oct 2026 code-health review." 1; then
  c1=$(child beads-run-bd13 chore 1 "Reinstall bd hooks and fix .gitignore for 1.3.1" \
    "bd doctor: hooks were v1.1.0, and .beads/.gitignore and .gitignore were missing *.gate.lock* and dolt-server-config.yaml. Fixed by step 0 of docs/commands/01-*.sh (bd hooks install; bd doctor --fix) plus *.gate.lock* in the root .gitignore.")
  c2=$(child beads-run-bd13 task 1 "Pin bd v1.3.1, dolt, and base images in the Dockerfile" \
    "Dockerfile: ARGs for NODE/GO/ALPINE/BD_VERSION=v1.3.1/DOLT_VERSION=v2.4.0. bd is built with CGO_ENABLED=1 and -tags gms_pure_go (no ICU; matches upstream release builds) with GOTOOLCHAIN=auto. Copies *.go, not just main.go. Sets a dolt/git commit identity, which pulls need.")
  c3=$(child beads-run-bd13 task 1 "Verify the bd 1.3.1 JSON contract used by the API and UI" \
    "Checked against real bd 1.3.1 output: BD_JSON_ENVELOPE gives {data, schema_version}; list rows carry parent plus dependencies[] (parent-child, blocks, relates-to, with relates-to stored on both sides); show returns data[] with dependencies[].dependency_type; an unknown show ID returns {data:{error}} with exit 1. bd list defaults to --limit 50, which truncated /issues/all at 50 (this repo has 58 issues); the API now passes --limit 0.")
  c4=$(child beads-run-bd13 feature 2 "Switch POST /sync to bd sync and map its exit codes" \
    "handleSync runs 'bd sync --json': exit 2 -> 409 conflict, 3 -> 503 with Retry-After, 4 -> 500 stuck. README documents /sync as the only write.")
  for c in "$c1" "$c2" "$c3" "$c4"; do bd dep add "$c" beads-run-vfy --actor "$AUTHOR" >/dev/null || true; done
fi

echo "==> 3. E2: Security and correctness"
if create_epic beads-run-sec "API input validation and error hygiene" \
  "Review findings: path traversal through project_id, flag injection through issue_id, raw bd/GCS errors returned to clients, and os.IsNotExist misuse." 1; then
  s1=$(child beads-run-sec bug 0 "Validate project_id (path traversal) and require it to be a known project" \
    "project_id went straight into filepath.Join(workDir, id). Now it must match ^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$ and be listed in the bucket (projectCatalog, cached for 1m, and a miss refreshes at most every 5s). Unknown projects return 404 and are never auto-created. server.go resolveProject; tests in server_test.go.")
  s2=$(child beads-run-sec bug 0 "Prevent flag injection through issue_id in bd show" \
    "issue_id is validated with the same pattern and passed after '--' (bd show --json -- ID). The test case '--help' returns 400.")
  s3=$(child beads-run-sec bug 1 "Stop leaking bd stderr and bucket details in HTTP errors" \
    "Clients get {\"error\": generic message} with 400/404/409/502/503/504/500. Full errors (args, exit code, captured stderr) go to slog JSON logs. bdError type in bd.go.")
  s4=$(child beads-run-sec bug 2 "Treat stat errors other than not-exist as failures in the workspace check" \
    "!os.IsNotExist(err) treated permission and I/O errors as 'already initialized'. Now uses errors.Is(err, fs.ErrNotExist). A failed clone also removes the partial directory so the next request retries.")
  for c in "$s1" "$s2" "$s3" "$s4"; do bd dep add "$c" beads-run-vfy --actor "$AUTHOR" >/dev/null || true; done
fi

echo "==> 4. E3: Go readability refactor"
if create_epic beads-run-gor "Go readability refactor (go-readability skill)" \
  "Bring the Go code in line with agent-skills/plugins/go-readability: gofmt, slog, contexts, no globals, deduplicated handlers, tests, lint." 2; then
  g1=$(child beads-run-gor task 2 "Split main.go into server/workspace/bd/gcs/graph files with a server struct" \
    "main.go: config from env, graceful shutdown (signal.NotifyContext, http.Server with ReadHeaderTimeout). server.go: routes plus one bdHandler, replacing 4 copy-pasted handlers. workspace.go: per-project locks (were one global mutex) and pulls throttled by PULL_INTERVAL (a pull ran on every request). bd.go: bdRunner interface plus execRunner with CommandContext and BD_TIMEOUT. gcs.go: one storage client (was one per request).")
  g2=$(child beads-run-gor task 2 "Adopt go-readability idioms" \
    "log -> log/slog JSON; interface{} -> any; iterator.Done compared with errors.Is; error strings use %q and are wrapped; doc comments on everything; a package comment documents env vars; w.Write errors handled; no shadowing of the fs name.")
  g3=$(child beads-run-gor task 2 "Add unit tests (table-driven, cmp.Diff)" \
    "gcs_test.go (parseGCSURI, ProjectURI, catalog TTL and refresh-on-miss), graph_test.go, server_test.go (httptest over every route, args asserted, no stderr leak), workspace_test.go (clone once, throttled pull, pull failure non-fatal, failed clone retried). 62% coverage; passes with -race.")
  g4=$(child beads-run-gor chore 3 "Makefile quality gates" \
    "Removed 'go mod tidy' from build. Added test/vet/lint/fmt/fmt-check/check targets. Build uses '.' instead of main.go and 'npm ci'.")
  for c in "$g1" "$g2" "$g3" "$g4"; do bd dep add "$c" beads-run-vfy --actor "$AUTHOR" >/dev/null || true; done
  # Build the A2A handlers (a2a.go) on the new layout.
  bd dep add beads-run-5aq beads-run-gor --actor "$AUTHOR" >/dev/null || true
fi

echo "==> 5. E4: UI cleanup"
if create_epic beads-run-uic "UI cleanup and Web Awesome 3 correctness" \
  "Remove Vite template leftovers and fix invalid Web Awesome 3 usage found in review." 3; then
  u1=$(child beads-run-uic chore 3 "Remove Vite template files and stray artifacts" \
    "Deleted my-element.ts, index.css, assets/*, public/icons.svg, .DS_Store, temp-tools/.")
  u2=$(child beads-run-uic bug 2 "Fix invalid WA3 variants and CSS tokens" \
    "variant=primary and variant=text don't exist in WA3 (now brand / appearance=plain). --wa-color-primary-500, --wa-color-neutral-500, and --wa-shadow-x-small don't exist (now surface/text/brand-50 tokens). Removed the unpinned unpkg setBasePath, which only the autoloader uses and this app doesn't.")
  u3=$(child beads-run-uic task 2 "Typed API client, URL encoding, and refresh-stable tree" \
    "api.ts: typed fetchers with encodeURIComponent, no 'any'. The tree keeps expansion across auto-refresh, auto-expands the selected issue's ancestors, and auto-refresh pauses while the tab is hidden. Project/view/filter/issue live in the URL query string.")
  for c in "$u1" "$u2" "$u3"; do bd dep add "$c" beads-run-vfy --actor "$AUTHOR" >/dev/null || true; done
fi

echo "==> 6. E5: Visualizations"
if create_epic beads-run-viz "Visualizations: dependency graph, board, timeline" \
  "Add views beyond the tree, using the dependency data bd already exposes." 2; then
  v1=$(child beads-run-viz feature 2 "GET /api/projects/{id}/graph returning Cytoscape elements" \
    "graph.go buildIssueGraph: parent-child becomes compound nesting; blocks edges point blocker -> blocked; relates-to is deduplicated; dangling edges are dropped; ?all=true includes closed issues. Also added /epics (bd epic status) and /status (bd status).")
  v2=$(child beads-run-viz feature 2 "Cytoscape graph view with ELK layered layout" \
    "beads-graph.ts: cytoscape plus cytoscape-elk, epics drawn as boxes around their children (ELK padding reserves room for labels), colored by status, closed issues dashed, P0/P1 with thick borders, neighbourhood highlight on hover, click to select, Fit/Re-layout/direction toggle, auto-refresh updates data in place without re-layout. Lazy-loaded chunk (~585 KB gzipped).")
  v3=$(child beads-run-viz feature 2 "Kanban board view" \
    "beads-board.ts: status columns (Closed only with 'Include closed'), cards sorted by priority, keyboard accessible.")
  v4=$(child beads-run-viz feature 2 "Timeline view: epic progress, throughput, Gantt" \
    "beads-timeline.ts (ECharts, tree-shaken, lazy-loaded): epic progress bars from /epics with a 'ready to close' badge, 30-day created/closed bars, and a Gantt chart of the 60 most recently updated issues (faint = waiting, solid = in progress).")
  for c in "$v1" "$v2" "$v3" "$v4"; do bd dep add "$c" beads-run-vfy --actor "$AUTHOR" >/dev/null || true; done
  child beads-run-viz feature 3 "Graph: search and epic filter for large projects" \
    "Follow-up. Graphs with hundreds of nodes get dense. Add a text filter, collapse/expand for epic compounds (cytoscape-expand-collapse), and a 'subgraph of selected issue' mode." >/dev/null
  child beads-run-viz task 3 "Playwright UI smoke tests in CI" \
    "Follow-up. Automate the screenshots the container took by hand: each view renders against a fixture project, and expansion survives refresh." >/dev/null
fi

echo "==> 7. Onboarding guide"
if create_epic beads-run-onb "Onboarding guide for projects without federation" \
  "Document and script how a local-only beads project gets federated to the beads-run bucket." 2; then
  o1=$(child beads-run-onb task 2 "Write docs/onboarding.md" \
    "Covers prerequisites (bd >= 1.3.1, dolt, ADC, bucket IAM, Dolt identity), project ID rules, cases A-D (existing project, existing remote, new project, joining machine), verifying through the API/UI, the bd sync cadence and exit codes, troubleshooting, and offboarding. Based on upstream bucket-federation.md for bd v1.3.1.")
  o2=$(child beads-run-onb task 2 "Add scripts/onboard_project.sh" \
    "Checks prerequisites, refuses to reuse an existing bucket path, picks the remote name (origin, or beads-run if origin is taken), runs bd dolt remote add plus bd dolt push --no-adopt, and verifies the upload. DRY_RUN=1 supported. Logic was tested in the container with a stubbed gcloud; a real push is host-only.")
  for c in "$o1" "$o2"; do bd dep add "$c" beads-run-vfy --actor "$AUTHOR" >/dev/null || true; done
  child beads-run-onb task 2 "Onboard a real local-only project with the script and fix any gaps" \
    "Run scripts/onboard_project.sh on one real project from the host, confirm it shows up in the deployed Explorer, and fold any surprises back into docs/onboarding.md." >/dev/null
fi

echo "==> 8. Other follow-ups found in review"
if ! bd show beads-run-iam >/dev/null 2>&1; then
  bd create "deploy.sh: scope the service account to bucket objectAdmin" --id beads-run-iam \
    --type task --priority 2 --actor "$AUTHOR" --silent \
    --description "scripts/deploy.sh grants roles/storage.admin at the PROJECT level. The service only needs to list, read, and write objects in BASE_GCS_URI's bucket: grant roles/storage.objectAdmin on that bucket instead (gcloud storage buckets add-iam-policy-binding). Cloud-mutating, so do it from the host."
fi
if ! bd show beads-run-brf >/dev/null 2>&1; then
  bd create "Use bd list --brief for list endpoints" --id beads-run-brf \
    --type task --priority 4 --actor "$AUTHOR" --silent \
    --description "The tree, board, and graph never show descriptions (details come from bd show), so 'list --brief' would shrink /issues payloads. Check that the timeline and other consumers don't need the omitted fields first."
fi

echo
if [ "${VERIFIED:-0}" != 1 ]; then
  echo "Recorded. Work through beads-run-vfy, then re-run with VERIFIED=1 to close."
else
  # ---------------------------------------------------------------------------
  # CLOSE SECTION: only after the host has verified (beads-run-vfy steps 1-8).
  # Epics stay open; close them in a later step once their children are done.
  # ---------------------------------------------------------------------------
  echo "==> CLOSE: verified on host by $CLOSER"
  bd close beads-run-vfy --reason "Host verification passed" --actor "$CLOSER" || true
  for id in beads-run-bd13.1 beads-run-bd13.2 beads-run-bd13.3 beads-run-bd13.4 \
            beads-run-sec.1 beads-run-sec.2 beads-run-sec.3 beads-run-sec.4 \
            beads-run-gor.1 beads-run-gor.2 beads-run-gor.3 beads-run-gor.4 \
            beads-run-uic.1 beads-run-uic.2 beads-run-uic.3 \
            beads-run-viz.1 beads-run-viz.2 beads-run-viz.3 beads-run-viz.4 \
            beads-run-onb.1 beads-run-onb.2; do
    bd close "$id" --reason "Implemented in container; verified on host (beads-run-vfy)" --actor "$CLOSER" || true
  done
  echo "Now: bd epic status  # close epics that are eligible, e.g. bd close beads-run-bd13 beads-run-sec beads-run-gor beads-run-uic"
fi

echo "==> Export + review"
bd export -o .beads/issues.jsonl
git status --short .beads/issues.jsonl
echo "Suggested: git add .beads/issues.jsonl && git commit -m 'bd: code health, bd 1.3.1, visualizations, onboarding'"
echo "Then:      bd dolt push && git push"
