// Shared presentation helpers: badge tones, icons, date formatting, and colors
// for bd statuses, priorities, and issue types.

import type { LustrousBadgeTone } from '@ghchinoy/lustrous-lit/components/lustrous-badge';
import type { LustrousIconName } from '@ghchinoy/lustrous-lit/components/lustrous-icon';

/** Columns of the Kanban board, in display order. */
export const STATUSES = ['open', 'in_progress', 'blocked', 'deferred', 'closed'] as const;

export function statusTone(status: string): LustrousBadgeTone {
  switch (status) {
    case 'open':
      return 'positive';
    case 'in_progress':
      return 'accent';
    case 'blocked':
      return 'error';
    case 'deferred':
      return 'warning';
    default:
      return 'default';
  }
}

export function priorityTone(priority: number): LustrousBadgeTone {
  switch (priority) {
    case 0:
      return 'error';
    case 1:
      return 'warning';
    case 2:
      return 'accent';
    default:
      return 'default';
  }
}

export function typeIcon(issueType: string): LustrousIconName {
  switch (issueType.toLowerCase()) {
    case 'bug':
      return 'flag';
    case 'epic':
      return 'layers';
    case 'feature':
      return 'bolt';
    case 'task':
      return 'checkBox';
    case 'chore':
      return 'settingsAlt';
    case 'decision':
      return 'compass';
    default:
      return 'target';
  }
}

export function statusLabel(status: string): string {
  return status.replace(/_/g, ' ');
}

const DATE_FORMATTER = new Intl.DateTimeFormat(undefined, {
  month: 'short',
  day: 'numeric',
  year: 'numeric',
  hour: 'numeric',
  minute: '2-digit',
});

export function formatDate(value?: string): string {
  if (!value) return '';
  const ts = Date.parse(value);
  if (Number.isNaN(ts)) return value;
  return DATE_FORMATTER.format(new Date(ts));
}

/**
 * Literal colors for canvas-based renderers (Cytoscape, ECharts) that cannot
 * resolve CSS custom properties directly inside canvas styles.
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
