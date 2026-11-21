// Pure data model for the Dispatch view: execution-surface classification,
// client-side READY/BLOCKED readiness, Role x Surface summary matrix,
// filtering, deterministic sorting, and POSIX-safe bd command formatting.

import type { ListedIssue } from './api.ts';

export const DEFAULT_NAMESPACE = 'surface';
export const UNASSIGNED_ROLE = 'unassigned';
export const UNCLASSIFIED_BUCKET = 'unclassified';

export type DispatchState = 'in_progress' | 'ready' | 'blocked' | 'deferred';

export interface SurfaceColumn {
  /** Stable key used in filters and URL query params (e.g. "local-only"). */
  id: string;
  /** Human-readable display label. */
  label: string;
  /** Short label for badges and compact matrix headers. */
  shortLabel: string;
  /** Concrete bd --label filter value when one maps cleanly, or "". */
  bdLabel: string;
  /** Semantic badge tone. */
  tone: 'positive' | 'warning' | 'accent' | 'error' | 'default';
  /** Sort rank (lower appears first). */
  rank: number;
}

export interface DispatchItem {
  issue: ListedIssue;
  role: string;
  surfaceId: string;
  surfaceLabel: string;
  surfaceTone: SurfaceColumn['tone'];
  surfaceRank: number;
  cloudGatedVerify: boolean;
  state: DispatchState;
  activeBlockers: string[];
  parentTitle: string;
}

export interface MatrixCell {
  total: number;
  ready: number;
  inProgress: number;
  blocked: number;
}

export interface RoleMatrixRow {
  role: string;
  cells: Record<string, MatrixCell>;
  total: MatrixCell;
}

export interface RoleLane {
  role: string;
  items: DispatchItem[];
  readyCount: number;
  inProgressCount: number;
  blockedCount: number;
}

export interface DispatchFilter {
  role: string;
  surface: string;
  readyOnly: boolean;
  namespace: string;
  query: string;
}

export const EMPTY_DISPATCH_FILTER: DispatchFilter = {
  role: '',
  surface: '',
  readyOnly: false,
  namespace: DEFAULT_NAMESPACE,
  query: '',
};

/** Well-known execution-surface buckets under the default `surface:` namespace. */
const CANONICAL_SURFACE_COLUMNS: SurfaceColumn[] = [
  {
    id: 'local-only',
    label: 'Local-Only',
    shortLabel: 'Local-Only',
    bdLabel: 'surface:local-only',
    tone: 'positive',
    rank: 0,
  },
  {
    id: 'local-cloud-gated',
    label: 'Local PR → Cloud-Gated Verify',
    shortLabel: 'Local → Cloud Verify',
    bdLabel: 'verify:cloud-gated',
    tone: 'warning',
    rank: 1,
  },
  {
    id: 'gcp-api-or-cpu',
    label: 'GCP API / CPU',
    shortLabel: 'GCP API/CPU',
    bdLabel: 'surface:gcp-api-or-cpu',
    tone: 'accent',
    rank: 2,
  },
  {
    id: 'gcp-gpu-or-tpu',
    label: 'GCP GPU / TPU',
    shortLabel: 'GCP GPU/TPU',
    bdLabel: 'surface:gcp-gpu-or-tpu',
    tone: 'error',
    rank: 3,
  },
];

const UNCLASSIFIED_COLUMN: SurfaceColumn = {
  id: UNCLASSIFIED_BUCKET,
  label: 'Unclassified',
  shortLabel: 'Unclassified',
  bdLabel: '',
  tone: 'default',
  rank: 999,
};

const STATE_RANK: Record<DispatchState, number> = {
  in_progress: 0,
  ready: 1,
  blocked: 2,
  deferred: 3,
};

const CANONICAL_BY_ID = new Map(CANONICAL_SURFACE_COLUMNS.map((c) => [c.id, c]));

/** Extracts all `key:value` label namespaces found across issues, keeping `surface` first. */
export function discoverNamespaces(issues: ListedIssue[]): string[] {
  const found = new Set<string>([DEFAULT_NAMESPACE]);
  for (const issue of issues) {
    if (issue.status === 'closed') continue;
    for (const raw of issue.labels ?? []) {
      const idx = raw.indexOf(':');
      if (idx > 0 && idx < raw.length - 1) {
        found.add(raw.slice(0, idx).toLowerCase());
      }
    }
  }
  const rest = [...found].filter((ns) => ns !== DEFAULT_NAMESPACE).sort((a, b) => a.localeCompare(b));
  return [DEFAULT_NAMESPACE, ...rest];
}

