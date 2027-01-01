// Typed client for the beads-run HTTP API.

/** A dependency edge as embedded in `bd list --json` rows. */
export interface ListDependency {
  issue_id: string;
  depends_on_id: string;
  type: string;
}

/** A related issue as embedded in `bd show --json` output. */
export interface RelatedIssue {
  id: string;
  title: string;
  status: string;
  priority: number;
  issue_type: string;
  dependency_type?: string;
}

/** A comment on an issue as returned by `bd show --json` or `.beads/issues.jsonl`. */
export interface IssueComment {
  id?: number | string;
  issue_id?: string;
  author?: string;
  text?: string;
  body?: string;
  created_at?: string;
}

/** The fields of a bd issue that the UI uses. */
export interface Issue {
  id: string;
  title: string;
  description?: string;
  notes?: string;
  design?: string;
  acceptance_criteria?: string;
  status: string;
  priority: number;
  issue_type: string;
  assignee?: string;
  owner?: string;
  created_by?: string;
  created_at?: string;
  updated_at?: string;
  started_at?: string;
  closed_at?: string;
  close_reason?: string;
  parent?: string;
  labels?: string[];
  comment_count?: number;
}

/** A row of `bd list --json`. */
export interface ListedIssue extends Issue {
  dependencies?: ListDependency[];
}

/** The `bd show --json` record for one issue. */
export interface IssueDetails extends Issue {
  dependencies?: RelatedIssue[];
  dependents?: RelatedIssue[];
  comments?: IssueComment[];
}

/** One row of `bd epic status --json`. */
export interface EpicStatus {
  epic: Issue;
  total_children: number;
  closed_children: number;
  eligible_for_close: boolean;
}

/** Cytoscape elements returned by GET /graph. */
export interface IssueGraph {
  nodes: { data: GraphNodeData }[];
  edges: { data: GraphEdgeData }[];
}

export interface GraphNodeData {
  id: string;
  label: string;
  status: string;
  priority: number;
  issue_type: string;
  assignee?: string;
  parent?: string;
  labels?: string[];
}

export interface GraphEdgeData {
  id: string;
  source: string;
  target: string;
  type: string;
}

export interface ProjectCommit {
  hash: string;
  message: string;
  committer: string;
  date: string;
}

export interface ProjectTimeline {
  flattened: boolean;
  total_commits: number;
  commits: ProjectCommit[];
}

/** bd's JSON envelope (BD_JSON_ENVELOPE=1). */
interface Envelope<T> {
  data: T;
  schema_version?: number;
}

/** Machine-readable error codes returned by beads-run for actionable failures. */
export type SchemaErrorCode = 'schema_migration_required' | 'schema_version_mismatch';

/** Structured HTTP error returned by the beads-run API. */
export class ApiError extends Error {
  readonly status: number;
  readonly detail: string;
  readonly code?: string;
  readonly hint?: string;
  readonly remediation?: string;

  constructor(
    message: string,
    options: {
      status: number;
      detail: string;
      code?: string;
      hint?: string;
      remediation?: string;
    },
  ) {
    super(message);
    this.name = 'ApiError';
    this.status = options.status;
    this.detail = options.detail;
    this.code = options.code;
    this.hint = options.hint;
    this.remediation = options.remediation;
  }
}

export function isSchemaApiError(err: unknown): err is ApiError {
  return (
    err instanceof ApiError &&
    (err.code === 'schema_migration_required' || err.code === 'schema_version_mismatch')
  );
}

/** Formats an API or generic error into a concise human-readable message. */
export function formatApiError(err: unknown): string {
  if (isSchemaApiError(err)) {
    const parts = [err.detail];
    if (err.hint) parts.push(err.hint);
    if (err.remediation) parts.push(`Remediation: ${err.remediation}`);
    return parts.join(' ');
  }
  return err instanceof Error ? err.message : String(err);
}

