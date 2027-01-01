import { LitElement, css, html, nothing } from 'lit';
import { customElement, property } from 'lit/decorators.js';
import { repeat } from 'lit/directives/repeat.js';
import { lustrousBase, lustrousFocusRing, lustrousStateLayer, lustrousType } from '@ghchinoy/lustrous-lit/theme';
import { renderIcon } from '@ghchinoy/lustrous-lit/components/lustrous-icon';
import type { LustrousMenuItem } from '@ghchinoy/lustrous-lit/components/lustrous-menu';
import '@ghchinoy/lustrous-lit/components/lustrous-badge';
import '@ghchinoy/lustrous-lit/components/lustrous-box';
import '@ghchinoy/lustrous-lit/components/lustrous-button';
import '@ghchinoy/lustrous-lit/components/lustrous-flex';
import '@ghchinoy/lustrous-lit/components/lustrous-menu';
import '@ghchinoy/lustrous-lit/components/lustrous-search-bar';
import type { LustrousSearchBar } from '@ghchinoy/lustrous-lit/components/lustrous-search-bar';
import '@ghchinoy/lustrous-lit/components/lustrous-text';

import type { ListedIssue } from './api';
import {
  EMPTY_BOARD_FILTER,
  UNASSIGNED_ASSIGNEE,
  collectAssignees,
  filterBoardIssues,
  type AssigneeOption,
  type BoardFilter,
} from './board-filter';
import {
  IssueSelectEvent,
  STATUSES,
  priorityTone,
  statusLabel,
  statusTone,
  typeIcon,
} from './presentation';

/** Fired when Board search or assignee filters change so the shell can sync the URL. */
export class BoardFilterChangeEvent extends Event {
  static readonly eventName = 'board-filter-change';
  readonly filter: BoardFilter;
  constructor(filter: BoardFilter) {
    super(BoardFilterChangeEvent.eventName, { bubbles: true, composed: true });
    this.filter = filter;
  }
}

declare global {
  interface HTMLElementEventMap {
    'board-filter-change': BoardFilterChangeEvent;
  }
}