function classifyIssueBucket(
  labels: readonly string[] | undefined,
  namespace: string,
): { column: SurfaceColumn; cloudGatedVerify: boolean } {
  const normalized = (labels ?? []).map((l) => l.trim().toLowerCase()).filter(Boolean);
  const cloudGatedVerify = normalized.includes('verify:cloud-gated');
  const prefix = `${namespace.toLowerCase()}:`;
  const values = normalized.filter((l) => l.startsWith(prefix)).map((l) => l.slice(prefix.length));

  if (namespace.toLowerCase() === DEFAULT_NAMESPACE) {
    if (values.includes('local-only')) {
      const col = CANONICAL_BY_ID.get(cloudGatedVerify ? 'local-cloud-gated' : 'local-only')!;
      return { column: col, cloudGatedVerify };
    }
    for (const col of CANONICAL_SURFACE_COLUMNS) {
      if (values.includes(col.id)) {
        return { column: col, cloudGatedVerify };
      }
    }
    if (values.length > 0) {
      const val = values[0];
      return {
        column: {
          id: val,
          label: `${namespace}:${val}`,
          shortLabel: val,
          bdLabel: `${namespace}:${val}`,
          tone: 'accent',
          rank: 50,
        },
        cloudGatedVerify,
      };
    }
    if (cloudGatedVerify) {
      return { column: CANONICAL_BY_ID.get('local-cloud-gated')!, cloudGatedVerify: true };
    }
    return { column: UNCLASSIFIED_COLUMN, cloudGatedVerify: false };
  }

  if (values.length > 0) {
    const val = values[0];
    return {
      column: {
        id: val,
        label: val,
        shortLabel: val,
        bdLabel: `${namespace}:${val}`,
        tone: 'accent',
        rank: 10,
      },
      cloudGatedVerify,
    };
  }
  return { column: UNCLASSIFIED_COLUMN, cloudGatedVerify };
}

/**
 * Classifies active (non-closed) issues into DispatchItems with client-side
 * READY/BLOCKED computation from `blocks` dependencies.
 */
export function buildDispatchModel(
  issues: ListedIssue[],
  namespace = DEFAULT_NAMESPACE,
): {
  items: DispatchItem[];
  columns: SurfaceColumn[];
  roles: string[];
  matrix: RoleMatrixRow[];
  closedExcludedCount: number;
} {
  const active = issues.filter((i) => i.status !== 'closed');
  const closedExcludedCount = issues.length - active.length;
  const activeIds = new Set(active.map((i) => i.id));
  const titleById = new Map(issues.map((i) => [i.id, i.title]));

  const columnMap = new Map<string, SurfaceColumn>();
  const items: DispatchItem[] = [];

  for (const issue of active) {
    const role = issue.assignee?.trim() || UNASSIGNED_ROLE;
    const { column, cloudGatedVerify } = classifyIssueBucket(issue.labels, namespace);
    if (!columnMap.has(column.id)) {
      columnMap.set(column.id, column);
    }

    const activeBlockers: string[] = [];
    for (const dep of issue.dependencies ?? []) {
      if (dep.type === 'blocks' && activeIds.has(dep.depends_on_id) && dep.depends_on_id !== issue.id) {
        if (!activeBlockers.includes(dep.depends_on_id)) {
          activeBlockers.push(dep.depends_on_id);
        }
      }
    }
    activeBlockers.sort((a, b) => a.localeCompare(b));

    let state: DispatchState;
    if (issue.status === 'in_progress') {
      state = 'in_progress';
    } else if (issue.status === 'deferred') {
      state = 'deferred';
    } else if (issue.status === 'blocked' || activeBlockers.length > 0) {
      state = 'blocked';
    } else {
      state = 'ready';
    }

    items.push({
      issue,
      role,
      surfaceId: column.id,
      surfaceLabel: column.shortLabel,
      surfaceTone: column.tone,
      surfaceRank: column.rank,
      cloudGatedVerify,
      state,
      activeBlockers,
      parentTitle: issue.parent ? (titleById.get(issue.parent) ?? '') : '',
    });
  }

  // Always show canonical surface columns when any surface:* label is used under the default namespace;
  // otherwise keep discovered columns so repos without surface:* labels stay uncluttered.
  const hasAnyClassified = items.some((it) => it.surfaceId !== UNCLASSIFIED_BUCKET);
  if (namespace.toLowerCase() === DEFAULT_NAMESPACE && hasAnyClassified) {
    for (const col of CANONICAL_SURFACE_COLUMNS) {
      if (!columnMap.has(col.id)) {
        columnMap.set(col.id, col);
      }
    }
  }
  const columns = [...columnMap.values()].sort(
    (a, b) => a.rank - b.rank || a.label.localeCompare(b.label),
  );

  // Sort items deterministically: surface -> state -> priority -> id.
  items.sort(
    (a, b) =>
      a.surfaceRank - b.surfaceRank ||
      a.surfaceId.localeCompare(b.surfaceId) ||
      STATE_RANK[a.state] - STATE_RANK[b.state] ||
      a.issue.priority - b.issue.priority ||
      a.issue.id.localeCompare(b.issue.id),
  );

  const roleSet = new Set(items.map((it) => it.role));
  const roles = [...roleSet].sort((a, b) => {
    if (a === UNASSIGNED_ROLE) return 1;
    if (b === UNASSIGNED_ROLE) return -1;
    return a.localeCompare(b);
  });

  const emptyCell = (): MatrixCell => ({ total: 0, ready: 0, inProgress: 0, blocked: 0 });
  const bump = (cell: MatrixCell, state: DispatchState) => {
    cell.total++;
    if (state === 'ready') cell.ready++;
    else if (state === 'in_progress') cell.inProgress++;
    else if (state === 'blocked') cell.blocked++;
  };

  const matrix: RoleMatrixRow[] = roles.map((role) => {
    const cells: Record<string, MatrixCell> = {};
    for (const col of columns) cells[col.id] = emptyCell();
    const total = emptyCell();
    for (const it of items) {
      if (it.role !== role) continue;
      bump(cells[it.surfaceId], it.state);
      bump(total, it.state);
    }
    return { role, cells, total };
  });

  return { items, columns, roles, matrix, closedExcludedCount };
}

