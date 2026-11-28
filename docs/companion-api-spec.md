# Beads Run Companion API & MCP Specification (`beads-run-gv1`)

This specification defines the programmatic REST, Streamable HTTP MCP, and UI fallback contracts for **Beads Run** so external control planes (such as **OpenSourcerer**) and AI coding harnesses (Antigravity, Claude Code, Gemini CLI) can integrate cleanly without schema drift.

---

## Security & Architectural Invariants

1. **Zero Confused-Deputy Leaks:** Server-wide `GITHUB_TOKEN` MUST remain strictly scoped to repositories explicitly listed in `GITHUB_REPOS` (never used for ad-hoc `gh:<owner>:<repo>` requests or MCP tool calls).
2. **Read-Only + Bounded Sync:** Companion endpoints and MCP tools remain read-only except for `POST /api/projects/{id}/sync` (`beads_sync_project`), which only refreshes cached state.
3. **Cloud Run IAP/IAM Native:** All new routes live under `/api/*` or `/mcp` on the existing HTTP mux, inheriting Cloud Run IAP/IAM protection and security headers (`withSecurityHeaders`) with zero separate auth layer.
4. **No Secrets in Metadata:** `/api/info` MUST NOT expose credentials, tokens, or signed URLs — only the non-secret `base_gcs_uri` prefix and CLI onboarding templates.

---

## 1. Service Discovery & Onboarding (`beads-run-gv1.1`)

### `GET /api/info`
Provides a Cloud Run GFE-safe health and service-discovery endpoint (Google Frontend intercepts `/healthz` with `404` on `*.run.app`) and gives control planes like OpenSourcerer the exact GCS federation template without hardcoding bucket URIs.

**Response (`200 OK`, `application/json`):**
```json
{
  "service": "beads-run",
  "version": "0.3.0",
  "base_gcs_uri": "gs://my-bucket/beads",
  "federated_remote_template": "gs://my-bucket/beads/<project_id>",
  "onboarding_command": "bd dolt remote add origin gs://my-bucket/beads/<project_id> && bd dolt push --no-adopt",
  "capabilities": {
    "gcs_federated": true,
    "github_jsonl": true,
    "dolt_time_travel": true,
    "mcp_http": true
  }
}
```

---

## 2. Portfolio-Wide Rollup (`beads-run-gv1.3`)

### `GET /api/summary`
Returns cached open/ready/in-progress/blocked counts across all discovered GCS-federated projects (and configured `GITHUB_REPOS`) in a single request, avoiding `1 + N` status calls from external dashboards.

**Response (`200 OK`, `application/json`):**
```json
{
  "generated_at": "2026-11-27T22:00:00Z",
  "projects": [
    {
      "id": "opensourcerer",
      "source": "gcs",
      "open": 10,
      "ready": 6,
      "in_progress": 1,
      "blocked": 3,
      "last_synced_at": "2026-11-27T21:58:12Z"
    }
  ]
}
```
* Respects `PULL_INTERVAL` / workspace cache; projects not yet cloned may report `"cached": false` or populate lazily with a bounded concurrency cap.

---

## 3. Actionable Ready-Work Filter (`beads-run-gv1.4`)

### `GET /api/projects/{project_id}/ready`
Mirrors the client-side `buildDispatchModel` logic in `ui/src/dispatch-model.ts` on the Go server so external callers can fetch unblocked actionable work directly.

**Query Parameters:**
* `surface` *(optional)*: `local-only` | `local-cloud-gated` | `gcp-api-or-cpu` | `gcp-gpu-or-tpu` | `unclassified`
* `assignee` *(optional)*: filter by assignee role (or `unassigned`)
* `limit` *(optional, int)*: cap returned items (default `0` = all)

**Classification Rules (aligned with `ui/src/dispatch-model.ts`):**
* Exclude `closed`, `deferred`, `blocked`, `in_progress`, and any `open` issue with an active (non-closed) `blocks` dependency.
* Classify `surface:*` labels (`surface:local-only` + `verify:cloud-gated` → `local-cloud-gated`; otherwise canonical `surface:<val>` or `unclassified`).
* Sort deterministically by `(priority ASC, id ASC)`.

