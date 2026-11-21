// Pure filtering and assignee aggregation helpers for the Board view.

import type { ListedIssue } from './api.ts';

export const UNASSIGNED_ASSIGNEE = 'unassigned';

export interface BoardFilter {
  query: string;
  assignee: string;
}

export const EMPTY_BOARD_FILTER: BoardFilter = {
  query: '',
  assignee: '',
};

export interface AssigneeOption {
  value: string;
  label: string;
  count: number;
}

/**
 * Collects unique assignees with issue counts, sorted alphabetically with
 * Unassigned last (when present).
 */
export function collectAssignees(issues: ListedIssue[]): AssigneeOption[] {
  const counts = new Map<string, number>();
  for (const issue of issues) {
    const key = issue.assignee?.trim() || UNASSIGNED_ASSIGNEE;
    counts.set(key, (counts.get(key) ?? 0) + 1);
  }
  const keys = [...counts.keys()].sort((a, b) => {
    if (a === UNASSIGNED_ASSIGNEE) return 1;
    if (b === UNASSIGNED_ASSIGNEE) return -1;
    return a.localeCompare(b);
  });
  return keys.map((value) => ({
    value,
    label: value === UNASSIGNED_ASSIGNEE ? 'Unassigned' : value,
    count: counts.get(value) ?? 0,
  }));
}

/**
 * Matches an issue against a free-text search query. Every whitespace-separated
 * token must appear (case-insensitively) in the issue's ID (full or short
 * suffix like `54l` for `dl-54l`), title, assignee, parent ID, or labels.
 */
export function matchesBoardQuery(issue: ListedIssue, rawQuery: string): boolean {
  const tokens = rawQuery
    .trim()
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean);
  if (tokens.length === 0) return true;

  const haystack = [
    issue.id,
    issue.title,
    issue.assignee ?? '',
    issue.parent ?? '',
    ...(issue.labels ?? []),
  ]
    .join(' ')
    .toLowerCase();

  return tokens.every((tok) => haystack.includes(tok));
}

/** Filters board issues by assignee and search query. */
export function filterBoardIssues(issues: ListedIssue[], filter: BoardFilter): ListedIssue[] {
  const wantAssignee = filter.assignee.trim();
  const hasQuery = filter.query.trim().length > 0;
  if (!wantAssignee && !hasQuery) return issues;

  return issues.filter((issue) => {
    if (wantAssignee) {
      const key = issue.assignee?.trim() || UNASSIGNED_ASSIGNEE;
      if (key !== wantAssignee) return false;
    }
    return matchesBoardQuery(issue, filter.query);
  });
}
