# `beads-run` `v0.6.0` MCP Review & Client Evaluation (`beads-run-jzy`)

**Date:** 2027-01-01  
**Target:** `beads-run` `v0.6.0` (`POST`/`GET`/`DELETE /mcp`, `go-sdk v1.9.1`, `mcpkit v0.5.0`, Go `1.27.5`)  
**Live Cloud Run Endpoint:** `https://beads-run-api-zbdmzvod2a-uc.a.run.app/mcp` (IAP-protected)

---

## 1. Executive Summary

`beads-run`'s `v0.6.0` MCP server passes end-to-end Streamable HTTP protocol, ingress hardening (`405`/`413`, `X-Accel-Buffering: no`, `Cache-Control: private, no-store`), `ToolAnnotations`, `OutputSchema`/`structuredContent`, `beads://` resources, and `IsError: true` recovery checks live on Cloud Run behind IAP.

Empirical testing across live clients and codebases surfaced **four high-value engineering findings**:
1. **MCP Contract Bug (`beads_show_issue` shape divergence + `github.go` `ready_issues`):** `beads_show_issue` returns a 1-element JSON array `[{...}]` for GCS projects (`bd show --json`) vs. a single JSON object `{...}` for GitHub JSONL projects, and both `beads_show_issue` and `beads_project_status` expose untyped `any` in `OutputSchema`.
2. **Streamable HTTP `ResourceNotFoundError` Transport Status (Resolved — Spec-Compliant):** Reading a nonexistent `beads://projects/nonexistent/issues` URI over live Cloud Run Streamable HTTP returned HTTP `400 Bad Request` (`rejected by transport: Bad Request`) with a JSON-RPC `-32602` error body. Verified in `go-sdk v1.9.1` (`mcp/shared.go:441`, `mcp/streamable.go:1189-1205`) that this is intentional MCP `2026-07-28` behavior under **SEP-2164** (`CodeResourceNotFound` unified with `-32602` `InvalidParams`) and **SEP-2575** (`InvalidParams` maps to HTTP `400` with a JSON-RPC error payload while keeping the client session alive).
3. **IAP OIDC Token Ergonomics Is the #1 Client Friction Point:** Cloud Run native IAP requires ~1h audience-scoped OIDC Bearer tokens (`--include-email --impersonate-service-account=... --audiences=...`). Static-header clients (`agy` CLI, static Workbench UI sessions) need either `gcloud run services proxy` or a dynamic token-command provider (`bearer_token_cmd`).
4. **Agent Workbench (`~/projects/workbench`) Is a Strong Official Inspector Replacement** with 5 targeted PR opportunities (IAP OIDC `bearer_token_cmd` + non-PRM `401` handling in `probe`, HTTP `429`/`413`/`405` + response header assertions, `estimateWireBytes` direction bug, `--header` flag parity, and per-call ephemeral headers).

---

## 2. Client-by-Client Empirical Friction Report

