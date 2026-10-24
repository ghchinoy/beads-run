# Architecture & Project Discovery

`beads-run` is a stateless HTTP API and web UI (`Beads Explorer`) that visualizes [Beads (`bd`)](https://github.com/steveyegge/beads) issue trackers across two complementary data sources:

1. **GCS Federated Projects (Dolt Remotes):** Dynamically discovered from a Google Cloud Storage bucket (`BASE_GCS_URI`) and queried via local `bd` workspaces.
2. **GitHub `.beads/issues.jsonl` Projects:** Either pre-configured via `GITHUB_REPOS` ("Watched GitHub Repos") or opened on demand (`gh:<owner>:<repo>[:<ref>]`) and parsed purely in Go memory.

---

## 1. GCS Bucket Federation & Dynamic Discovery

Nothing is preregistered in `beads-run` for federated projects. The GCS bucket (`BASE_GCS_URI`, e.g., `gs://my-bucket/beads`) acts as a shared server for Dolt remotes, and `beads-run` discovers projects dynamically by listing bucket prefixes.

```
 Developer / Agent                     GCS Bucket                         Cloud Run (beads-run)
┌──────────────────┐  bd sync / push ┌───────────────────────────┐  1. List prefixes (gcs.go)
│   .beads/dolt/   │ ──────────────► │ $BASE_GCS_URI/<project-id> │ ──────────────────────────┐
│ (local replica)  │ ◄────────────── │     (Dolt chunk store)    │                           ▼
└──────────────────┘                 └───────────────────────────┘  2. Lazy clone + pull (workspace.go)
                                                                   ┌───────────────────────────┐
                                                                   │ /tmp/beads-workspaces/<id> │
                                                                   └───────────────────────────┘
```

### Step-by-Step Lifecycle

1. **Publishing to the Bucket (`scripts/onboard_project.sh`):**
   A developer or agent registers `gs://<bucket>/<project-id>` as a Dolt remote and seeds it with `bd dolt push --no-adopt` (followed by regular `bd sync` runs). See [onboarding.md](onboarding.md) for full details.

2. **Dynamic Prefix Listing (`gcs.go`):**
   - `gcsProjectLister.ListProjects` queries the GCS bucket using `Delimiter: "/"` under `BASE_GCS_URI`.
   - Every immediate sub-prefix (`gs://<bucket>/<project-id>/`) is returned as a federated project ID.
   - `projectCatalog` caches this list in memory for `PROJECT_CACHE_TTL` (default `1m`).
   - **Fast Onboarding Detection:** When an incoming request asks for a project ID not found in the cache, `projectCatalog.Contains` refreshes the GCS listing (throttled to once per `minRefresh = 5s`). Newly onboarded projects become available within seconds without restarting the service.

3. **Lazy Workspace Clone & Periodic Pull (`workspace.go`):**
   - Each project has its own mutex (`projectWorkspace.mu`) because `bd`'s embedded Dolt engine acquires a per-database lock. Different projects run concurrently.
   - **Cold Start:** On the first request for `<project-id>`, `workspaceManager.prepare` sees no `/tmp/beads-workspaces/<project-id>/.beads` directory and clones it from GCS via:
     ```bash
     bd init --non-interactive --skip-agents --remote gs://<bucket>/<project-id>
     ```
   - **Warm Requests:** Once cloned, subsequent requests run `bd dolt pull` at most once per `PULL_INTERVAL` (default `30s`). If a pull fails transiently, `beads-run` logs a warning and serves the last cached state.

4. **Historical Time-Travel (`server.go`):**
   - Because federated projects are full Dolt clones, `GET /api/projects/{project_id}/timeline` queries `dolt_log` and `GET /api/projects/{project_id}/graph?as_of=<commit_hash>` runs `SELECT ... FROM issues AS OF '<hash>'` and `dependencies AS OF '<hash>'` to power the interactive graph time-scrubber.
   - If a project's Dolt history has been flattened to a single commit (`len(commits) <= 1`), the API sets `"flattened": true` and the UI disables the playback controls.

---

## 2. GitHub `.beads/issues.jsonl` Ingestion

Many repositories commit `.beads/issues.jsonl` to Git without configuring GCS Dolt federation. `beads-run` can ingest those exports directly from GitHub (`github.go`) without spawning `bd` subprocesses or writing to disk.

### How It Works

1. **Canonical Project IDs (`gh:<owner>:<repo>[:<ref>]`):**
   - User inputs (`owner/repo`, `owner/repo@branch`, or `https://github.com/owner/repo/...`) are validated by `parseGitHubRepoSpec` against strict `owner`, `repo`, and `ref` regular expressions.
   - Requests use the canonical ID `gh:<owner>:<repo>` (or `gh:<owner>:<repo>:<ref>`) on the standard `/api/projects/{project_id}/...` endpoints.

2. **In-Memory JSONL Engine (`parseIssuesJSONL`):**
   - For **public unauthenticated** repositories, `githubSource` fetches `https://raw.githubusercontent.com/<owner>/<repo>/<ref>/.beads/issues.jsonl` (falling back to `issues.jsonl`), bounded by a 10 MiB `io.LimitReader` and a 10-second timeout.
   - For **authenticated** requests, `githubSource` calls the GitHub REST Contents API (`https://api.github.com/repos/<owner>/<repo>/contents/.beads/issues.jsonl`) with `Accept: application/vnd.github.raw+json` and `Authorization: Bearer <token>`.
   - `parseIssuesJSONL` parses each JSONL row in memory, synthesizes `parent` fields from `parent-child` dependencies, computes reverse `dependents[]` for the issue inspector, calculates epic completion rollups, and feeds `buildIssueGraph` (`graph.go`).
   - Parsed snapshots are cached in a bounded in-memory LRU (`maxCachedGHRepos = 64`) for `PULL_INTERVAL` (default `30s`). `POST /api/projects/gh:<owner>:<repo>/sync` forces an immediate re-fetch from GitHub.

3. **Private Repository Security Model (`resolveAuth` & Client Token Management):**
   - **Watched-Repo Scoping (Confused Deputy Protection):** The server-wide `GITHUB_TOKEN` environment variable is **only** attached when the requested repository is in the configured `GITHUB_REPOS` allowlist. Unwatched ad-hoc repositories never use the server's token.
   - **Per-Repo / Per-Owner User Tokens (`X-GitHub-Token`):** Users can supply a fine-grained Personal Access Token (`Contents: Read-only`) in the **Open / Edit GitHub Repository** dialog.
     - Tokens are stored in a per-repo / per-owner map (`owner/repo` → `owner` → `*` fallback) in browser `sessionStorage` by default (cleared when the browser tab closes), or in `localStorage` when the user enables **Remember token on this browser**.
     - The matching token is forwarded only on requests for `gh:<owner>:<repo>` via the `X-GitHub-Token` request header and is never placed in URL query strings.
   - **Cache Key Isolation:** Snapshots fetched with a user token are keyed by `u:<sha256-prefix>:gh:<owner>:<repo>` and served with `Cache-Control: private, no-store`, ensuring one user's private repository cache can never be read by another caller.
   - **Recent GitHub Repos & Token Recovery UX (`beads-explorer.ts`):**
     - Ad-hoc GitHub repositories opened by a user are saved in `localStorage` under **Recent GitHub Repos** (with a `GitHub · Token` badge when a matching token is present).
     - When a GitHub repo is selected, the topbar shows a `Token active` / `Set token…` button to add, rotate, or clear its token in place.
     - If a recent private repo is opened in a new session after its `sessionStorage` token expired (resulting in `401`/`404`), the main view presents an inline recovery state with **Set Personal Access Token…** and **Remove from Recent** actions.

---

## 3. UI Design System (`ui/`)

`Beads Explorer` is built with **Lit 3** and the **Luminous design system (`@ghchinoy/luminous-lit` v0.17.3)**:
- **Hermetic Bundle:** Vendored as `ui/vendor/ghchinoy-luminous-lit-0.17.3.tgz` with self-hosted `Google Sans Flex` / `Google Sans Code` variable fonts (`@ghchinoy/luminous-lit/fonts.css`), Luminous light/dark/system theme tokens (`@ghchinoy/luminous-lit/theme.css`), and 147 inline SVG icons (`renderIcon`) with zero external CDN requests.
- **Responsive Shell:** Uses `LumiViewportController` to switch `<lumi-side-panel>` between desktop `split` mode and mobile `takeover` mode (`≤959.98px`).

---

## 4. Comparison of Sources

| Capability | GCS Federated (`<project-id>`) | GitHub JSONL (`gh:<owner>:<repo>`) |
| :--- | :--- | :--- |
| **Source of Truth** | Dolt database in `gs://<bucket>/<project-id>/` | `.beads/issues.jsonl` in GitHub repository |
| **Discovery** | Dynamically listed from GCS bucket prefixes | `GITHUB_REPOS` env var ("Watched") or ad-hoc UI / `?github=` URL |
| **Server Storage** | Cloned to `$WORKSPACE_DIR/<project-id>` | In-memory LRU cache (`github.go`), zero disk usage |
| **Query Engine** | `bd` CLI subprocess (`embeddeddolt`) | Native Go JSONL parser (`parseIssuesJSONL`) |
| **`POST /sync` Action** | Runs `bd sync` (pull, recompute blocked, push) | Forces fresh HTTPS fetch from GitHub |
| **Graph Time-Scrubber** | Full commit-by-commit Dolt `AS OF` replay | Snapshot at `HEAD` (`flattened: true`) |
