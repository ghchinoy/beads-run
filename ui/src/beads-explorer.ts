import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';

// Web Awesome theme and the components used across the app. Components are
// imported explicitly (no autoloader), so no asset base path is needed.
import '@awesome.me/webawesome/dist/styles/themes/shoelace.css';
import '@awesome.me/webawesome/dist/components/badge/badge.js';
import '@awesome.me/webawesome/dist/components/button/button.js';
import '@awesome.me/webawesome/dist/components/callout/callout.js';
import '@awesome.me/webawesome/dist/components/card/card.js';
import '@awesome.me/webawesome/dist/components/dropdown/dropdown.js';
import '@awesome.me/webawesome/dist/components/dropdown-item/dropdown-item.js';
import '@awesome.me/webawesome/dist/components/format-date/format-date.js';
import '@awesome.me/webawesome/dist/components/icon/icon.js';
import '@awesome.me/webawesome/dist/components/option/option.js';
import '@awesome.me/webawesome/dist/components/progress-bar/progress-bar.js';
import '@awesome.me/webawesome/dist/components/select/select.js';
import '@awesome.me/webawesome/dist/components/slider/slider.js';
import '@awesome.me/webawesome/dist/components/spinner/spinner.js';
import '@awesome.me/webawesome/dist/components/split-panel/split-panel.js';
import '@awesome.me/webawesome/dist/components/switch/switch.js';
import '@awesome.me/webawesome/dist/components/tab/tab.js';
import '@awesome.me/webawesome/dist/components/tab-group/tab-group.js';
import '@awesome.me/webawesome/dist/components/tab-panel/tab-panel.js';
import '@awesome.me/webawesome/dist/components/tag/tag.js';
import '@awesome.me/webawesome/dist/components/tree/tree.js';
import '@awesome.me/webawesome/dist/components/tree-item/tree-item.js';

import './beads-board';
import './beads-details';
import './beads-tree';
import {
  fetchIssue,
  fetchIssues,
  fetchProjects,
  syncProject,
  type IssueDetails,
  type ListedIssue,
} from './api';
import { IssueSelectEvent } from './presentation';

const VIEWS = ['tree', 'graph', 'board', 'timeline'] as const;
type View = (typeof VIEWS)[number];

/**
 * The graph (Cytoscape + ELK) and timeline (ECharts) views are heavy, so they
 * are code-split and loaded the first time they are shown. The elements
 * upgrade in place once their module has been defined.
 */
const LAZY_VIEWS: Partial<Record<View, () => Promise<unknown>>> = {
  graph: () => import('./beads-graph'),
  timeline: () => import('./beads-timeline'),
};

const CADENCES = [
  { ms: 5_000, label: '5 seconds' },
  { ms: 10_000, label: '10 seconds' },
  { ms: 30_000, label: '30 seconds' },
  { ms: 60_000, label: '60 seconds' },
  { ms: 0, label: 'Off' },
];

/**
 * Application shell: project picker, view tabs, and the issue detail pane.
 * State that is worth sharing (project, view, filter, selection) lives in the
 * URL query string so links are bookmarkable.
 */
@customElement('beads-explorer')
export class BeadsExplorer extends LitElement {
  static styles = css`
    :host {
      display: flex;
      flex-direction: column;
      height: 100vh;
      box-sizing: border-box;
      padding: var(--wa-space-l);
      gap: var(--wa-space-m);
    }
    .header {
      display: flex;
      gap: var(--wa-space-m);
      align-items: flex-end;
      flex-wrap: wrap;
    }
    .header wa-select {
      min-width: 250px;
    }
    .spacer {
      flex: 1;
    }
    wa-split-panel {
      flex: 1;
      min-height: 0;
      --divider-width: 6px;
      --min: 320px;
    }
    .panel {
      background: var(--wa-color-surface-default);
      border: 1px solid var(--wa-color-surface-border);
      border-radius: var(--wa-border-radius-m);
      height: 100%;
      box-sizing: border-box;
      overflow: auto;
    }
    .details {
      padding: var(--wa-space-l);
    }
    wa-tab-group {
      height: 100%;
    }
    wa-tab-group::part(base) {
      height: 100%;
      display: flex;
      flex-direction: column;
    }
    wa-tab-group::part(body) {
      flex: 1;
      min-height: 0;
      overflow: auto;
    }
    wa-tab-panel[active] {
      display: block;
      height: 100%;
    }
    wa-tab-panel::part(base) {
      height: 100%;
      box-sizing: border-box;
    }
    .empty {
      display: flex;
      flex-direction: column;
      align-items: center;
      justify-content: center;
      gap: var(--wa-space-m);
      height: 100%;
      color: var(--wa-color-text-quiet);
      text-align: center;
    }
    .empty wa-icon {
      font-size: 3rem;
    }
    .center {
      display: flex;
      justify-content: center;
      padding: var(--wa-space-xl);
      font-size: 2rem;
    }
  `;