| Client | Setup Tested | Result | Empirical Findings & Friction |
| --- | --- | --- | --- |
| **Go SDK (`mcp.NewClient`) Live HTTP Smoke** | `mcp.StreamableClientTransport` against `https://beads-run-api-zbdmzvod2a-uc.a.run.app/mcp` with IAP OIDC Bearer (`--include-email`) + `X-GitHub-Token` `RoundTripper` | **PASS** (with 2 findings) | - `GET /mcp` → `405`, `X-Accel-Buffering: no`.<br>- `POST /mcp` (>4 MiB) → `413`.<br>- `Initialize`: `server=beads-run@dev`, `protocol=2026-07-28`, `instructions_len=652`. (**Finding:** Cloud Build deploys from `main` report `version: "dev"` instead of a release/commit version.)<br>- All 6 tools expose `Title`, `ReadOnlyHint` (`true` on 5, `false` on `beads_sync_project`), `hasOutputSchema=true`, and dual-emit `Content` + `StructuredContent`.<br>- `beads_show_issue` (`beads-run-v7o`) returns `notes` (`3385B`).<br>- Negative tool call (`nonexistent-project-xyz`) returns clean recoverable `IsError: true` (`unknown project "nonexistent-project-xyz"`).<br>- `beads://info`, `beads://projects`, `beads://projects/beads-run/issues` all succeed.<br>- **Finding:** `beads://projects/nonexistent-xyz/issues` returned HTTP `400 Bad Request` (`rejected by transport: Bad Request`) instead of JSON-RPC `-32002`.<br>- `X-GitHub-Token` verified `Cache-Control: private, no-store` live through Cloud Run GFE + IAP. |
| **Antigravity CLI (`agy` `1.6.7`)** | Inspected `agy mcp add --help` | **Partial (IAP friction)** | Supports `--type http` and repeatable `--header "Key: Value"`, but **static headers only** (no exec/refresh command for ~1h IAP OIDC tokens). Workaround: run `gcloud run services proxy beads-run-api --region us-central1 --project generative-bazaar-001` and register `http://127.0.0.1:8080/mcp`. |
| **OpenCode (`opencode`)** | Inspected `opencode mcp --help` | **Partial (IAP friction)** | Supports `add`, `list`, `auth`, `logout`, but `auth` targets interactive OAuth servers rather than GCP IAP OIDC service-account impersonation. Same `gcloud run services proxy` workaround applies. |
| **Agent Workbench (`~/projects/workbench`)** | Full codebase audit (`go-sdk v1.9.1`, `mcpkit v0.2.3`) as our official MCP Inspector replacement | **Strong Replacement** (5 targeted gaps) | Full programmatic CLI (`inspect`, `call`, `probe`, `scenario run`, `run`), ATIF v2.0 / OTel diagnostics, Streamable HTTP SSE wiretap, `ToolAnnotations`, `beads://` RFC 6570 template UI, and `IsError: true` separation. See **Section 5** for exact `file:line` feedback & PRs. |
| **Riptide (Web UI; no WebMCP yet)** | `riptide:browser_open` against local `http://127.0.0.1:18080/` and `/?project=beads-run` (`include_axt: true`, `webmcp_tools_mode: "full"`) | **PASS (Web UI)** / **No WebMCP** | - Confirmed `0` WebMCP tools (`navigator.modelContext` not exposed).<br>- Lit 3 + Lustrous v0.8.3 shadow DOM pierces cleanly into Riptide's AXTree: all 5 view tabs, header deployment modal button (`hasPopup: "dialog"`), project selector, `Sync remote` / `Refresh` buttons, and tooltips are accurately exposed.<br>- **Minor A11y finding:** `<lustrous-switch>` (`Include closed`) exposes `aria-labelledby="null"`.<br>- **Recommendation:** Defer a WebMCP bridge until browser-native agent workflows need direct in-page tool calls; current AXTree + `/mcp` Streamable HTTP already cover browser and CLI agents cleanly. |

---

## 3. Tool, Resource & Prompt Gap Matrix

### Current Baseline (`server.go` vs. `mcp.go`)
`server.go` exposes **12 API/health routes**; `mcp.go` exposes **6 tools**, **2 static resources** (`beads://info`, `beads://projects`), **1 resource template** (`beads://projects/{project_id}/issues`), and **0 prompts**.

| Candidate Gap | Scope / Design | Agent Triage Value | Token Cost | Recommendation |
| --- | --- | --- | --- | --- |
| **`assignee` & `limit` filters on `beads_list_issues`** | Reuse `filterReadyIssues` (`server.go:337`): add `assignee` (supports `"unassigned"`) and `limit` (`>=0`) to `mcpListIssuesInput`. | **High** — top-N unassigned ready dispatch without pulling 100+ issues. | **Low** — actively *reduces* response tokens. | **Add P1** |
| **Typed `OutputSchema` for `beads_show_issue` & `beads_project_status` (+ `7xs` parity)** | Replace `Issue: any` with typed `mcpIssueDetails` (unwrapping GCS `[{...}]` to a single object to match GitHub, typing `notes`, `design`, `acceptance_criteria`, `comments`, `comment_count`, `dependencies`, `dependents`). Fix `github.go:428` `ready_issues` calculation and add `comment_count` to `mcpIssueItem`. | **High** — fixes GCS-vs-GitHub shape bug and guarantees uniform post-`7xs` structured output. | **Low** — 0 new tools. | **Add P1** |
| **`X-Beads-Schema-Drift` & actionable `mcpToolError`** | Add optional `schema_drift?: bool` to project tool outputs and surface `bd sync` exit codes (`syncExitConflict`=2, `syncExitRetry`=3, `syncExitStuckWork`=4) instead of generic `"bd sync failed"`. | **High** — agents can diagnose schema drift / merge conflicts without guessing. | **Low** — 1 optional bool + concise error text. | **Add P1** |
| **`beads_summary` / `beads://summary`** | Mirror `GET /api/summary` (concurrent portfolio rollup across all projects, skipping cold-cloning uncached GCS workspaces, surfacing `schema_drift` & `error_code`). | **High** — single-call multi-project triage instead of N×`beads_project_status`. | **Low** — replaces N tool calls with 1. | **Add P2** |
| **`refresh` param on `beads_list_projects`** | Add `refresh?: bool` to bypass `projectCatalog` 60s TTL (matching `GET /api/projects?refresh=1` from `beads-run-10c`). | **Medium** — lets agents verify newly onboarded GCS projects immediately. | **Low** — 1 optional param. | **Add P2** |
| **`beads_epics` & `beads://projects/{id}/epics`** | Mirror `GET /api/projects/{id}/epics` (`total_children`, `closed_children`, `eligible_for_close`). | **Medium** — milestone/epic completion checks without fetching closed issues. | **Low** — compact rollup. | **Add P2** |
| **MCP Prompts (`triage-ready-work`, `onboard-project`)** | Register 2 read-only prompt templates encoding surface dispatch and GCS onboarding workflows. | **Medium** — helpful for interactive clients supporting slash prompts. | **Low** — opt-in via `prompts/list`. | **Add P2** |
| **`beads_graph`, `beads_timeline`, `beads_health`** | Cytoscape UI payloads (`graph`), raw `dolt_log` (`timeline`), or overlap with `beads-run-11x` (`check_health`). | **Low–Medium** — heavy payloads for LLMs unless summarized; fold health into `beads-run-11x`. | **High** (`graph`/`timeline` JSON). | **Defer** |

