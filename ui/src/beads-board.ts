import { LitElement, css, html, nothing } from 'lit';
import { customElement, property } from 'lit/decorators.js';
import { repeat } from 'lit/directives/repeat.js';
import { lumiBase, lumiFocusRing, lumiStateLayer, lumiType } from '@ghchinoy/luminous-lit/theme';
import { renderIcon } from '@ghchinoy/luminous-lit/components/lumi-icon';
import type { LumiMenuItem } from '@ghchinoy/luminous-lit/components/lumi-menu';
import '@ghchinoy/luminous-lit/components/lumi-badge';
import '@ghchinoy/luminous-lit/components/lumi-box';
import '@ghchinoy/luminous-lit/components/lumi-button';
import '@ghchinoy/luminous-lit/components/lumi-flex';
import '@ghchinoy/luminous-lit/components/lumi-menu';
import '@ghchinoy/luminous-lit/components/lumi-search-bar';
import type { LumiSearchBar } from '@ghchinoy/luminous-lit/components/lumi-search-bar';
import '@ghchinoy/luminous-lit/components/lumi-text';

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
  statusColor,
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
    lumiBase,
    lumiFocusRing,
    lumiStateLayer,
    css`
      :host {
        display: flex;
        flex-direction: column;
        gap: var(--lumi-space-m);
        height: 100%;
        min-height: 0;
      }
      .filter-bar {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        gap: var(--lumi-space-s);
        padding: var(--lumi-space-s) var(--lumi-space-m);
        background: var(--lumi-sys-color-surface-container-low);
        border: 1px solid var(--lumi-sys-color-on-surface-low);
        border-radius: var(--lumi-radius-l);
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
        gap: var(--lumi-space-m);
        flex: 1;
        min-height: 0;
        overflow-x: auto;
        padding-bottom: var(--lumi-space-xs);
      }
      .column {
        display: flex;
        flex-direction: column;
        min-height: 0;
        background: var(--lumi-sys-color-surface-container-low);
        border: 1px solid var(--lumi-sys-color-on-surface-low);
        border-radius: var(--lumi-radius-l);
        border-top: 4px solid var(--column-color);
      }
      .column header {
        display: flex;
        justify-content: space-between;
        align-items: center;
        padding: var(--lumi-space-m);
        text-transform: capitalize;
        ${lumiType('body-medium-emphasized')}
      }
      .cards {
        display: flex;
        flex-direction: column;
        gap: var(--lumi-space-s);
        padding: 0 var(--lumi-space-s) var(--lumi-space-m);
        overflow-y: auto;
        flex: 1;
      }
      .card {
        display: flex;
        flex-direction: column;
        gap: var(--lumi-space-xs);
        background: var(--lumi-sys-color-surface-bright);
        border: 1px solid var(--lumi-sys-color-on-surface-low);
        border-radius: var(--lumi-radius-m);
        padding: var(--lumi-space-m);
        cursor: pointer;
        text-align: start;
        width: 100%;
        font: inherit;
        color: var(--lumi-sys-color-on-surface);
        transition: border-color 150ms ease, box-shadow 150ms ease;
      }
      .card:hover {
        border-color: var(--lumi-sys-color-primary);
      }
      .card.selected {
        border-color: var(--lumi-sys-color-primary);
        box-shadow: var(--lumi-sys-elevation-level1);
        background: var(--lumi-sys-color-primary-container);
        color: var(--lumi-sys-color-on-primary-container);
      }
      .meta {
        display: flex;
        align-items: center;
        gap: var(--lumi-space-xs);
        color: var(--lumi-text-muted);
        width: 100%;
      }
      .card.selected .meta {
        color: inherit;
      }
      .id {
        ${lumiType('caption')}
        font-family: var(--lumi-font-code);
      }
      .meta .spacer {
        flex: 1;
      }
      .title {
        ${lumiType('body-small-emphasized')}
      }
      .assignee {
        display: flex;
        align-items: center;
        gap: 4px;
        ${lumiType('caption')}
        color: var(--lumi-text-muted);
        min-width: 0;
      }
      .card.selected .assignee {
        color: inherit;
      }
      .assignee-text {
        font-family: var(--lumi-font-code);
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .empty {
        ${lumiType('body-small')}
        color: var(--lumi-text-muted);
        padding: var(--lumi-space-l);
        text-align: center;
      }
      .empty-board {
        display: flex;
        flex-direction: column;
        align-items: center;
        justify-content: center;
        gap: var(--lumi-space-s);
        flex: 1;
        padding: var(--lumi-space-xxl);
        text-align: center;
        color: var(--lumi-text-muted);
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

  private assigneeMenuItems(options: AssigneeOption[]): LumiMenuItem[] {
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
        (opt): LumiMenuItem => ({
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
          <lumi-badge tone=${priorityTone(issue.priority)}>P${issue.priority}</lumi-badge>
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
          <lumi-search-bar
            placeholder="Search ID (e.g. dl-54l or 54l), title, assignee, label…"
            .value=${this.filter.query}
            @input=${(e: Event) => this.emitFilter({ query: (e.currentTarget as LumiSearchBar).value })}
            @lumi-clear=${() => this.emitFilter({ query: '' })}
          ></lumi-search-bar>
        </div>

        <lumi-menu width="max-content" max-height="available" .items=${this.assigneeMenuItems(assignees)}>
          <lumi-button
            slot="trigger"
            size="s"
            variant=${this.filter.assignee ? 'tonal' : 'on-surface'}
            icon="person"
            trailing-icon="chevronDown"
            title=${assigneeLabel}
          >
            <span class="assignee-trigger-label">${assigneeLabel}</span>
          </lumi-button>
        </lumi-menu>

        ${hasFilters
          ? html`
              <lumi-badge tone="accent">${filtered.length} / ${pool.length} shown</lumi-badge>
              <span class="filter-spacer"></span>
              <lumi-button size="s" variant="on-surface" icon="close" @click=${this.clearFilters}>
                Clear
              </lumi-button>
            `
          : nothing}
      </section>

      ${hasFilters && filtered.length === 0
        ? html`<div class="empty-board">
            <lumi-text variant="body-medium" muted>No issues match the current board filters.</lumi-text>
            <lumi-button size="s" variant="tonal" @click=${this.clearFilters}>Clear filters</lumi-button>
          </div>`
        : html`<div class="board">
            ${columns.map((status) => {
              const list = byStatus.get(status) ?? [];
              const total = totalsByStatus.get(status) ?? 0;
              return html`
                <section class="column" style="--column-color: ${statusColor(status)}">
                  <header>
                    <span>${statusLabel(status)}</span>
                    <lumi-badge tone=${statusTone(status)}>
                      ${hasFilters ? `${list.length} / ${total}` : list.length}
                    </lumi-badge>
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