**Response (`200 OK`, `application/json`):**
```json
{
  "schema_version": 1,
  "project_id": "opensourcerer",
  "count": 2,
  "data": [
    {
      "id": "opensourcerer-c31",
      "title": "External PR & Issue Contributions monitoring...",
      "priority": 1,
      "status": "open",
      "surface": "local-only",
      "assignee": "",
      "labels": ["surface:local-only"]
    }
  ]
}
```

---

## 4. Streamable HTTP MCP Endpoint (`beads-run-gv1.2`)

### `POST /mcp` (and `GET` / `DELETE` per Streamable HTTP spec)
Mounted via `mcp.NewStreamableHTTPHandler` from `github.com/modelcontextprotocol/go-sdk/mcp` behind existing Cloud Run IAP/IAM protection.

| Tool Name | Input Schema | Behavior |
|---|---|---|
| `beads_info` | `{}` | Returns `GET /api/info` payload (GCS URI template, capabilities) |
| `beads_list_projects` | `{}` | Returns `{"projects": [...], "github_projects": [...]}` |
| `beads_list_issues` | `{"project_id": string, "all"?: bool, "ready_only"?: bool, "surface"?: string}` | Lists open/all or ready-filtered issues for a federated or watched GitHub project |
| `beads_show_issue` | `{"project_id": string, "issue_id": string}` | Returns full issue detail with dependencies & dependents |
| `beads_project_status` | `{"project_id": string}` | Returns summary counts (`open`, `ready`, `in_progress`, `blocked`) |
| `beads_sync_project` | `{"project_id": string}` | Triggers `bd sync` (federated) or refreshes `.beads/issues.jsonl` cache |

* **Auth & Safety:** Rejects ad-hoc private GitHub repos unless an explicit per-request `X-GitHub-Token` header is supplied; never leaks server-wide `GITHUB_TOKEN`.

---

## 5. Graceful `/?github=owner/repo` 404 Fallback UX (`beads-run-gv1.5`)

When a user opens `/?github=<owner>/<repo>` (for example, via a deep-link from OpenSourcerer) and `GET /api/projects/gh:<owner>:<repo>/issues` returns `404`:
1. **Federated Project Match:** Check if `<repo>` (the repository short name) already exists in `/api/projects` (`projects` list). If so, show a prominent 1-click **"Open federated project `<repo>` instead"** action (navigating to `/?project=<repo>`).
2. **Actionable Private / Dolt-Only Guidance:** If not federated, render a structured empty/error state explaining the two likely causes with direct actions:
   * **Private GitHub repository:** Offer the existing `X-GitHub-Token` PAT input inline.
   * **Dolt-only `.beads/` (no committed `.beads/issues.jsonl`):** Display the copyable GCS federation onboarding command from `/api/info` (`bd dolt remote add origin gs://.../<repo> && bd dolt push`).

---

## 6. Cloud Run IAP Programmatic Caller Ergonomics (`beads-run-gv1.6`)

To let local developer tools (OpenSourcerer, `curl`, MCP clients) call an IAP-protected Cloud Run `beads-run` service without static keys:
1. Document (and optionally wire in `scripts/deploy.sh` when `CALLER_SA` and `DEPLOY_USER` are set) granting `roles/iam.serviceAccountTokenCreator`:
   ```bash
   gcloud iam service-accounts add-iam-policy-binding "${CALLER_SA}" \
     --project="${PROJECT_ID}" \
     --member="user:${DEPLOY_USER}" \
     --role="roles/iam.serviceAccountTokenCreator"
   ```
2. Document verifying programmatic access with an audience-scoped identity token (use the **IAP OAuth Client ID** as `--audiences` for custom OAuth IAP on non-org projects, or `${SERVICE_URL}` for direct Cloud Run IAM):
   ```bash
   TOKEN=$(gcloud auth print-identity-token \
     --impersonate-service-account="${CALLER_SA}" \
     --audiences="${IAP_CLIENT_ID_OR_SERVICE_URL}")
   curl -s -H "Authorization: Bearer ${TOKEN}" "${SERVICE_URL}/api/info" | jq .
   ```