async function getJSONWithResponse<T>(path: string, init?: RequestInit): Promise<{ data: T; response: Response }> {
  const response = await fetch(path, init);
  if (!response.ok) {
    let message = `${response.status} ${response.statusText}`;
    let detail = response.statusText || `HTTP ${response.status}`;
    let code: string | undefined;
    let hint: string | undefined;
    let remediation: string | undefined;
    try {
      const body = await response.json();
      if (typeof body?.error === 'string' && body.error) {
        detail = body.error;
        message = `${response.status}: ${body.error}`;
      }
      if (typeof body?.code === 'string' && body.code) code = body.code;
      if (typeof body?.hint === 'string' && body.hint) hint = body.hint;
      if (typeof body?.remediation === 'string' && body.remediation) {
        remediation = body.remediation;
      }
    } catch {
      // Non-JSON error body; keep the status line.
    }
    throw new ApiError(message, { status: response.status, detail, code, hint, remediation });
  }
  return { data: (await response.json()) as T, response };
}

async function getJSON<T>(path: string, init?: RequestInit): Promise<T> {
  const { data } = await getJSONWithResponse<T>(path, init);
  return data;
}

export interface ProjectCatalogResponse {
  projects: string[];
  github_projects: string[];
}

const GH_OWNER_RE = /^[A-Za-z0-9][A-Za-z0-9-]{0,38}$/;
const GH_REPO_RE = /^[A-Za-z0-9._-]{1,100}$/;
const GH_REF_RE = /^[A-Za-z0-9._-]{1,128}$/;
const GH_SESSION_TOKEN_KEY = 'beads-run-gh-session-token';
const GH_SESSION_TOKENS_KEY = 'beads-run-gh-session-tokens';
const GH_SAVED_TOKENS_KEY = 'beads-run-gh-saved-tokens';

export interface GitHubTokenEntry {
  token: string;
  remembered: boolean;
}

/** Normalizes `gh:Owner:Repo[:ref]` to lowercase `owner/repo`. */
export function githubRepoKey(projectId: string): string {
  if (!isGitHubProjectId(projectId)) return '';
  const parts = projectId.slice(3).split(':');
  if (parts.length < 2) return '';
  return `${parts[0].toLowerCase()}/${parts[1].toLowerCase()}`;
}

function readTokenMap(storage: Storage, key: string): Record<string, string> {
  try {
    const raw = storage.getItem(key);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {};
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(parsed)) {
      if (typeof v === 'string' && v.trim()) {
        out[k] = v.trim();
      }
    }
    return out;
  } catch {
    return {};
  }
}

function writeTokenMap(storage: Storage, key: string, map: Record<string, string>): void {
  try {
    if (Object.keys(map).length === 0) {
      storage.removeItem(key);
    } else {
      storage.setItem(key, JSON.stringify(map));
    }
  } catch {
    // Ignore storage errors in restricted environments.
  }
}

export function getGitHubTokenEntry(projectId?: string): GitHubTokenEntry {
  const repoKey = projectId ? githubRepoKey(projectId) : '';
  const ownerPrefix = repoKey ? `${repoKey.split('/')[0]}/*` : '';

  try {
    const sessionMap = readTokenMap(sessionStorage, GH_SESSION_TOKENS_KEY);
    if (repoKey && sessionMap[repoKey]) {
      return { token: sessionMap[repoKey], remembered: false };
    }
    if (ownerPrefix && sessionMap[ownerPrefix]) {
      return { token: sessionMap[ownerPrefix], remembered: false };
    }

    const savedMap = readTokenMap(localStorage, GH_SAVED_TOKENS_KEY);
    if (repoKey && savedMap[repoKey]) {
      return { token: savedMap[repoKey], remembered: true };
    }
    if (ownerPrefix && savedMap[ownerPrefix]) {
      return { token: savedMap[ownerPrefix], remembered: true };
    }

    if (sessionMap['*']) {
      return { token: sessionMap['*'], remembered: false };
    }
    if (savedMap['*']) {
      return { token: savedMap['*'], remembered: true };
    }
    const legacy = sessionStorage.getItem(GH_SESSION_TOKEN_KEY)?.trim() ?? '';
    if (legacy) {
      return { token: legacy, remembered: false };
    }
  } catch {
    // Ignore storage access errors.
  }
  return { token: '', remembered: false };
}

