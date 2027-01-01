# Onboarding a Project to Beads Run

This guide is for teams whose beads (`bd`) project is **not yet federated**, so
its issues live only in a local `.beads/` database. When you finish, the
project will appear in the Beads Explorer and the API at
`/api/projects/<project-id>/...`.

> **TL;DR** — from the project root, on the machine that owns its `.beads/`:
>
> ```bash
> export BASE_GCS_URI=gs://<bucket>/<prefix>   # same value the service uses
> DRY_RUN=1 /path/to/beads-run/scripts/onboard_project.sh   # preview
> /path/to/beads-run/scripts/onboard_project.sh             # do it
> ```
>
> Then run `bd sync` regularly (see [Keep it in sync](#5-keep-it-in-sync)).

## How it works

```
 your machine                          GCS bucket                         Cloud Run
┌──────────────┐   bd dolt push     ┌───────────────────────────┐  bd init   ┌────────────┐
│ .beads/dolt  │ ─────────────────► │ $BASE_GCS_URI/<project-id> │ ─────────► │ beads-run  │
│  (replica)   │ ◄───────────────── │   (a Dolt remote)          │  --remote  │  (replica) │
└──────────────┘   bd sync          └───────────────────────────┘  + pulls    └────────────┘
```

- **Federation** means your project's Dolt database has a *remote*, the same
  way a git repo has an `origin`. beads-run expects one remote per project at
  `$BASE_GCS_URI/<project-id>`.
- The service **lists the bucket** to discover projects. Any sub-path that
  holds a Dolt database is a project, and the sub-path name is the project
  ID.
- On first request the service clones the project with
  `bd init --remote <url>`. After that it pulls at most every 30s
  (`PULL_INTERVAL`). Its copy is disposable; the bucket is the shared copy.
- The service **never creates projects**. Unknown project IDs return `404`.
  You onboard a project by pushing it to the bucket.
- This is separate from git. Your code stays in `refs/heads/*`, and
  `.beads/issues.jsonl` is just an export. Do not use `bd import`/`bd export`
  to sync.

## 1. Prerequisites

| Requirement | Check | Fix |
|---|---|---|
| bd ≥ 1.5.1 | `bd version` | `brew upgrade beads` or see the [bd install docs](https://github.com/steveyegge/beads) |
| `dolt` CLI (≥ 2.6.0) | `dolt version` | `brew install dolt` (bd uses it to clone remotes) |
| Google credentials (ADC) | `gcloud auth application-default print-access-token` | `gcloud auth application-default login` |
| Write access to the bucket prefix | `gcloud storage ls $BASE_GCS_URI` | Ask an admin for `roles/storage.objectAdmin` on the bucket |
| Dolt commit identity | `dolt config --global --get user.email` | `dolt config --global --add user.name "You"` and `... user.email you@example.com` |
| A healthy local database | `bd status` and `bd doctor` | See `bd doctor` output |

Missing Dolt identity is the most common first-sync failure. A pull creates a
merge commit, and Dolt cannot author one without a name and email. The
onboarding script copies your git identity into Dolt if it finds none.

**Shared `.beads/` directories (dev containers, VMs with bind mounts):** run
every step on the **host** that owns the Dolt server. Do not run them from a
container that shares the directory: starting a second Dolt server there would
take the host's write lock. This includes pushes: when Google credentials are
in the environment (`GOOGLE_APPLICATION_CREDENTIALS`), bd hands GCS
pushes and pulls to a local `dolt` process that works on `.beads/dolt` directly.

**Your git working tree doesn't matter.** Onboarding only touches the Dolt
database, so uncommitted or unpushed code changes (or a branch that is behind)
don't block it. You don't need `git pull` first; `bd sync` brings the database
up to date with its current remote.

## 2. Choose a project ID

The project ID is the bucket sub-path name and the `{project_id}` in API URLs.
It must:

- match `^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`: letters, digits, `.`, `_`,
  `-`, starting with a letter or digit;
- be **unique within the bucket**. One bucket path holds exactly one Dolt
  history, and pointing two unrelated databases at the same path corrupts
  both.

The repository directory name is a good default; the script uses it if you
don't pass an ID.

## 3. Federate

Pick the case that matches your project.

### Case A: existing beads project, no remote yet (most common)

Using the script:

```bash
cd ~/src/my-project
export BASE_GCS_URI=gs://my-bucket/beads
DRY_RUN=1 ~/src/beads-run/scripts/onboard_project.sh        # preview
~/src/beads-run/scripts/onboard_project.sh                  # or: ... my-project-id
```

By hand (this is what the script does):

```bash
cd ~/src/my-project
REMOTE=gs://my-bucket/beads/my-project

gcloud storage ls "$REMOTE/" && echo "STOP: path already in use"   # must fail
bd dolt remote add origin "$REMOTE"
bd dolt push --no-adopt
bd dolt remote list                                                # shows origin -> gs://...
gcloud storage ls "$REMOTE/"                                       # now has objects
```

Notes:

- Use **`bd dolt remote add`**, not raw `dolt remote add`. bd registers the
  remote through its store, so a running Dolt SQL server sees it immediately.
- Naming the remote **`origin`** also writes `sync.remote` to
  `.beads/config.yaml`, which lets plain `bd sync` find it. Commit that file.
- `--no-adopt` stops bd from using your *git* origin as the Dolt remote
  when it is unsure. For this setup you want the bucket.

### Case B: the project already has a Dolt remote

If `bd dolt remote list` already shows an `origin` (for example DoltHub, or
your git remote under `refs/dolt/data`), keep it and add the bucket as a second
remote:

```bash
bd dolt remote add beads-run gs://my-bucket/beads/my-project
bd dolt push --no-adopt --remote beads-run
```

The script picks the name `beads-run` automatically when `origin` is taken.

`bd sync` syncs one remote per run, so keep both current. Run `bd sync` first so
the bucket gets what `origin` has, then sync the bucket:

```bash
bd sync && bd sync --remote beads-run
```

Put that line in the project's `AGENTS.md` session-close steps wherever it
says `bd dolt push`. Example: `gemini-avatar` (origin is
`refs/dolt/data` on GitHub, `beads-run` is the bucket).

### Case C: brand-new project (no `.beads/` yet)

```bash
cd ~/src/my-project
bd init                      # creates .beads/ and the local Dolt database
bd create "First issue" -t task -p 2
# then follow Case A
```

### Case D: a teammate or second machine joining an onboarded project

Don't run onboarding again. Clone the existing database instead:

```bash
cd ~/src/my-project          # a fresh checkout with no .beads/ directory
bd init --remote gs://my-bucket/beads/my-project
bd list --status all --json | jq length    # should match the first machine
```

If the machine already has a `.beads/` you want to replace, move it aside
first. `bd init` refuses to overwrite local data unless you pass explicit
flags; see `bd help init-safety`.

## 4. Verify in Beads Run

```bash
SERVICE_URL=$(gcloud run services describe beads-run-api --region us-central1 --format='value(status.url)')
TOKEN=$(gcloud auth print-identity-token)

curl -s -H "Authorization: Bearer $TOKEN" "$SERVICE_URL/api/projects" | jq '.projects'
curl -s -H "Authorization: Bearer $TOKEN" "$SERVICE_URL/api/projects/my-project/issues" | jq '.data | length'
```

Or open `$SERVICE_URL/?project=my-project` in a browser. A newly pushed
project shows up within a few seconds; the project list is cached for at most
`PROJECT_CACHE_TTL` (1 minute).

## 5. Keep it in sync

The Explorer only shows what has reached the bucket. `bd sync` runs the full
loop: pull, check for conflicts, repair `is_blocked`, push with retry.

**At the end of each session** (add this to your `AGENTS.md` session-close
checklist):

```bash
bd sync                                  # Case A: the bucket is origin
bd sync && bd sync --remote beads-run    # Case B: git/DoltHub origin + bucket
```

**Or on a timer** (every minute is reasonable; a sync with nothing to do
changes nothing):

```cron
* * * * * cd /path/to/my-project && bd sync --json >> /tmp/bd-sync.log 2>&1
```

| `bd sync` exit code | Meaning | Action |
|---|---|---|
| 0 | Synced, or nothing to do | none |
| 1 | Transport, auth, or storage error | alert if it repeats |
| 2 | Merge conflict; nothing was pushed | **resolve manually** (below) |
| 3 | Push race or busy writer | none; the next run retries |
| 4 | Stuck working set | **operator action** |

The Explorer's **Sync** button runs the same `bd sync` on the service's copy
and reports these outcomes as HTTP 200/409/503/500.

## 6. Troubleshooting

| Symptom | Cause | Fix |
|---|---|---|
| Project not in the Explorer's list | Nothing was pushed, wrong prefix, or cache | `gcloud storage ls $BASE_GCS_URI/`; wait up to 1 minute |
| `404 unknown project` | ID typo, or the ID fails the pattern | Use the exact sub-path name |
| `bd dolt push`: remote does not exist | Added with raw `dolt remote add` | `bd dolt remote add origin <url>` |
| Pull fails on a fresh machine, no conflicts reported | No Dolt identity | Set `dolt config --global user.name/user.email` |
| Auth works in your shell but push fails (server mode) | The Dolt SQL server started before your credentials were exported | Restart it (`bd dolt stop && bd dolt start`) in a shell that has ADC |
| `403` / permission denied on push | Missing bucket IAM | `roles/storage.objectAdmin` on the bucket |
| `bd sync` exits 2 | Conflicting edits on two replicas | See below |
| `bd sync`: `cannot merge with uncommitted changes` | The Dolt working set has uncommitted writes (an agent mid-write, or batch/off auto-commit). This is about the Dolt DB, not your git tree | Wait for active writers to finish, check `bd vc status`, then `bd dolt commit -m '...'` and `bd sync`. Onboarding can still go ahead: the push sends committed history only |
| Explorer is stale | Service pulls at most every `PULL_INTERVAL` | Click **Refresh** after 30s, or **Sync** |

Resolving a conflict (inside `.beads/dolt/<database>`):

```bash
dolt sql -q 'select * from dolt_conflicts'
dolt conflicts cat issues
dolt conflicts resolve --theirs issues    # or --ours
dolt add -A && dolt commit -m 'resolve beads conflict' && dolt push origin main
```

## 7. Offboarding

Delete the bucket path. The service drops the project from its list within a
minute, and its cached copy disappears when the instance is recycled.

```bash
gcloud storage rm -r gs://my-bucket/beads/my-project
bd dolt remote remove origin   # locally, if you no longer want the remote
```

## Reference

- bd: `bd dolt --help`, `bd sync --help`, `bd init --help`
- Bucket federation upstream guide: `docs/multi-agent/bucket-federation.md` in
  the beads repository