/** Filters DispatchItems and groups them into sorted RoleLanes. */
export function filterAndGroupLanes(
  items: DispatchItem[],
  filter: DispatchFilter,
): RoleLane[] {
  const q = filter.query.trim().toLowerCase();
  const filtered = items.filter((it) => {
    if (filter.role && it.role !== filter.role) return false;
    if (filter.surface) {
      if (filter.surface === 'local-all') {
        if (it.surfaceId !== 'local-only' && it.surfaceId !== 'local-cloud-gated') return false;
      } else if (it.surfaceId !== filter.surface) {
        return false;
      }
    }
    if (filter.readyOnly && it.state !== 'ready') return false;
    if (q) {
      const hay = [
        it.issue.id,
        it.issue.title,
        it.role,
        it.surfaceLabel,
        it.issue.parent ?? '',
        it.parentTitle,
        ...(it.issue.labels ?? []),
      ]
        .join(' ')
        .toLowerCase();
      if (!hay.includes(q)) return false;
    }
    return true;
  });

  const byRole = new Map<string, DispatchItem[]>();
  for (const it of filtered) {
    const list = byRole.get(it.role);
    if (list) list.push(it);
    else byRole.set(it.role, [it]);
  }

  const roles = [...byRole.keys()].sort((a, b) => {
    if (a === UNASSIGNED_ROLE) return 1;
    if (b === UNASSIGNED_ROLE) return -1;
    return a.localeCompare(b);
  });

  return roles.map((role) => {
    const laneItems = byRole.get(role) ?? [];
    return {
      role,
      items: laneItems,
      readyCount: laneItems.filter((i) => i.state === 'ready').length,
      inProgressCount: laneItems.filter((i) => i.state === 'in_progress').length,
      blockedCount: laneItems.filter((i) => i.state === 'blocked').length,
    };
  });
}

const SAFE_SHELL_TOKEN = /^[A-Za-z0-9._:@/+-]+$/;

export function shellQuote(value: string): string {
  if (SAFE_SHELL_TOKEN.test(value)) return value;
  return `'${value.replace(/'/g, "'\\''")}'`;
}

/** Builds a copyable `bd ready` command for a role swimlane. */
export function formatLaneCommand(role: string, activeSurfaceLabel: string): string {
  const parts = ['bd', 'ready'];
  if (role && role !== UNASSIGNED_ROLE) {
    parts.push('--assignee', shellQuote(role));
  }
  if (activeSurfaceLabel) {
    parts.push('--label', shellQuote(activeSurfaceLabel));
  }
  return parts.join(' ');
}

/** Builds a copyable `bd update <id> --claim` command for a card. */
export function formatClaimCommand(issueId: string, role: string): string {
  const parts = ['bd', 'update', shellQuote(issueId), '--claim'];
  if (role && role !== UNASSIGNED_ROLE) {
    parts.push(`--actor=${shellQuote(role)}`);
  }
  return parts.join(' ');
}