export function getGitHubToken(projectId?: string): string {
  return getGitHubTokenEntry(projectId).token;
}

export function hasGitHubToken(projectId: string): boolean {
  return Boolean(getGitHubToken(projectId));
}

export function setGitHubTokenForProject(projectId: string, token: string, remember = false): void {
  const repoKey = githubRepoKey(projectId) || '*';
  const trimmed = token.trim();
  try {
    const sessionMap = readTokenMap(sessionStorage, GH_SESSION_TOKENS_KEY);
    const savedMap = readTokenMap(localStorage, GH_SAVED_TOKENS_KEY);
    delete sessionMap[repoKey];
    delete savedMap[repoKey];
    if (trimmed) {
      if (remember) {
        savedMap[repoKey] = trimmed;
      } else {
        sessionMap[repoKey] = trimmed;
      }
    }
    writeTokenMap(sessionStorage, GH_SESSION_TOKENS_KEY, sessionMap);
    writeTokenMap(localStorage, GH_SAVED_TOKENS_KEY, savedMap);
  } catch {
    // Ignore storage errors.
  }
}

function projectRequestInit(projectId: string, init?: RequestInit): RequestInit | undefined {
  if (!isGitHubProjectId(projectId)) return init;
  const token = getGitHubToken(projectId);
  if (!token) return init;
  const headers = new Headers(init?.headers);
  headers.set('X-GitHub-Token', token);
  return { ...init, headers };
}

export function isGitHubProjectId(projectId: string): boolean {
  return projectId.startsWith('gh:');
}

export function formatProjectLabel(projectId: string): string {
  if (!isGitHubProjectId(projectId)) return projectId;
  const parts = projectId.slice(3).split(':');
  if (parts.length < 2) return projectId;
  const [owner, repo, ref] = parts;
  return ref && ref !== 'HEAD' ? `${owner}/${repo}@${ref}` : `${owner}/${repo}`;
}

/**
 * Parses a GitHub repo reference (`owner/repo`, `owner/repo@ref`,
 * `https://github.com/owner/repo`, or `gh:owner:repo`) into a canonical
 * `gh:owner:repo[:ref]` project ID, or returns null if invalid.
 */
