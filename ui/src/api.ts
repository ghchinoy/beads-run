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

/** The fields of a bd issue that the UI uses. */
export interface Issue {
  id: string;
  title: string;
  description?: string;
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
}

/** A row of `bd list --json`. */
export interface ListedIssue extends Issue {
  dependencies?: ListDependency[];
}

/** The `bd show --json` record for one issue. */
export interface IssueDetails extends Issue {
  dependencies?: RelatedIssue[];
  dependents?: RelatedIssue[];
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

async function getJSON<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(path, init);
  if (!response.ok) {
    let message = `${response.status} ${response.statusText}`;
    try {
      const body = await response.json();
      if (body?.error) message = `${response.status}: ${body.error}`;
    } catch {
      // Non-JSON error body; keep the status line.
    }
    throw new Error(message);
  }
  return response.json() as Promise<T>;
}

function projectPath(projectId: string, suffix: string): string {
  return `/api/projects/${encodeURIComponent(projectId)}/${suffix}`;
}

export async function fetchProjects(): Promise<string[]> {
  const body = await getJSON<{ projects: string[] | null }>('/api/projects');
  return body.projects ?? [];
}

export async function fetchIssues(projectId: string, all: boolean): Promise<ListedIssue[]> {
  const env = await getJSON<Envelope<ListedIssue[] | null>>(
    projectPath(projectId, all ? 'issues/all' : 'issues'),
  );
  return env.data ?? [];
}

export async function fetchIssue(projectId: string, issueId: string): Promise<IssueDetails | null> {
  const env = await getJSON<Envelope<IssueDetails[] | null>>(
    projectPath(projectId, `issues/${encodeURIComponent(issueId)}`),
  );
  // bd show returns an array of matching issues.
  return env.data?.[0] ?? null;
}

export async function fetchGraph(projectId: string, all: boolean, asOf?: string): Promise<IssueGraph> {
  const params = new URLSearchParams();
  if (all) params.set('all', 'true');
  if (asOf) params.set('as_of', asOf);
  const q = params.toString();
  return getJSON<IssueGraph>(projectPath(projectId, `graph${q ? `?${q}` : ''}`));
}

export async function fetchTimeline(projectId: string): Promise<ProjectTimeline> {
  return getJSON<ProjectTimeline>(projectPath(projectId, 'timeline'));
}

export async function fetchEpics(projectId: string): Promise<EpicStatus[]> {
  const env = await getJSON<Envelope<EpicStatus[] | null>>(projectPath(projectId, 'epics'));
  return env.data ?? [];
}

export async function syncProject(projectId: string): Promise<void> {
  await getJSON<unknown>(projectPath(projectId, 'sync'), { method: 'POST' });
}
