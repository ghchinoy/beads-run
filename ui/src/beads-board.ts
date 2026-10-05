import { LitElement, css, html, nothing } from 'lit';
import { customElement, property } from 'lit/decorators.js';
import { repeat } from 'lit/directives/repeat.js';

import type { ListedIssue } from './api';
import {
  IssueSelectEvent,
  STATUSES,
  priorityVariant,
  statusColor,
  statusLabel,
  typeIcon,
} from './presentation';

/** Kanban board: one column per bd status. Read-only. */
@customElement('beads-board')
export class BeadsBoard extends LitElement {
  static styles = css`
    :host {
      display: block;
      height: 100%;
    }
    .board {
      display: grid;
      grid-auto-flow: column;
      grid-auto-columns: minmax(220px, 1fr);
      gap: var(--wa-space-m);
      height: 100%;
      overflow-x: auto;
    }
    .column {
      display: flex;
      flex-direction: column;
      min-height: 0;
      background: var(--wa-color-surface-lowered);
      border-radius: var(--wa-border-radius-m);
      border-top: 4px solid var(--column-color);
    }
    .column header {
      display: flex;
      justify-content: space-between;
      align-items: center;
      padding: var(--wa-space-s) var(--wa-space-m);
      font-weight: var(--wa-font-weight-semibold);
      text-transform: capitalize;
    }
    .cards {
      display: flex;
      flex-direction: column;
      gap: var(--wa-space-xs);
      padding: 0 var(--wa-space-s) var(--wa-space-s);
      overflow-y: auto;
    }
    .card {
      background: var(--wa-color-surface-default);
      border: 1px solid var(--wa-color-surface-border);
      border-radius: var(--wa-border-radius-s);
      padding: var(--wa-space-xs) var(--wa-space-s);
      cursor: pointer;
      font-size: var(--wa-font-size-s);
    }
    .card:hover,
    .card:focus-visible {
      border-color: var(--wa-color-brand-50);
      outline: none;
    }
    .card.selected {
      border-color: var(--wa-color-brand-50);
      box-shadow: var(--wa-shadow-s);
    }
    .meta {
      display: flex;
      align-items: center;
      gap: var(--wa-space-2xs);
      margin-bottom: var(--wa-space-3xs);
      color: var(--wa-color-text-quiet);
    }
    .meta .spacer {
      flex: 1;
    }
    .assignee {
      color: var(--wa-color-text-quiet);
      font-size: var(--wa-font-size-xs);
      margin-top: var(--wa-space-3xs);
    }
    .empty {
      color: var(--wa-color-text-quiet);
      font-size: var(--wa-font-size-s);
      padding: var(--wa-space-s);
      text-align: center;
    }
  `;

  @property({ attribute: false }) issues: ListedIssue[] = [];
  @property() selectedId = '';
  /** Whether closed issues were loaded; hides the Closed column otherwise. */
  @property({ type: Boolean }) showClosed = false;

  private select(id: string) {
    this.dispatchEvent(new IssueSelectEvent(id));
  }

  private renderCard(issue: ListedIssue) {
    return html`
      <div
        class="card ${issue.id === this.selectedId ? 'selected' : ''}"
        tabindex="0"
        @click=${() => this.select(issue.id)}
        @keydown=${(e: KeyboardEvent) => {
          if (e.key === 'Enter' || e.key === ' ') this.select(issue.id);
        }}
      >
        <div class="meta">
          <wa-icon name=${typeIcon(issue.issue_type)}></wa-icon>
          <span>${issue.id}</span>
          <span class="spacer"></span>
          <wa-badge variant=${priorityVariant(issue.priority)} pill>P${issue.priority}</wa-badge>
        </div>
        <div>${issue.title}</div>
        ${issue.assignee ? html`<div class="assignee">${issue.assignee}</div>` : nothing}
      </div>
    `;
  }

  render() {
    const columns = STATUSES.filter((s) => s !== 'closed' || this.showClosed);
    const byStatus = new Map<string, ListedIssue[]>(columns.map((s) => [s, []]));
    for (const issue of this.issues) byStatus.get(issue.status)?.push(issue);
    for (const list of byStatus.values()) {
      list.sort((a, b) => a.priority - b.priority || a.id.localeCompare(b.id));
    }
    return html`
      <div class="board">
        ${columns.map((status) => {
          const list = byStatus.get(status) ?? [];
          return html`
            <section class="column" style="--column-color: ${statusColor(status)}">
              <header>
                <span>${statusLabel(status)}</span>
                <wa-badge variant="neutral" pill>${list.length}</wa-badge>
              </header>
              <div class="cards">
                ${list.length
                  ? repeat(list, (i) => i.id, (i) => this.renderCard(i))
                  : html`<div class="empty">None</div>`}
              </div>
            </section>
          `;
        })}
      </div>
    `;
  }
}
