# Agent Instructions

This project uses **bd** (beads) for issue tracking. Run `bd prime` for full workflow context.

> **Architecture in one line:** Issues live in a local Dolt database
> (`.beads/dolt/`); cross-machine and Cloud Run sync uses `bd sync` against a
> federated GCS bucket remote (`gs://<beads-bucket>/<project-id>`
> configured as `origin`) — separate from `refs/heads/*` where your code lives.
> `.beads/issues.jsonl` is a passive export, not the wire protocol.
>
> See [docs/architecture.md](docs/architecture.md) for how `beads-run` discovers
> and serves projects, [docs/onboarding.md](docs/onboarding.md) for bucket
> federation setup, and
> [SYNC_CONCEPTS.md](https://github.com/gastownhall/beads/blob/main/docs/SYNC_CONCEPTS.md)
> for general anti-patterns (don't treat JSONL as the source of truth; don't
> `bd import` during normal operation).

## Service & UI Architecture Notes

- **Dual Project Sources (`docs/architecture.md`):**
  1. **GCS Federated Projects (`<project-id>`):** Dynamically discovered by listing immediate sub-prefixes under `BASE_GCS_URI` (`gcs.go`), lazily cloned on first request via `bd init --remote` (`workspace.go`), and supports Dolt `AS OF` historical graph replay (`server.go`).
  2. **GitHub `.beads/issues.jsonl` Projects (`gh:<owner>:<repo>[:<ref>]`):** Configured via `GITHUB_REPOS` ("Watched") or opened ad-hoc via the UI/URL (`?github=owner/repo`). Fetched over HTTPS and parsed purely in Go memory (`github.go`) without invoking `bd` subprocesses or touching disk.
- **Private GitHub Repo Security (`github.go`):**
  - Authenticated GitHub fetches use the REST Contents API (`Accept: application/vnd.github.raw+json`).
  - The server-wide `GITHUB_TOKEN` is strictly scoped to repositories in `GITHUB_REPOS` (preventing Confused Deputy probing of arbitrary private repos).
  - Ad-hoc private repos use a per-user `X-GitHub-Token` header with SHA-256-isolated in-memory cache keys (`u:<hash>:gh:<owner>:<repo>`) and `Cache-Control: private, no-store`.
- **UI Design System (`ui/`):**
  - Built with Lit 3 and **Lustrous (`@ghchinoy/lustrous-lit`)**, vendored as a local tarball in `ui/vendor/ghchinoy-lustrous-lit-*.tgz` (and copied into the Docker build stage before `npm ci` in `Dockerfile`). When upgrading Lustrous, pack the updated `.tgz` into `ui/vendor/` and update `ui/package.json`.
- **Architecture Diagrams (`docs/architecture.dot`):**
  - Rendered in light mode (`docs/architecture-light.webp`) via `make diagram` using `../graphviz-style/theme/luminous.gvpr -a light`. Never commit `*.png` or `*.svg` previews.
- **Public Governance & Dependabot (`.github/`):**
  - Repository is **Issues-Only** (`CONTRIBUTING.md`, `.github/workflows/close-external-prs.yml`). Only `OWNER`, `MEMBER`, `COLLABORATOR`, `dependabot[bot]`, and `github-actions[bot]` may keep PRs open.
  - `.github/dependabot.yml` groups weekly minor/patch bumps across `gomod`, `npm` (`/ui`), `docker`, and `github-actions`, holding `semver-major` updates for deliberate review.
- **Deployment Config (`.env`):**
  - `scripts/deploy.sh` reads `PROJECT_ID`, `BASE_GCS_URI`, `USE_IAP`, and `IAP_GROUP` from a gitignored `.env` file (template in `.env.example`) and fails fast if required variables are missing.
- **Go Unit Testing (`*_test.go`):**
  - Follow `go-readability` table-driven test conventions (`cmp.Diff`, `got`/`want`) and prefer `http.RoundTripper` fakes (`roundTripFunc`) over `httptest.NewServer` so tests pass inside network-isolated sandboxes without binding `127.0.0.1`.

## Quick Reference

```bash
bd ready              # Find available work
bd show <id>          # View issue details
bd update <id> --claim  # Claim work atomically
bd close <id>         # Complete work
bd sync               # Pull, recompute blocked flags, and push to GCS remote
```

## Non-Interactive Shell Commands

**ALWAYS use non-interactive flags** with file operations to avoid hanging on confirmation prompts.

Shell commands like `cp`, `mv`, and `rm` may be aliased to include `-i` (interactive) mode on some systems, causing the agent to hang indefinitely waiting for y/n input.

**Use these forms instead:**
```bash
# Force overwrite without prompting
cp -f source dest           # NOT: cp source dest
mv -f source dest           # NOT: mv source dest
rm -f file                  # NOT: rm file

# For recursive operations
rm -rf directory            # NOT: rm -r directory
cp -rf source dest          # NOT: cp -r source dest
```

**Other commands that may prompt:**
- `scp` - use `-o BatchMode=yes` for non-interactive
- `ssh` - use `-o BatchMode=yes` to fail instead of prompting
- `apt-get` - use `-y` flag
- `brew` - use `HOMEBREW_NO_AUTO_UPDATE=1` env var
- `bd doctor --fix` - always pass `--yes` (`bd doctor --fix --yes`) to skip interactive confirmation
- `bd migrate` - pass `--force` (`bd migrate --force`) when designated to apply schema migrations on a remote-backed database
- `bd close` - when closing issues claimed by another actor in scripts, set `BEADS_ACTOR` to match the assignee or pass `--force`

<!-- BEGIN BEADS INTEGRATION v:1 profile:minimal hash:7510c1e2 -->
## Beads Issue Tracker

This project uses **bd (beads)** for issue tracking. Run `bd prime` to see full workflow context and commands.

### Quick Reference

```bash
bd ready              # Find available work
bd show <id>          # View issue details
bd update <id> --claim  # Claim work
bd close <id>         # Complete work
bd sync               # Sync Dolt database with GCS remote
```

### Rules

- Use `bd` for ALL task tracking — do NOT use TodoWrite, TaskCreate, or markdown TODO lists
- Run `bd prime` for detailed command reference and session close protocol
- Use `bd remember` for persistent knowledge — do NOT use MEMORY.md files

**Architecture in one line:** issues live in a local Dolt DB; sync uses `bd sync` against the GCS bucket remote (`origin`); `.beads/issues.jsonl` is a passive export. See `docs/onboarding.md` and https://github.com/gastownhall/beads/blob/main/docs/SYNC_CONCEPTS.md for details and anti-patterns.

## Session Completion

**When ending a work session**, you MUST complete ALL steps below. Work is NOT complete until `git push` succeeds.

**MANDATORY WORKFLOW:**

1. **File issues for remaining work** - Create issues for anything that needs follow-up
2. **Run quality gates** (if code changed) - `make check` and `make build`
3. **Update issue status** - Close finished work, update in-progress items, and export `.beads/issues.jsonl` (`bd export -o .beads/issues.jsonl`)
4. **PUSH TO REMOTE** - This is MANDATORY:
   ```bash
   git pull --rebase
   bd sync
   git push
   git status  # MUST show "up to date with origin"
   ```
5. **Clean up** - Clear stashes, prune remote branches
6. **Verify** - All changes committed AND pushed, and `bd doctor` shows 0 errors
   - If `bd sync` pulls a remote commit from another clone that causes `bd doctor` to report `Repo Fingerprint` or `Clone-Local FKs`, repair with:
     ```bash
     bd migrate --update-repo-id --yes && bd doctor --fix --yes && (bd vc commit -m "update repo_id metadata" || true) && bd dolt push --no-adopt
     ```
7. **Hand off** - Provide context for next session

**CRITICAL RULES:**
- Work is NOT complete until `git push` succeeds
- NEVER stop before pushing - that leaves work stranded locally
- NEVER say "ready to push when you are" - YOU must push
- If push fails, resolve and retry until it succeeds
<!-- END BEADS INTEGRATION -->