export function parseGitHubInput(raw: string): string | null {
  let s = raw.trim();
  if (!s) return null;

  let owner = '';
  let repo = '';
  let ref = '';

  if (s.startsWith('gh:')) {
    const parts = s.slice(3).split(':');
    if (parts.length < 2 || parts.length > 3) return null;
    owner = parts[0];
    repo = parts[1];
    ref = parts[2] ?? '';
  } else {
    s = s
      .replace(/^https?:\/\//i, '')
      .replace(/^(www\.)?github\.com\//i, '')
      .replace(/^\/+|\/+$/g, '');

    const atIdx = s.indexOf('@');
    if (atIdx !== -1) {
      ref = s.slice(atIdx + 1);
      s = s.slice(0, atIdx);
    }

    const segs = s.split('/');
    if (segs.length < 2) return null;
    owner = segs[0];
    repo = segs[1].replace(/\.git$/i, '');
    if (segs.length >= 4 && (segs[2] === 'tree' || segs[2] === 'blob') && !ref) {
      ref = segs[3];
    }
  }

  if (!GH_OWNER_RE.test(owner)) return null;
  if (!GH_REPO_RE.test(repo) || repo === '.' || repo === '..') return null;
  if (ref && ref !== 'HEAD') {
    if (!GH_REF_RE.test(ref) || ref === '.' || ref === '..') return null;
    return `gh:${owner}:${repo}:${ref}`;
  }
  return `gh:${owner}:${repo}`;
}

function projectPath(projectId: string, suffix: string): string {
  return `/api/projects/${encodeURIComponent(projectId)}/${suffix}`;
}

export interface ServiceCapabilities {
  gcs_federated: boolean;
  github_jsonl: boolean;
  dolt_time_travel: boolean;
  mcp_http: boolean;
}

export interface ServiceInfo {
  service: string;
  version: string;
  bd_version?: string;
  dolt_version?: string;
  base_gcs_uri: string;
  federated_remote_template: string;
  onboarding_command: string;
  capabilities: ServiceCapabilities;
}

export async function fetchServiceInfo(): Promise<ServiceInfo> {
  return getJSON<ServiceInfo>('/api/info');
}

export interface HealthResponse {
  status: string;
  version?: string;
}

export async function fetchHealth(): Promise<HealthResponse> {
  return getJSON<HealthResponse>('/healthz');
}

export async function fetchProjectCatalog(refresh = false): Promise<ProjectCatalogResponse> {
  const path = refresh ? '/api/projects?refresh=1' : '/api/projects';
  const body = await getJSON<{
    projects?: string[] | null;
    github_projects?: string[] | null;
  }>(path);
  return {
    projects: body.projects ?? [],
    github_projects: body.github_projects ?? [],
  };
}

export async function fetchProjects(refresh = false): Promise<string[]> {
  const catalog = await fetchProjectCatalog(refresh);
  return catalog.projects;
}

export interface ProjectIssuesResult {
  issues: ListedIssue[];
  schemaDrift: boolean;
}

export async function fetchProjectIssues(projectId: string, all: boolean): Promise<ProjectIssuesResult> {
  const { data: env, response } = await getJSONWithResponse<Envelope<ListedIssue[] | null>>(
    projectPath(projectId, all ? 'issues/all' : 'issues'),
    projectRequestInit(projectId),
  );
  return {
    issues: env.data ?? [],
    schemaDrift: response.headers.get('X-Beads-Schema-Drift') === 'true',
  };
}

export async function fetchIssues(projectId: string, all: boolean): Promise<ListedIssue[]> {
  const { issues } = await fetchProjectIssues(projectId, all);
  return issues;
}

export async function fetchIssue(projectId: string, issueId: string): Promise<IssueDetails | null> {
  const env = await getJSON<Envelope<IssueDetails[] | null>>(
    projectPath(projectId, `issues/${encodeURIComponent(issueId)}`),
    projectRequestInit(projectId),
  );
  // bd show returns an array of matching issues.
  return env.data?.[0] ?? null;
}

export async function fetchGraph(projectId: string, all: boolean, asOf?: string): Promise<IssueGraph> {
  const params = new URLSearchParams();
  if (all) params.set('all', 'true');
  if (asOf) params.set('as_of', asOf);
  const q = params.toString();
  return getJSON<IssueGraph>(
    projectPath(projectId, `graph${q ? `?${q}` : ''}`),
    projectRequestInit(projectId),
  );
}

export async function fetchTimeline(projectId: string): Promise<ProjectTimeline> {
  return getJSON<ProjectTimeline>(
    projectPath(projectId, 'timeline'),
    projectRequestInit(projectId),
  );
}

export async function fetchEpics(projectId: string): Promise<EpicStatus[]> {
  const env = await getJSON<Envelope<EpicStatus[] | null>>(
    projectPath(projectId, 'epics'),
    projectRequestInit(projectId),
  );
  return env.data ?? [];
}

export async function syncProject(projectId: string): Promise<void> {
  await getJSON<unknown>(
    projectPath(projectId, 'sync'),
    projectRequestInit(projectId, { method: 'POST' }),
  );
}