  @state() private projects: string[] = [];
  @state() private projectId = '';
  @state() private view: View = 'tree';
  @state() private showAll = false;
  @state() private issues: ListedIssue[] = [];
  @state() private selectedId = '';
  @state() private selected: IssueDetails | null = null;
  @state() private loading = false;
  @state() private detailsLoading = false;
  @state() private syncing = false;
  @state() private error = '';
  @state() private notice = '';
  @state() private refreshCadence = 10_000;
  /** Bumped on every refresh so self-fetching views reload. */
  @state() private refreshKey = 0;

  private refreshTimer?: number;

  connectedCallback() {
    super.connectedCallback();
    this.readURL();
    this.addEventListener(IssueSelectEvent.eventName, this.onIssueSelect);
    void this.init();
  }

  disconnectedCallback() {
    super.disconnectedCallback();
    this.removeEventListener(IssueSelectEvent.eventName, this.onIssueSelect);
    window.clearInterval(this.refreshTimer);
  }

  private async init() {
    try {
      this.projects = await fetchProjects();
    } catch (e) {
      this.error = `Failed to load projects: ${errorMessage(e)}`;
    }
    if (this.projectId) {
      await this.loadIssues();
      if (this.selectedId) void this.loadDetails(this.selectedId);
    }
    this.startAutoRefresh();
  }

  private readURL() {
    const params = new URLSearchParams(location.search);
    this.projectId = params.get('project') ?? '';
    const view = params.get('view') as View | null;
    if (view && VIEWS.includes(view)) this.view = view;
    this.showAll = params.get('all') === 'true';
    this.selectedId = params.get('issue') ?? '';
  }

  private writeURL() {
    const params = new URLSearchParams();
    if (this.projectId) params.set('project', this.projectId);
    if (this.view !== 'tree') params.set('view', this.view);
    if (this.showAll) params.set('all', 'true');
    if (this.selectedId) params.set('issue', this.selectedId);
    const query = params.toString();
    history.replaceState(null, '', query ? `?${query}` : location.pathname);
  }

  private startAutoRefresh() {
    window.clearInterval(this.refreshTimer);
    if (this.refreshCadence <= 0) return;
    this.refreshTimer = window.setInterval(() => {
      if (this.projectId && !this.loading && document.visibilityState === 'visible') {
        void this.loadIssues(true);
      }
    }, this.refreshCadence);
  }

  private async loadIssues(silent = false) {
    if (!this.projectId) return;
    if (!silent) this.loading = true;
    try {
      this.issues = await fetchIssues(this.projectId, this.showAll);
      this.refreshKey++;
      this.error = '';
    } catch (e) {
      this.error = `Failed to load issues: ${errorMessage(e)}`;
    } finally {
      this.loading = false;
    }
  }

  private async loadDetails(issueId: string) {
    this.detailsLoading = true;
    try {
      const details = await fetchIssue(this.projectId, issueId);
      // Ignore stale responses if the user selected something else meanwhile.
      if (issueId === this.selectedId) this.selected = details;
    } catch (e) {
      if (issueId === this.selectedId) {
        this.selected = null;
        this.error = `Failed to load ${issueId}: ${errorMessage(e)}`;
      }
    } finally {
      this.detailsLoading = false;
    }
  }

  private onIssueSelect = (e: IssueSelectEvent) => {
    if (e.issueId === this.selectedId && this.selected) return;
    this.selectedId = e.issueId;
    this.writeURL();
    void this.loadDetails(e.issueId);
  };

  private onProjectChange(e: Event) {
    this.projectId = (e.target as HTMLSelectElement).value;
    this.issues = [];
    this.selectedId = '';
    this.selected = null;
    this.writeURL();
    void this.loadIssues();
  }

  private onShowAllChange(e: Event) {
    this.showAll = (e.target as HTMLInputElement).checked;
    this.writeURL();
    void this.loadIssues();
  }

  private onTabShow(e: CustomEvent<{ name: string }>) {
    const name = e.detail.name as View;
    if (VIEWS.includes(name) && name !== this.view) {
      this.view = name;
      this.writeURL();
    }
  }

  private onCadenceSelect(e: CustomEvent<{ item: HTMLElement & { value: string } }>) {
    this.refreshCadence = Number.parseInt(e.detail.item.value, 10);
    this.startAutoRefresh();
  }

