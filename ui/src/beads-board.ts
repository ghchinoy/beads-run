import { LitElement, css, html, nothing } from 'lit';
import { customElement, property } from 'lit/decorators.js';
import { repeat } from 'lit/directives/repeat.js';
import { lumiBase, lumiFocusRing, lumiStateLayer, lumiType } from '@ghchinoy/luminous-lit/theme';
import { renderIcon } from '@ghchinoy/luminous-lit/components/lumi-icon';
import '@ghchinoy/luminous-lit/components/lumi-badge';
import '@ghchinoy/luminous-lit/components/lumi-box';
import '@ghchinoy/luminous-lit/components/lumi-flex';
import '@ghchinoy/luminous-lit/components/lumi-text';

import type { ListedIssue } from './api';
import {
  IssueSelectEvent,
  STATUSES,
  priorityTone,
  statusColor,
  statusLabel,
  statusTone,
  typeIcon,
} from './presentation';

/** Kanban board: one column per bd status. Read-only. */
@customElement('beads-board')
export class BeadsBoard extends LitElement {
  static override styles = [
    lumiBase,
    lumiFocusRing,
    lumiStateLayer,
    css`
      :host {
        display: block;
        height: 100%;
      }
      .board {
        display: grid;
        grid-auto-flow: column;
        grid-auto-columns: minmax(250px, 1fr);
        gap: var(--lumi-space-m);
        height: 100%;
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
        ${lumiType('caption')}
        color: var(--lumi-text-muted);
      }
      .empty {
        ${lumiType('body-small')}
        color: var(--lumi-text-muted);
        padding: var(--lumi-space-l);
        text-align: center;
      }
    `,
  ];

  @property({ attribute: false }) issues: ListedIssue[] = [];
  @property() selectedId = '';
  /** Whether closed issues were loaded; hides the Closed column otherwise. */
  @property({ type: Boolean }) showClosed = false;

  private select(id: string) {
    this.dispatchEvent(new IssueSelectEvent(id));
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
        ${issue.assignee ? html`<div class="assignee">${issue.assignee}</div>` : nothing}
      </button>
    `;
  }

  override render() {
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
                <lumi-badge tone=${statusTone(status)}>${list.length}</lumi-badge>
              </header>
              <div class="cards">
                ${list.length
                  ? repeat(list, (i) => i.id, (i) => this.renderCard(i))
                  : html`<div class="empty">No issues</div>`}
              </div>
            </section>
          `;
        })}
      </div>
    `;
  }
}
