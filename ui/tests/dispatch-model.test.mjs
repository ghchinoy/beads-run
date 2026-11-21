import assert from 'node:assert/strict';
import test from 'node:test';

import {
  DEFAULT_NAMESPACE,
  EMPTY_DISPATCH_FILTER,
  UNASSIGNED_ROLE,
  UNCLASSIFIED_BUCKET,
  buildDispatchModel,
  discoverNamespaces,
  filterAndGroupLanes,
  formatClaimCommand,
  formatLaneCommand,
} from '../src/dispatch-model.ts';

const SAMPLE_ISSUES = [
  {
    id: 'dl-1',
    title: 'Active local task',
    status: 'in_progress',
    priority: 2,
    issue_type: 'task',
    assignee: 'implementer',
    labels: ['surface:local-only'],
    dependencies: [],
  },
  {
    id: 'dl-2',
    title: 'Local PR needing cloud verify',
    status: 'open',
    priority: 1,
    issue_type: 'feature',
    assignee: 'implementer',
    labels: ['surface:local-only', 'verify:cloud-gated', 'stage:beta'],
    dependencies: [{ issue_id: 'dl-2', depends_on_id: 'dl-closed', type: 'blocks' }],
  },
  {
    id: 'dl-3',
    title: 'Blocked GCP CPU job',
    status: 'open',
    priority: 0,
    issue_type: 'task',
    assignee: 'experiments',
    labels: ['surface:gcp-api-or-cpu', 'stage:alpha'],
    dependencies: [{ issue_id: 'dl-3', depends_on_id: 'dl-1', type: 'blocks' }],
  },
  {
    id: 'dl-4',
    title: 'GPU canary ready',
    status: 'open',
    priority: 1,
    issue_type: 'task',
    assignee: 'hardware',
    labels: ['surface:gcp-gpu-or-tpu'],
    dependencies: [],
  },
  {
    id: 'dl-5',
    title: 'Unclassified unassigned',
    status: 'open',
    priority: 3,
    issue_type: 'chore',
    labels: ['docs'],
    dependencies: [],
  },
  {
    id: 'dl-closed',
    title: 'Already completed blocker',
    status: 'closed',
    priority: 1,
    issue_type: 'task',
    assignee: 'implementer',
    labels: ['surface:local-only'],
    dependencies: [],
  },
];

test('buildDispatchModel classifies all surfaces, blockers, and excludes closed', () => {
  const { items, columns, roles, matrix, closedExcludedCount } = buildDispatchModel(SAMPLE_ISSUES);

  assert.equal(closedExcludedCount, 1);
  assert.equal(items.length, 5);
  assert.deepEqual(
    columns.map((c) => c.id),
    ['local-only', 'local-cloud-gated', 'gcp-api-or-cpu', 'gcp-gpu-or-tpu', UNCLASSIFIED_BUCKET],
  );
  assert.deepEqual(roles, ['experiments', 'hardware', 'implementer', UNASSIGNED_ROLE]);

  const byId = new Map(items.map((it) => [it.issue.id, it]));
  assert.equal(byId.get('dl-1')?.surfaceId, 'local-only');
  assert.equal(byId.get('dl-1')?.state, 'in_progress');

  // Blocker dl-closed is closed, so dl-2 must be READY (not BLOCKED).
  assert.equal(byId.get('dl-2')?.surfaceId, 'local-cloud-gated');
  assert.equal(byId.get('dl-2')?.state, 'ready');
  assert.deepEqual(byId.get('dl-2')?.activeBlockers, []);

  // Blocker dl-1 is active (in_progress), so dl-3 must be BLOCKED by dl-1.
  assert.equal(byId.get('dl-3')?.surfaceId, 'gcp-api-or-cpu');
  assert.equal(byId.get('dl-3')?.state, 'blocked');
  assert.deepEqual(byId.get('dl-3')?.activeBlockers, ['dl-1']);

  assert.equal(byId.get('dl-4')?.surfaceId, 'gcp-gpu-or-tpu');
  assert.equal(byId.get('dl-4')?.state, 'ready');

  assert.equal(byId.get('dl-5')?.surfaceId, UNCLASSIFIED_BUCKET);
  assert.equal(byId.get('dl-5')?.role, UNASSIGNED_ROLE);

  const implRow = matrix.find((r) => r.role === 'implementer');
  assert.ok(implRow);
  assert.equal(implRow.cells['local-only'].total, 1);
  assert.equal(implRow.cells['local-only'].inProgress, 1);
  assert.equal(implRow.cells['local-cloud-gated'].ready, 1);
  assert.equal(implRow.total.total, 2);
  assert.equal(implRow.total.ready, 1);
});

test('discoverNamespaces and alternate key:value namespace classification', () => {
  const namespaces = discoverNamespaces(SAMPLE_ISSUES);
  assert.deepEqual(namespaces, [DEFAULT_NAMESPACE, 'stage', 'verify']);

  const { items, columns } = buildDispatchModel(SAMPLE_ISSUES, 'stage');
  assert.deepEqual(
    columns.map((c) => c.id),
    ['alpha', 'beta', UNCLASSIFIED_BUCKET],
  );
  const byId = new Map(items.map((it) => [it.issue.id, it]));
  assert.equal(byId.get('dl-2')?.surfaceId, 'beta');
  assert.equal(byId.get('dl-3')?.surfaceId, 'alpha');
  assert.equal(byId.get('dl-4')?.surfaceId, UNCLASSIFIED_BUCKET);
});

test('filterAndGroupLanes supports Local-Only preset, readyOnly, role, and search', () => {
  const { items } = buildDispatchModel(SAMPLE_ISSUES);

  const localAll = filterAndGroupLanes(items, {
    ...EMPTY_DISPATCH_FILTER,
    surface: 'local-all',
  });
  assert.equal(localAll.length, 1);
  assert.equal(localAll[0].role, 'implementer');
  assert.deepEqual(
    localAll[0].items.map((i) => i.issue.id),
    ['dl-1', 'dl-2'],
  );

  const localReady = filterAndGroupLanes(items, {
    ...EMPTY_DISPATCH_FILTER,
    surface: 'local-all',
    readyOnly: true,
  });
  assert.deepEqual(
    localReady[0].items.map((i) => i.issue.id),
    ['dl-2'],
  );

  const searched = filterAndGroupLanes(items, {
    ...EMPTY_DISPATCH_FILTER,
    query: 'canary',
  });
  assert.equal(searched.length, 1);
  assert.equal(searched[0].role, 'hardware');
  assert.equal(searched[0].items[0].issue.id, 'dl-4');
});

test('formatLaneCommand and formatClaimCommand produce shell-safe bd commands', () => {
  assert.equal(
    formatLaneCommand('implementer', 'surface:local-only'),
    'bd ready --assignee implementer --label surface:local-only',
  );
  assert.equal(formatLaneCommand(UNASSIGNED_ROLE, ''), 'bd ready');
  assert.equal(
    formatLaneCommand('qa lead', 'surface:local-only'),
    "bd ready --assignee 'qa lead' --label surface:local-only",
  );
  assert.equal(
    formatClaimCommand('dl-2', 'implementer'),
    'bd update dl-2 --claim --actor=implementer',
  );
  assert.equal(formatClaimCommand('dl-5', UNASSIGNED_ROLE), 'bd update dl-5 --claim');
});
