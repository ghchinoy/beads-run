import { LitElement, css, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { repeat } from 'lit/directives/repeat.js';
import { lumiBase, lumiFocusRing, lumiStateLayer, lumiType } from '@ghchinoy/luminous-lit/theme';
import { renderIcon } from '@ghchinoy/luminous-lit/components/lumi-icon';
import type { LumiMenuItem } from '@ghchinoy/luminous-lit/components/lumi-menu';
import '@ghchinoy/luminous-lit/components/lumi-badge';
import '@ghchinoy/luminous-lit/components/lumi-button';
import '@ghchinoy/luminous-lit/components/lumi-checkbox';
import '@ghchinoy/luminous-lit/components/lumi-icon-button';
import '@ghchinoy/luminous-lit/components/lumi-menu';
import '@ghchinoy/luminous-lit/components/lumi-search-bar';
import type { LumiSearchBar } from '@ghchinoy/luminous-lit/components/lumi-search-bar';
import '@ghchinoy/luminous-lit/components/lumi-text';
import '@ghchinoy/luminous-lit/components/lumi-togglable-button';

import type { ListedIssue } from './api';
import {
  DEFAULT_NAMESPACE,
  EMPTY_DISPATCH_FILTER,
  UNASSIGNED_ROLE,
  buildDispatchModel,
  discoverNamespaces,
  filterAndGroupLanes,
  formatClaimCommand,
  formatLaneCommand,
  type DispatchFilter,
  type DispatchItem,
  type DispatchState,
  type RoleLane,
  type SurfaceColumn,
} from './dispatch-model';
import { IssueSelectEvent, priorityTone, typeIcon } from './presentation';

/** Fired whenever the user changes Dispatch filters so the shell can sync the URL. */
export class DispatchFilterChangeEvent extends Event {
  static readonly eventName = 'dispatch-filter-change';
  readonly filter: DispatchFilter;
  constructor(filter: DispatchFilter) {
    super(DispatchFilterChangeEvent.eventName, { bubbles: true, composed: true });
    this.filter = filter;
  }
}

declare global {
  interface HTMLElementEventMap {
    'dispatch-filter-change': DispatchFilterChangeEvent;
  }
}

function stateBadgeTone(s: DispatchState): 'accent' | 'positive' | 'error' | 'warning' {
  switch (s) {
    case 'in_progress':
      return 'accent';
    case 'ready':
      return 'positive';
    case 'blocked':
      return 'error';
    case 'deferred':
      return 'warning';
  }
}

function stateBadgeLabel(s: DispatchState): string {
  switch (s) {
    case 'in_progress':
      return 'IN PROGRESS';
    case 'ready':
      return 'READY';
    case 'blocked':
      return 'BLOCKED';
    case 'deferred':
      return 'DEFERRED';
  }
}

interface CopyFeedbackState {
  status: 'copied' | 'failed';
  message: string;
}

/**
 * Role x Execution-Surface dispatch board with clickable summary matrix,
 * label-namespace facet filtering, client-side READY/BLOCKED readiness, and
 * accessible copyable bd commands.
 */
@customElement('beads-dispatch')
export class BeadsDispatch extends LitElement {
  static override styles = [
    lumiBase,
    lumiFocusRing,
    lumiStateLayer,
    css`
      :host {
        display: flex;
        flex-direction: column;
        gap: var(--lumi-space-l);
        min-height: 0;
      }

      /* Role x Surface summary matrix (responsive-table pattern) */
      .matrix-section {
        display: flex;
        flex-direction: column;
        gap: var(--lumi-space-xs);
      }
      .matrix-header {
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: var(--lumi-space-s);
        flex-wrap: wrap;
      }
      .matrix-caption-text {
        ${lumiType('body-small-emphasized')}
        color: var(--lumi-sys-color-on-surface);
      }
      .matrix-hint {
        ${lumiType('caption')}
        color: var(--lumi-text-muted);
      }
      .matrix-wrapper {
        overflow: auto;
        max-inline-size: 100%;
        max-block-size: min(320px, 45vh);
        container-type: inline-size;
        border: 1px solid var(--lumi-sys-color-on-surface-low);
        border-radius: var(--lumi-radius-l);
        background: var(--lumi-sys-color-surface-container-low);
      }
      table.matrix {
        width: 100%;
        border-collapse: separate;
        border-spacing: 0;
        ${lumiType('body-small')}
      }
      table.matrix caption {
        position: absolute;
        width: 1px;
        height: 1px;
        padding: 0;
        margin: -1px;
        overflow: hidden;
        clip-path: inset(50%);
        white-space: nowrap;
        border: 0;
      }
      table.matrix thead {
        position: sticky;
        inset-block-start: 0;
        z-index: 2;
      }
      table.matrix th,
      table.matrix td {
        padding: var(--lumi-space-xs) var(--lumi-space-s);
        border-bottom: 1px solid var(--lumi-sys-color-on-surface-low);
        white-space: nowrap;
      }
      table.matrix thead th {
        background: var(--lumi-sys-color-surface-container);
        color: var(--lumi-text-muted);
        ${lumiType('caption')}
        text-align: center;
        font-weight: 600;
      }
      table.matrix thead th:first-child {
        position: sticky;
        inset-inline-start: 0;
        z-index: 3;
        text-align: start;
      }
      table.matrix tbody th {
        position: sticky;
        inset-inline-start: 0;
        z-index: 1;
        background: var(--lumi-sys-color-surface-container-low);
        text-align: start;
        font-weight: 600;
        border-inline-end: 1px solid var(--lumi-sys-color-on-surface-low);
      }
      table.matrix tbody tr:last-child th,
      table.matrix tbody tr:last-child td {
        border-bottom: none;
      }
      .role-cell-btn,
      .matrix-cell-btn {
        display: inline-flex;
        align-items: center;
        justify-content: center;
        gap: 4px;
        min-inline-size: 44px;
        min-block-size: 28px;
        padding: 2px 8px;
        border-radius: var(--lumi-radius-s);
        border: 1px solid transparent;
        background: transparent;
        color: var(--lumi-sys-color-on-surface);
        font: inherit;
        font-variant-numeric: tabular-nums;
        cursor: pointer;
      }
      .role-cell-btn {
        justify-content: flex-start;
        padding-inline: 4px;
        min-inline-size: 0;
      }
      .matrix-cell-btn:hover,
      .role-cell-btn:hover {
        background: var(--lumi-sys-color-surface-container-high);
      }
      .matrix-cell-btn.active,
      .role-cell-btn.active {
        background: var(--lumi-sys-color-primary-container);
        color: var(--lumi-sys-color-on-primary-container);
        border-color: var(--lumi-sys-color-primary);
      }
      .matrix-cell-btn.zero {
        color: var(--lumi-text-muted);
        opacity: 0.45;
      }
      .cell-ready {
        font-weight: 700;
        color: var(--lumi-sys-color-positive, var(--lumi-sys-color-primary));
      }
      .matrix-cell-btn.active .cell-ready {
        color: inherit;
      }
      .cell-total {
        color: var(--lumi-text-muted);
        ${lumiType('caption')}
      }
      table.matrix td {
        text-align: center;
      }

      @container (width < 600px) {
        table.matrix,
        table.matrix thead,
        table.matrix tbody,
        table.matrix tr,
        table.matrix th,
        table.matrix td {
          display: block;
        }
        table.matrix thead {
          display: none;
        }
        table.matrix tbody tr {
          margin-block-end: var(--lumi-space-s);
          border-bottom: 1px solid var(--lumi-sys-color-on-surface-low);
          padding-block-end: var(--lumi-space-xs);
        }
        table.matrix tbody th {
          position: sticky;
          inset-block-start: 0;
          z-index: 2;
          border-inline-end: none;
          background: var(--lumi-sys-color-surface-container);
        }
        table.matrix tbody td {
          display: flex;
          align-items: center;
          justify-content: space-between;
          border-bottom: none;
          text-align: end;
        }
        table.matrix tbody td::before {
          content: attr(data-label) ': ';
          ${lumiType('caption')}
          color: var(--lumi-text-muted);
          text-align: start;
        }
      }

      /* Filter toolbar */
      .filter-bar {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        gap: var(--lumi-space-s);
        padding: var(--lumi-space-s) var(--lumi-space-m);
        background: var(--lumi-sys-color-surface-container-low);
        border: 1px solid var(--lumi-sys-color-on-surface-low);
        border-radius: var(--lumi-radius-l);
      }
      .facet-pills {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        gap: var(--lumi-space-xs);
      }
      .search-slot {
        flex: 1 1 200px;
        min-width: 180px;
        max-width: 320px;
      }
      .ready-toggle {
        display: inline-flex;
        align-items: center;
      }
      .ready-toggle lumi-checkbox {
        --lumi-checkbox-min-height: 36px;
      }

      /* Role swimlanes */
      .lanes {
        display: grid;
        grid-template-columns: repeat(auto-fill, minmax(320px, 1fr));
        gap: var(--lumi-space-m);
        align-items: start;
      }
      .lane {
        display: flex;
        flex-direction: column;
        background: var(--lumi-sys-color-surface-container-low);
        border: 1px solid var(--lumi-sys-color-on-surface-low);
        border-radius: var(--lumi-radius-l);
        overflow: hidden;
      }
      .lane-header {
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: var(--lumi-space-s);
        padding: var(--lumi-space-s) var(--lumi-space-m);
        border-bottom: 1px solid var(--lumi-sys-color-on-surface-low);
        background: var(--lumi-sys-color-surface-container);
      }
      .lane-title-group {
        display: flex;
        align-items: center;
        gap: var(--lumi-space-xs);
        min-width: 0;
        flex-wrap: wrap;
      }
      .lane-role {
        ${lumiType('body-medium-emphasized')}
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .lane-cards {
        display: flex;
        flex-direction: column;
        gap: var(--lumi-space-s);
        padding: var(--lumi-space-s);
      }

      /* Cards */
      .card-shell {
        position: relative;
        display: flex;
        align-items: stretch;
        gap: var(--lumi-space-xs);
        background: var(--lumi-sys-color-surface-bright);
        border: 1px solid var(--lumi-sys-color-on-surface-low);
        border-radius: var(--lumi-radius-m);
        transition: border-color 150ms ease, box-shadow 150ms ease;
      }
      .card-shell:hover {
        border-color: var(--lumi-sys-color-primary);
      }
      .card-shell.selected {
        border-color: var(--lumi-sys-color-primary);
        box-shadow: var(--lumi-sys-elevation-level1);
        background: var(--lumi-sys-color-primary-container);
        color: var(--lumi-sys-color-on-primary-container);
      }
      .card-main {
        display: flex;
        flex-direction: column;
        gap: var(--lumi-space-xs);
        padding: var(--lumi-space-m);
        flex: 1;
        min-width: 0;
        cursor: pointer;
        text-align: start;
        border: none;
        background: transparent;
        font: inherit;
        color: inherit;
        border-radius: var(--lumi-radius-m);
      }
      .meta {
        display: flex;
        align-items: center;
        gap: var(--lumi-space-xs);
        color: var(--lumi-text-muted);
        flex-wrap: wrap;
      }
      .card-shell.selected .meta {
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
        word-break: break-word;
      }
      .badges {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        gap: 4px;
      }
      .blockers {
        ${lumiType('caption')}
        font-family: var(--lumi-font-code);
        color: var(--lumi-sys-color-error);
      }
      .card-shell.selected .blockers {
        color: inherit;
      }

      /* Accessible copy button & live-region confirmation bubble */
      .copy-wrap {
        position: relative;
        display: inline-flex;
        align-items: center;
        flex: none;
      }
      .card-copy-slot {
        display: flex;
        align-items: flex-start;
        padding: var(--lumi-space-xs) var(--lumi-space-xs) 0 0;
      }
      .copy-btn {
        display: inline-flex;
        align-items: center;
        justify-content: center;
        gap: 4px;
        min-inline-size: 28px;
        min-block-size: 28px;
        padding: 4px 6px;
        border-radius: var(--lumi-radius-s);
        border: 1px solid var(--lumi-sys-color-on-surface-low);
        background: var(--lumi-sys-color-surface);
        color: var(--lumi-sys-color-on-surface);
        font: inherit;
        ${lumiType('caption')}
        cursor: pointer;
        transition: opacity 150ms ease, border-color 150ms ease, background-color 150ms ease;
      }
      .copy-btn:hover {
        border-color: var(--lumi-sys-color-primary);
        background: var(--lumi-sys-color-surface-container-high);
      }
      .copy-btn[data-copied] {
        border-color: var(--lumi-sys-color-primary);
        background: var(--lumi-sys-color-primary-container);
        color: var(--lumi-sys-color-on-primary-container);
      }
      .copy-btn[data-failed] {
        border-color: var(--lumi-sys-color-error);
        color: var(--lumi-sys-color-error);
      }
      .copy-tip {
        position: absolute;
        inset-block-end: calc(100% + 4px);
        inset-inline-end: 0;
        padding: 2px 8px;
        border-radius: var(--lumi-radius-s);
        background: var(--lumi-sys-color-inverse-surface, #1f2937);
        color: var(--lumi-sys-color-inverse-on-surface, #ffffff);
        ${lumiType('caption')}
        white-space: nowrap;
        pointer-events: none;
        opacity: 0;
        transition: opacity 150ms ease;
        z-index: 5;
      }
      .copy-tip.visible {
        opacity: 1;
      }
      @media (hover: hover) {
        .card-shell .card-copy-slot .copy-btn {
          opacity: 0;
        }
        .card-shell:hover .card-copy-slot .copy-btn,
        .card-shell:focus-within .card-copy-slot .copy-btn,
        .card-shell .card-copy-slot .copy-btn:focus-visible,
        .card-shell .card-copy-slot .copy-btn[data-copied],
        .card-shell .card-copy-slot .copy-btn[data-failed] {
          opacity: 1;
        }
      }
      @media (prefers-reduced-motion: reduce) {
        .copy-btn,
        .copy-tip,
        .card-shell {
          transition: opacity 1ms linear;
        }
      }

      .empty {
        padding: var(--lumi-space-xxl);
        text-align: center;
        display: flex;
        flex-direction: column;
        align-items: center;
        gap: var(--lumi-space-s);
        color: var(--lumi-text-muted);
      }
    `,
  ];

  @property({ attribute: false }) issues: ListedIssue[] = [];
  @property() selectedId = '';
  @property({ attribute: false }) filter: DispatchFilter = { ...EMPTY_DISPATCH_FILTER };

  @state() private copyFeedback: Record<string, CopyFeedbackState> = {};

  private copyTimers = new Map<string, number>();
  private lastAnnouncement = '';

  override disconnectedCallback() {
    super.disconnectedCallback();
    for (const timer of this.copyTimers.values()) {
      window.clearTimeout(timer);
    }
    this.copyTimers.clear();
  }

  private emitFilter(patch: Partial<DispatchFilter>) {
    const next: DispatchFilter = { ...this.filter, ...patch };
    this.filter = next;
    this.dispatchEvent(new DispatchFilterChangeEvent(next));
  }

  private toggleMatrixCell(role: string, surfaceId: string) {
    if (this.filter.role === role && this.filter.surface === surfaceId) {
      this.emitFilter({ role: '', surface: '' });
    } else {
      this.emitFilter({ role, surface: surfaceId });
    }
  }

  private toggleRole(role: string) {
    this.emitFilter({ role: this.filter.role === role ? '' : role });
  }

  private toggleSurface(surfaceId: string) {
    this.emitFilter({ surface: this.filter.surface === surfaceId ? '' : surfaceId });
  }

  private clearFilters() {
    this.emitFilter({
      role: '',
      surface: '',
      readyOnly: false,
      query: '',
    });
  }

  private async copyCommand(key: string, command: string, e: Event) {
    e.stopPropagation();
    let ok = false;
    try {
      await navigator.clipboard.writeText(command);
      ok = true;
    } catch {
      ok = false;
    }

    const prevTimer = this.copyTimers.get(key);
    if (prevTimer !== undefined) {
      window.clearTimeout(prevTimer);
    }

    // Append NBSP when repeating the exact previous message so VoiceOver announces it again.
    let message = ok ? 'Copied' : 'Copy failed';
    if (message === this.lastAnnouncement) {
      message += '\u00A0';
    }
    this.lastAnnouncement = message;

    this.copyFeedback = {
      ...this.copyFeedback,
      [key]: { status: ok ? 'copied' : 'failed', message },
    };

    const timer = window.setTimeout(() => {
      this.copyTimers.delete(key);
      const next = { ...this.copyFeedback };
      delete next[key];
      this.copyFeedback = next;
    }, 2000);
    this.copyTimers.set(key, timer);
  }

  private roleMenuItems(roles: string[]): LumiMenuItem[] {
    return [
      { type: 'header', label: 'Filter by role (assignee)' },
      {
        type: 'selection',
        selectionType: 'single',
        label: 'All roles',
        selected: this.filter.role === '',
        onSelect: () => this.emitFilter({ role: '' }),
      },
      ...roles.map(
        (role): LumiMenuItem => ({
          type: 'selection',
          selectionType: 'single',
          label: role === UNASSIGNED_ROLE ? 'Unassigned' : role,
          selected: this.filter.role === role,
          onSelect: () => this.emitFilter({ role }),
        }),
      ),
    ];
  }

  private namespaceMenuItems(namespaces: string[]): LumiMenuItem[] {
    return [
      { type: 'header', label: 'Label namespace' },
      ...namespaces.map(
        (ns): LumiMenuItem => ({
          type: 'selection',
          selectionType: 'single',
          label: `${ns}:*`,
          selected: this.filter.namespace === ns,
          onSelect: () => this.emitFilter({ namespace: ns, surface: '' }),
        }),
      ),
    ];
  }

  private activeSurfaceBdLabel(columns: SurfaceColumn[]): string {
    if (!this.filter.surface) return '';
    if (this.filter.surface === 'local-all') return 'surface:local-only';
    return columns.find((c) => c.id === this.filter.surface)?.bdLabel ?? '';
  }

  private renderCopyControl(
    key: string,
    command: string,
    ariaLabel: string,
    visibleText?: string,
  ) {
    const fb = this.copyFeedback[key];
    const iconName = fb?.status === 'copied' ? 'check' : 'copy';
    return html`
      <span class="copy-wrap">
        <button
          type="button"
          class="copy-btn focus-ring"
          aria-label=${ariaLabel}
          title=${command}
          ?data-copied=${fb?.status === 'copied'}
          ?data-failed=${fb?.status === 'failed'}
          @click=${(e: Event) => void this.copyCommand(key, command, e)}
        >
          ${renderIcon(iconName, 'xs')}
          ${visibleText ? html`<span>${visibleText}</span>` : nothing}
        </button>
        <span class="copy-tip ${fb ? 'visible' : ''}" role="status">${fb?.message ?? ''}</span>
      </span>
    `;
  }

  private renderCard(item: DispatchItem) {
    const { issue } = item;
    const isSelected = issue.id === this.selectedId;
    const claimCmd = formatClaimCommand(issue.id, item.role);
    return html`
      <div class="card-shell ${isSelected ? 'selected' : ''}">
        <button
          type="button"
          class="card-main state-layer focus-ring"
          @click=${() => this.dispatchEvent(new IssueSelectEvent(issue.id))}
        >
          <div class="meta">
            ${renderIcon(typeIcon(issue.issue_type), 'xs')}
            <span class="id">${issue.id}</span>
            <span class="spacer"></span>
            <lumi-badge tone=${stateBadgeTone(item.state)}>${stateBadgeLabel(item.state)}</lumi-badge>
            <lumi-badge tone=${priorityTone(issue.priority)}>P${issue.priority}</lumi-badge>
          </div>
          <div class="title">${issue.title}</div>
          <div class="badges">
            <lumi-badge tone=${item.surfaceTone}>${item.surfaceLabel}</lumi-badge>
            ${item.cloudGatedVerify && item.surfaceId !== 'local-cloud-gated'
              ? html`<lumi-badge tone="warning">verify:cloud-gated</lumi-badge>`
              : nothing}
            ${issue.parent ? html`<lumi-badge tone="default" icon="layers">${issue.parent}</lumi-badge>` : nothing}
          </div>
          ${item.activeBlockers.length
            ? html`<div class="blockers">Blocked by: ${item.activeBlockers.join(', ')}</div>`
            : nothing}
        </button>
        <div class="card-copy-slot">
          ${this.renderCopyControl(
            `card:${issue.id}`,
            claimCmd,
            `Copy bd claim command for ${issue.id}`,
          )}
        </div>
      </div>
    `;
  }

  private renderLane(lane: RoleLane, activeSurfaceLabel: string) {
    const displayRole = lane.role === UNASSIGNED_ROLE ? 'Unassigned' : lane.role;
    const readyCmd = formatLaneCommand(lane.role, activeSurfaceLabel);
    return html`
      <section class="lane" aria-label="Role lane ${displayRole}">
        <header class="lane-header">
          <div class="lane-title-group">
            ${renderIcon('person', 'xs')}
            <span class="lane-role">${displayRole}</span>
            <lumi-badge tone="positive">${lane.readyCount} ready</lumi-badge>
            ${lane.inProgressCount
              ? html`<lumi-badge tone="accent">${lane.inProgressCount} active</lumi-badge>`
              : nothing}
            ${lane.blockedCount
              ? html`<lumi-badge tone="error">${lane.blockedCount} blocked</lumi-badge>`
              : nothing}
          </div>
          ${this.renderCopyControl(
            `lane:${lane.role}`,
            readyCmd,
            `Copy bd ready command for ${displayRole}`,
            'bd ready',
          )}
        </header>
        <div class="lane-cards">
          ${repeat(lane.items, (it) => it.issue.id, (it) => this.renderCard(it))}
        </div>
      </section>
    `;
  }

  override render() {
    const ns = this.filter.namespace || DEFAULT_NAMESPACE;
    const namespaces = discoverNamespaces(this.issues);
    const { items, columns, roles, matrix, closedExcludedCount } = buildDispatchModel(this.issues, ns);
    const lanes = filterAndGroupLanes(items, this.filter);
    const activeSurfaceLabel = this.activeSurfaceBdLabel(columns);
    const hasFilters = Boolean(
      this.filter.role || this.filter.surface || this.filter.readyOnly || this.filter.query.trim(),
    );
    const showLocalPreset =
      ns === DEFAULT_NAMESPACE &&
      columns.some((c) => c.id === 'local-only' || c.id === 'local-cloud-gated');

    if (!items.length) {
      return html`
        <div class="empty">
          ${renderIcon('target', 'xl')}
          <lumi-text variant="body-large" muted>No active issues to dispatch.</lumi-text>
          ${closedExcludedCount
            ? html`<lumi-text variant="body-small" muted>
                ${closedExcludedCount} closed issues are excluded from dispatch readiness.
              </lumi-text>`
            : nothing}
        </div>
      `;
    }

    return html`
      <section class="matrix-section">
        <div class="matrix-header">
          <span class="matrix-caption-text" id="dispatch-matrix-caption">
            Role × ${ns === DEFAULT_NAMESPACE ? 'Execution Surface' : `${ns}:*`} Matrix
          </span>
          <span class="matrix-hint">
            Bold = ready / total active · click any cell to filter
            ${closedExcludedCount ? ` · ${closedExcludedCount} closed excluded` : ''}
          </span>
        </div>
        <div tabindex="0" role="region" aria-labelledby="dispatch-matrix-caption" class="matrix-wrapper">
          <table class="matrix">
            <caption>
              Active issue counts by role and ${ns} bucket
            </caption>
            <thead>
              <tr>
                <th scope="col">Role</th>
                ${columns.map((col) => html`<th scope="col">${col.shortLabel}</th>`)}
                <th scope="col">Total</th>
              </tr>
            </thead>
            <tbody>
              ${matrix.map(
                (row) => html`
                  <tr>
                    <th scope="row">
                      <button
                        type="button"
                        class="role-cell-btn focus-ring ${this.filter.role === row.role && !this.filter.surface ? 'active' : ''}"
                        @click=${() => this.toggleRole(row.role)}
                      >
                        ${row.role === UNASSIGNED_ROLE ? 'Unassigned' : row.role}
                      </button>
                    </th>
                    ${columns.map((col) => {
                      const cell = row.cells[col.id];
                      const active = this.filter.role === row.role && this.filter.surface === col.id;
                      return html`
                        <td data-label=${col.shortLabel}>
                          <button
                            type="button"
                            class="matrix-cell-btn focus-ring ${active ? 'active' : ''} ${cell.total === 0 ? 'zero' : ''}"
                            aria-label="${row.role} in ${col.label}: ${cell.ready} ready of ${cell.total} active"
                            @click=${() => this.toggleMatrixCell(row.role, col.id)}
                          >
                            <span class="cell-ready">${cell.ready}</span>
                            <span class="cell-total">/ ${cell.total}</span>
                          </button>
                        </td>
                      `;
                    })}
                    <td data-label="Total">
                      <button
                        type="button"
                        class="matrix-cell-btn focus-ring ${this.filter.role === row.role && !this.filter.surface ? 'active' : ''}"
                        aria-label="${row.role} total: ${row.total.ready} ready of ${row.total.total} active"
                        @click=${() => this.toggleRole(row.role)}
                      >
                        <span class="cell-ready">${row.total.ready}</span>
                        <span class="cell-total">/ ${row.total.total}</span>
                      </button>
                    </td>
                  </tr>
                `,
              )}
            </tbody>
          </table>
        </div>
      </section>

      <div class="filter-bar" role="toolbar" aria-label="Dispatch filters">
        <lumi-menu width="max-content" max-height="available" .items=${this.roleMenuItems(roles)}>
          <lumi-button slot="trigger" size="s" variant="on-surface" icon="person" trailing-icon="chevronDown">
            ${this.filter.role
              ? this.filter.role === UNASSIGNED_ROLE
                ? 'Unassigned'
                : this.filter.role
              : 'All roles'}
          </lumi-button>
        </lumi-menu>

        <lumi-menu .items=${this.namespaceMenuItems(namespaces)}>
          <lumi-button slot="trigger" size="s" variant="on-surface" icon="filterList" trailing-icon="chevronDown">
            ${ns}:*
          </lumi-button>
        </lumi-menu>

        <div class="facet-pills">
          ${showLocalPreset
            ? html`<lumi-togglable-button
                size="s"
                icon="devices"
                ?selected=${this.filter.surface === 'local-all'}
                @lumi-change=${(e: CustomEvent<{ selected: boolean }>) => {
                  e.preventDefault();
                  this.toggleSurface('local-all');
                }}
              >
                Local-Only (All)
              </lumi-togglable-button>`
            : nothing}
          ${columns.map(
            (col) => html`<lumi-togglable-button
              size="s"
              ?selected=${this.filter.surface === col.id}
              @lumi-change=${(e: CustomEvent<{ selected: boolean }>) => {
                e.preventDefault();
                this.toggleSurface(col.id);
              }}
            >
              ${col.shortLabel}
            </lumi-togglable-button>`,
          )}
        </div>

        <span class="ready-toggle">
          <lumi-checkbox
            ?checked=${this.filter.readyOnly}
            @lumi-change=${(e: CustomEvent<{ checked: boolean }>) =>
              this.emitFilter({ readyOnly: e.detail.checked })}
          >
            Ready only
          </lumi-checkbox>
        </span>

        <div class="search-slot">
          <lumi-search-bar
            placeholder="Filter ID, title, label…"
            .value=${this.filter.query}
            @input=${(e: Event) => this.emitFilter({ query: (e.currentTarget as LumiSearchBar).value })}
            @lumi-clear=${() => this.emitFilter({ query: '' })}
          ></lumi-search-bar>
        </div>

        ${hasFilters
          ? html`<lumi-button size="s" variant="on-surface" icon="close" @click=${this.clearFilters}>
              Clear
            </lumi-button>`
          : nothing}
      </div>

      ${lanes.length
        ? html`<div class="lanes">
            ${repeat(lanes, (l) => l.role, (l) => this.renderLane(l, activeSurfaceLabel))}
          </div>`
        : html`<div class="empty">
            <lumi-text variant="body-medium" muted>No active issues match the current filters.</lumi-text>
            <lumi-button size="s" variant="tonal" @click=${this.clearFilters}>Clear filters</lumi-button>
          </div>`}
    `;
  }
}
