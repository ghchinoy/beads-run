import assert from 'node:assert/strict';
import test from 'node:test';

import {
  EMPTY_BOARD_FILTER,
  UNASSIGNED_ASSIGNEE,
  collectAssignees,
  filterBoardIssues,
  matchesBoardQuery,
} from '../src/board-filter.ts';

const SAMPLE = [
  {
    id: 'dl-54l',
    title: 'Calibrate decision board thresholds',
    status: 'open',
    priority: 1,
    issue_type: 'task',
    assignee: 'agent:decisions-board:board',
    parent: 'dl-epic',
    labels: ['surface:local-only', 'board'],
  },
  {
    id: 'dl-99a',
    title: 'Run Vertex GPU canary',
    status: 'in_progress',
    priority: 2,
    issue_type: 'task',
    assignee: 'agent:decisions-board:hardware',
    labels: ['surface:gcp-gpu-or-tpu'],
  },
  {
    id: 'dl-77x',
    title: 'Document onboarding notes',
    status: 'open',
    priority: 3,
    issue_type: 'chore',
    labels: ['docs'],
  },
];

test('matchesBoardQuery matches full task ID, short suffix, title, assignee, and multi-token queries', () => {
  assert.equal(matchesBoardQuery(SAMPLE[0], 'dl-54l'), true);
  assert.equal(matchesBoardQuery(SAMPLE[0], '54l'), true);
  assert.equal(matchesBoardQuery(SAMPLE[0], '54L'), true);
  assert.equal(matchesBoardQuery(SAMPLE[0], 'decisions-board:board'), true);
  assert.equal(matchesBoardQuery(SAMPLE[0], 'thresholds 54l'), true);
  assert.equal(matchesBoardQuery(SAMPLE[0], 'dl-epic'), true);
  assert.equal(matchesBoardQuery(SAMPLE[0], 'surface:local-only'), true);
  assert.equal(matchesBoardQuery(SAMPLE[0], 'canary'), false);
});

test('collectAssignees counts and sorts named assignees before Unassigned', () => {
  assert.deepEqual(collectAssignees(SAMPLE), [
    { value: 'agent:decisions-board:board', label: 'agent:decisions-board:board', count: 1 },
    { value: 'agent:decisions-board:hardware', label: 'agent:decisions-board:hardware', count: 1 },
    { value: UNASSIGNED_ASSIGNEE, label: 'Unassigned', count: 1 },
  ]);
});

test('filterBoardIssues filters by assignee, unassigned, and combined query + assignee', () => {
  assert.deepEqual(
    filterBoardIssues(SAMPLE, { ...EMPTY_BOARD_FILTER, assignee: 'agent:decisions-board:board' }).map((i) => i.id),
    ['dl-54l'],
  );
  assert.deepEqual(
    filterBoardIssues(SAMPLE, { ...EMPTY_BOARD_FILTER, assignee: UNASSIGNED_ASSIGNEE }).map((i) => i.id),
    ['dl-77x'],
  );
  assert.deepEqual(
    filterBoardIssues(SAMPLE, { query: '54l', assignee: 'agent:decisions-board:board' }).map((i) => i.id),
    ['dl-54l'],
  );
  assert.deepEqual(
    filterBoardIssues(SAMPLE, { query: '54l', assignee: 'agent:decisions-board:hardware' }).map((i) => i.id),
    [],
  );
});