/** Kanban board: one column per bd status, with search and assignee filtering. Read-only. */
@customElement('beads-board')
export class BeadsBoard extends LitElement {
  static override styles = [
    lustrousBase,
    lustrousFocusRing,
    lustrousStateLayer,
    css`
      :host {
        display: flex;
        flex-direction: column;
        gap: var(--lustrous-space-m);
        height: 100%;
        min-height: 0;
      }
      .filter-bar {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        gap: var(--lustrous-space-s);
        padding: var(--lustrous-space-s) var(--lustrous-space-m);
        background: var(--lustrous-color-surface-container-low);
        border: 1px solid var(--lustrous-color-on-surface-low);
        border-radius: var(--lustrous-radius-l);
        flex-shrink: 0;
      }
      .search-slot {
        flex: 1 1 240px;
        min-width: 200px;
        max-width: 420px;
      }
      .assignee-trigger-label {
        display: inline-block;
        max-width: 240px;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
        vertical-align: bottom;
      }
      .filter-spacer {
        flex: 1;
      }
      .board {
        display: grid;
        grid-auto-flow: column;
        grid-auto-columns: minmax(250px, 1fr);
        gap: var(--lustrous-space-m);
        flex: 1;
        min-height: 0;
        overflow-x: auto;
        padding-bottom: var(--lustrous-space-xs);
      }
      .column {
        display: flex;
        flex-direction: column;
        min-height: 0;
        background: var(--lustrous-color-surface-container-low);
        border: 1px solid var(--lustrous-color-on-surface-low);
        border-radius: var(--lustrous-radius-l);
        border-top: 4px solid var(--lustrous-color-outline);
      }
      .column[data-status='open'] {
        border-top-color: var(--lustrous-color-positive);
      }
      .column[data-status='in_progress'] {
        border-top-color: var(--lustrous-color-primary);
      }
      .column[data-status='blocked'] {
        border-top-color: var(--lustrous-color-error);
      }
      .column[data-status='deferred'] {
        border-top-color: var(--lustrous-color-warning);
      }
      .column[data-status='closed'] {
        border-top-color: var(--lustrous-color-outline);
      }
      .column header {
        display: flex;
        justify-content: space-between;
        align-items: center;
        padding: var(--lustrous-space-m);
        text-transform: capitalize;
        ${lustrousType('body-medium-emphasized')}
      }
      .cards {
        display: flex;
        flex-direction: column;
        gap: var(--lustrous-space-s);
        padding: 0 var(--lustrous-space-s) var(--lustrous-space-m);
        overflow-y: auto;
        flex: 1;
      }
      .card {
        display: flex;
        flex-direction: column;
        gap: var(--lustrous-space-xs);
        background: var(--lustrous-color-surface-bright);
        border: 1px solid var(--lustrous-color-on-surface-low);
        border-radius: var(--lustrous-radius-m);
        padding: var(--lustrous-space-m);
        cursor: pointer;
        text-align: start;
        width: 100%;
        font: inherit;
        color: var(--lustrous-color-on-surface);
        transition: border-color 150ms ease, box-shadow 150ms ease;
      }
      .card:hover {
        border-color: var(--lustrous-color-primary);
      }
      .card.selected {
        border-color: var(--lustrous-color-primary);
        box-shadow: var(--lustrous-elevation-level1);
        background: var(--lustrous-color-primary-container);
        color: var(--lustrous-color-on-primary-container);
      }
      .meta {
        display: flex;
        align-items: center;
        gap: var(--lustrous-space-xs);
        color: var(--lustrous-text-muted);
        width: 100%;
      }
      .card.selected .meta {
        color: inherit;
      }
      .id {
        ${lustrousType('caption')}
        font-family: var(--lustrous-font-code);
      }
      .meta .spacer {
        flex: 1;
      }
      .title {
        ${lustrousType('body-small-emphasized')}
      }
      .assignee {
        display: flex;
        align-items: center;
        gap: 4px;
        ${lustrousType('caption')}
        color: var(--lustrous-text-muted);
        min-width: 0;
      }
      .card.selected .assignee {
        color: inherit;
      }
      .assignee-text {
        font-family: var(--lustrous-font-code);
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .empty {
        ${lustrousType('body-small')}
        color: var(--lustrous-text-muted);
        padding: var(--lustrous-space-l);
        text-align: center;
      }
      .empty-board {
        display: flex;
        flex-direction: column;
        align-items: center;
        justify-content: center;
        gap: var(--lustrous-space-s);
        flex: 1;
        padding: var(--lustrous-space-2xl);
        text-align: center;
        color: var(--lustrous-text-muted);
      }
    `,
  ];

  @property({ attribute: false }) issues: ListedIssue[] = [];
  @property() selectedId = '';
  /** Whether closed issues were loaded; hides the Closed column otherwise. */
  @property({ type: Boolean }) showClosed = false;
  @property({ attribute: false }) filter: BoardFilter = { ...EMPTY_BOARD_FILTER };

  private select(id: string) {
    this.dispatchEvent(new IssueSelectEvent(id));
  }

  private emitFilter(patch: Partial<BoardFilter>) {
    const next: BoardFilter = { ...this.filter, ...patch };
    this.filter = next;
    this.dispatchEvent(new BoardFilterChangeEvent(next));
  }

  private clearFilters() {
    this.emitFilter({ query: '', assignee: '' });
  }

  private assigneeMenuItems(options: AssigneeOption[]): LustrousMenuItem[] {
    return [
      { type: 'header', label: 'Filter by assignee' },
      {
        type: 'selection',
        selectionType: 'single',
        label: 'All assignees',
        selected: this.filter.assignee === '',
        onSelect: () => this.emitFilter({ assignee: '' }),
      },
      ...options.map(
        (opt): LustrousMenuItem => ({
          type: 'selection',
          selectionType: 'single',
          label: opt.label,
          badge: String(opt.count),
          selected: this.filter.assignee === opt.value,
          onSelect: () => this.emitFilter({ assignee: opt.value }),
        }),
      ),
    ];
  }

