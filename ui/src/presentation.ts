// Shared presentation helpers: badge variants, icons, and colors for bd
// statuses, priorities, and issue types.

export type Variant = 'brand' | 'success' | 'warning' | 'danger' | 'neutral';

/** Columns of the Kanban board, in display order. */
export const STATUSES = ['open', 'in_progress', 'blocked', 'deferred', 'closed'] as const;

export function statusVariant(status: string): Variant {
  switch (status) {
    case 'open':
      return 'success';
    case 'in_progress':
      return 'brand';
    case 'blocked':
      return 'danger';
    case 'deferred':
      return 'warning';
    default:
      return 'neutral';
  }
}

export function priorityVariant(priority: number): Variant {
  switch (priority) {
    case 0:
      return 'danger';
    case 1:
      return 'warning';
    case 2:
      return 'brand';
    default:
      return 'neutral';
  }
}

export function typeIcon(issueType: string): string {
  switch (issueType.toLowerCase()) {
    case 'bug':
      return 'bug';
    case 'epic':
      return 'layer-group';
    case 'feature':
      return 'star';
    case 'task':
      return 'square-check';
    case 'chore':
      return 'wrench';
    default:
      return 'circle-dot';
  }
}

export function statusLabel(status: string): string {
  return status.replace(/_/g, ' ');
}

/**
 * Literal colors for canvas-based renderers (Cytoscape, ECharts) that cannot
 * resolve CSS custom properties.
 */
export const STATUS_COLORS: Record<string, string> = {
  open: '#16a34a',
  in_progress: '#0284c7',
  blocked: '#dc2626',
  deferred: '#d97706',
  closed: '#9ca3af',
};

export const PRIORITY_COLORS: Record<number, string> = {
  0: '#dc2626',
  1: '#d97706',
  2: '#0284c7',
  3: '#9ca3af',
  4: '#d1d5db',
};

export function statusColor(status: string): string {
  return STATUS_COLORS[status] ?? '#6b7280';
}

/** Dispatched by every view when the user picks an issue. */
export class IssueSelectEvent extends Event {
  static readonly eventName = 'issue-select';
  readonly issueId: string;
  constructor(issueId: string) {
    super(IssueSelectEvent.eventName, { bubbles: true, composed: true });
    this.issueId = issueId;
  }
}

declare global {
  interface HTMLElementEventMap {
    'issue-select': IssueSelectEvent;
  }
}