  private async onSync() {
    this.syncing = true;
    this.notice = '';
    try {
      await syncProject(this.projectId);
      this.notice = 'Synced with remote.';
      await this.loadIssues(true);
    } catch (e) {
      this.error = `Sync failed: ${errorMessage(e)}`;
    } finally {
      this.syncing = false;
    }
  }

  private renderView(view: View) {
    if (view !== this.view) return nothing; // Only the active view is mounted.
    void LAZY_VIEWS[view]?.();
    if (!this.projectId) {
      return html`<div class="empty">
        <wa-icon name="folder-open"></wa-icon>
        <p>Select a project to begin.</p>
      </div>`;
    }
    if (this.loading && !this.issues.length) {
      return html`<div class="center"><wa-spinner></wa-spinner></div>`;
    }
    switch (view) {
      case 'tree':
        return html`<beads-tree .issues=${this.issues} .selectedId=${this.selectedId}></beads-tree>`;
      case 'board':
        return html`<beads-board
          .issues=${this.issues}
          .selectedId=${this.selectedId}
          ?showClosed=${this.showAll}
        ></beads-board>`;
      case 'graph':
        return html`<beads-graph
          .projectId=${this.projectId}
          ?showAll=${this.showAll}
          .refreshKey=${this.refreshKey}
          .selectedId=${this.selectedId}
        ></beads-graph>`;
      case 'timeline':
        return html`<beads-timeline
          .projectId=${this.projectId}
          .refreshKey=${this.refreshKey}
        ></beads-timeline>`;
    }
  }

  render() {
    return html`
      <div class="header">
        <wa-select
          label="Project"
          placeholder="Select a project"
          .value=${this.projectId}
          @change=${this.onProjectChange}
        >
          ${this.projects.map((p) => html`<wa-option value=${p}>${p}</wa-option>`)}
        </wa-select>
        <wa-button
          variant="brand"
          ?disabled=${!this.projectId}
          ?loading=${this.loading}
          @click=${() => this.loadIssues()}
        >
          <wa-icon slot="start" name="rotate"></wa-icon>Refresh
        </wa-button>
        <wa-switch ?checked=${this.showAll} @change=${this.onShowAllChange}>Include closed</wa-switch>
        <span class="spacer"></span>
        <wa-button
          appearance="outlined"
          ?disabled=${!this.projectId}
          ?loading=${this.syncing}
          @click=${this.onSync}
        >
          <wa-icon slot="start" name="cloud-arrow-up"></wa-icon>Sync
        </wa-button>
        <wa-dropdown @wa-select=${this.onCadenceSelect}>
          <wa-button slot="trigger" appearance="plain" with-caret>
            <wa-icon slot="start" name="clock"></wa-icon>Auto-refresh
          </wa-button>
          ${CADENCES.map(
            (c) => html`<wa-dropdown-item
              value=${String(c.ms)}
              type="checkbox"
              ?checked=${this.refreshCadence === c.ms}
              >${c.label}</wa-dropdown-item
            >`,
          )}
        </wa-dropdown>
      </div>

      ${this.error
        ? html`<wa-callout variant="danger">
            <wa-icon slot="icon" name="circle-exclamation"></wa-icon>${this.error}
          </wa-callout>`
        : nothing}
      ${this.notice
        ? html`<wa-callout variant="success">
            <wa-icon slot="icon" name="circle-check"></wa-icon>${this.notice}
          </wa-callout>`
        : nothing}

      <wa-split-panel position="60">
        <div slot="start" class="panel">
          <wa-tab-group .active=${this.view} @wa-tab-show=${this.onTabShow}>
            <wa-tab panel="tree"><wa-icon name="sitemap"></wa-icon>&nbsp;Tree</wa-tab>
            <wa-tab panel="graph"><wa-icon name="diagram-project"></wa-icon>&nbsp;Graph</wa-tab>
            <wa-tab panel="board"><wa-icon name="table-columns"></wa-icon>&nbsp;Board</wa-tab>
            <wa-tab panel="timeline"><wa-icon name="chart-gantt"></wa-icon>&nbsp;Timeline</wa-tab>
            ${VIEWS.map((v) => html`<wa-tab-panel name=${v}>${this.renderView(v)}</wa-tab-panel>`)}
          </wa-tab-group>
        </div>
        <div slot="end" class="panel details">
          ${this.detailsLoading
            ? html`<div class="center"><wa-spinner></wa-spinner></div>`
            : this.selected
              ? html`<beads-details .issue=${this.selected}></beads-details>`
              : html`<div class="empty">
                  <wa-icon name="file-lines"></wa-icon>
                  <p>Select an issue to see details.</p>
                </div>`}
        </div>
      </wa-split-panel>
    `;
  }
}

function errorMessage(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}