---

## 4. Skill & Instructions Assessment

**Recommendation:** **Do both** — tighten `mcpServerInstructions` in `mcp.go` (keep ≤200 words) **and** author a dedicated companion **`beads-run-mcp` skill** (in `~/projects/agent-skills`) for pre-connection and multi-repo workflow concerns that `ServerOptions.Instructions` cannot solve.

| Concern | `ServerOptions.Instructions` Sufficient? | Needs `beads-run-mcp` Skill? |
| --- | :---: | :---: |
| Project ID grammar (`<id>` vs `gh:<owner>:<repo>[:<ref>]`) & read-only boundary | **Yes** | Reinforce |
| IAP OIDC token minting/refresh (`--include-email --audiences=...`) & `gcloud run services proxy` | **No** (pre-connection) | **Yes** |
| Client config snippets (`agy`, `opencode`, `workbench`, `claude`) | **No** (pre-connection) | **Yes** |
| `X-GitHub-Token` private repo conventions (`Contents: Read-only` PAT, never in tool args) | **Partial** | **Yes** |
| `surface:*` dispatch rules + read-to-write handoff (`bd update --claim` / `bd close` / `bd sync`) | **Partial** | **Yes** |
| Schema-drift & `bd sync` conflict recovery (requires local checkout) | **Partial** | **Yes** |

---

## 5. Agent Workbench (`~/projects/workbench`) Feedback Matrix

Agent Workbench (`go-sdk v1.9.1`, `mcpkit v0.2.3`) is a **strong replacement for the official MCP Inspector**, especially for headless CI automation (`inspect`, `call`, `probe`, `scenario run`, `run`) and structured friction telemetry (ATIF v2.0 / OTel / deterministic `DiagnosticFinding` rules).

### Targeted PRs Recommended for `~/projects/workbench`

| Area | Status | Evidence (`~/projects/workbench`) | Recommended Improvement |
| --- | --- | --- | --- |
| **Cloud Run IAP OIDC (~1h TTL)** | Partial | `cmd/workbench/inspect.go:118`, `internal/config/config.go:142-148`, `internal/probe/checks.go:173` | 1. Add exec token provider (`auth.bearer_token_cmd`, e.g. `gcloud auth print-identity-token --include-email --audiences=...`) with TTL/401 refresh for long-running `workbench serve` sessions.<br>2. In `internal/probe/checks.go:173`, stop forcing `requirePRM = true` on `saw401` when `authMode == bearer` (IAP returns `401` without RFC 9728 PRM). |
| **HTTP status & header assertions (`429`/`413`/`405`)** | Partial | `cmd/workbench/call.go:31-58,623-670`, `internal/mcpclient/wiretap.go:270-285`, `internal/scenarios/runner.go:337-363` | 1. Add `response_headers` to `CallReport` and `--raw-rpc` wire frames.<br>2. Wrap all `>=400` responses (not only `401`/`403`) in `wiretap.go` so `expect_http_status` can assert `429`, `413`, and `405`.<br>3. Add `expect_response_headers` and a `raw_http` step (`--http-method GET`) to test `GET /mcp -> 405`. |
| **`estimateWireBytes` direction bug** | Bug | `cmd/workbench/call.go:522-534` vs `internal/mcpclient/wiretap.go:330,550` | `call.go` checks `f.Direction != "in"`, while `wiretap.go` emits `"response"`, causing `total_wire_bytes` on `--tool` to fall back to `text+structured`. |
| **CLI parity & `OutputSchema` validation** | Partial | `cmd/workbench/main.go:520-533,993-1001`, `cmd/workbench/inspect.go:304-370` | 1. Add `--header` flag to `workbench probe` and `workbench scenario run`.<br>2. Print `server.instructions` in `printInspectHuman`.<br>3. Validate `structuredContent` against `outputSchema` in `call` / `probe`. |
| **Per-request `X-GitHub-Token` UI** | Partial | `workbench-add-server-dialog.ts:555-680`, `workbench-inspector-panel.ts:696-749` | Allow custom headers alongside `bearer` auth in Add Server dialog, and add a per-call ephemeral header override drawer in Explorer Tools/Resources UI. |