  private renderCard(issue: ListedIssue) {
    return html`
      <button
        type="button"
        class="card state-layer focus-ring ${issue.id === this.selectedId ? 'selected' : ''}"
        @click=${() => this.select(issue.id)}
      >
        <div class="meta">
          ${renderIcon(typeIcon(issue.issue_type), 'xs')}
          <span class="id">${issue.id}</span>
          <span class="spacer"></span>
          <lustrous-badge tone=${priorityTone(issue.priority)}>P${issue.priority}</lustrous-badge>
        </div>
        <div class="title">${issue.title}</div>
        ${issue.assignee
          ? html`<div class="assignee" title=${issue.assignee}>
              ${renderIcon('person', 'xs')}
              <span class="assignee-text">${issue.assignee}</span>
            </div>`
          : nothing}
      </button>
    `;
  }

  override render() {
    const columns = STATUSES.filter((s) => s !== 'closed' || this.showClosed);
    const visibleStatuses = new Set<string>(columns);
    const pool = this.issues.filter((i) => visibleStatuses.has(i.status));
    const assignees = collectAssignees(pool);
    const filtered = filterBoardIssues(pool, this.filter);
    const hasFilters = Boolean(this.filter.query.trim() || this.filter.assignee.trim());

    const totalsByStatus = new Map<string, number>(columns.map((s) => [s, 0]));
    for (const issue of pool) {
      totalsByStatus.set(issue.status, (totalsByStatus.get(issue.status) ?? 0) + 1);
    }

    const byStatus = new Map<string, ListedIssue[]>(columns.map((s) => [s, []]));
    for (const issue of filtered) byStatus.get(issue.status)?.push(issue);
    for (const list of byStatus.values()) {
      list.sort((a, b) => a.priority - b.priority || a.id.localeCompare(b.id));
    }

    const assigneeLabel = !this.filter.assignee
      ? 'All assignees'
      : this.filter.assignee === UNASSIGNED_ASSIGNEE
        ? 'Unassigned'
        : this.filter.assignee;

    return html`
      <section class="filter-bar" role="search" aria-label="Filter board issues">
        <div class="search-slot">
          <lustrous-search-bar
            placeholder="Search ID (e.g. dl-54l or 54l), title, assignee, label…"
            .value=${this.filter.query}
            @input=${(e: Event) => this.emitFilter({ query: (e.currentTarget as LustrousSearchBar).value })}
            @lustrous-clear=${() => this.emitFilter({ query: '' })}
          ></lustrous-search-bar>
        </div>

        <lustrous-menu width="max-content" max-height="available" .items=${this.assigneeMenuItems(assignees)}>
          <lustrous-button
            slot="trigger"
            size="s"
            variant=${this.filter.assignee ? 'tonal' : 'on-surface'}
            icon="person"
            trailing-icon="chevronDown"
            title=${assigneeLabel}
          >
            <span class="assignee-trigger-label">${assigneeLabel}</span>
          </lustrous-button>
        </lustrous-menu>

        ${hasFilters
          ? html`
              <lustrous-badge tone="accent">${filtered.length} / ${pool.length} shown</lustrous-badge>
              <span class="filter-spacer"></span>
              <lustrous-button size="s" variant="on-surface" icon="close" @click=${this.clearFilters}>
                Clear
              </lustrous-button>
            `
          : nothing}
      </section>

      ${hasFilters && filtered.length === 0
        ? html`<div class="empty-board">
            <lustrous-text variant="body-medium" muted>No issues match the current board filters.</lustrous-text>
            <lustrous-button size="s" variant="tonal" @click=${this.clearFilters}>Clear filters</lustrous-button>
          </div>`
        : html`<div class="board">
            ${columns.map((status) => {
              const list = byStatus.get(status) ?? [];
              const total = totalsByStatus.get(status) ?? 0;
              return html`
                <section class="column" data-status=${status}>
                  <header>
                    <span>${statusLabel(status)}</span>
                    <lustrous-badge tone=${statusTone(status)}>
                      ${hasFilters ? `${list.length} / ${total}` : list.length}
                    </lustrous-badge>
                  </header>
                  <div class="cards">
                    ${list.length
                      ? repeat(list, (i) => i.id, (i) => this.renderCard(i))
                      : html`<div class="empty">${hasFilters ? 'No matches' : 'No issues'}</div>`}
                  </div>
                </section>
              `;
            })}
          </div>`}
    `;
  }
}
