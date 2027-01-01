import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';

// Lustrous fonts and theme tokens loaded at document level.
import '@ghchinoy/lustrous-lit/fonts.css';
import '@ghchinoy/lustrous-lit/theme.css';

import {
  LustrousViewportController,
  lustrousBase,
  lustrousFocusRing,
  lustrousType,
  readLustrousThemePreference,
  setLustrousTheme,
  type LustrousThemePreference,
} from '@ghchinoy/lustrous-lit/theme';
import { renderIcon } from '@ghchinoy/lustrous-lit/components/lustrous-icon';
import type { LustrousMenuItem } from '@ghchinoy/lustrous-lit/components/lustrous-menu';
import type { LustrousTabItem } from '@ghchinoy/lustrous-lit/components/lustrous-tabs';

import {
  add,
  bolt,
  check,
  checkBox,
  checkCircle,
  chevronDown,
  clock,
  close,
  code,
  compass,
  contrast,
  copy,
  database,
  devices,
  filterList,
  flag,
  folderOpen,
  info,
  layers,
  lock,
  networkNode,
  person,
  refresh,
  registerLustrousIcons,
  remove,
  settingsAlt,
  sync,
  target,
  terminal,
  verifiedUser,
  warning,
} from '@ghchinoy/lustrous-lit/icons';

registerLustrousIcons({
  add,
  bolt,
  check,
  checkBox,
  checkCircle,
  chevronDown,
  clock,
  close,
  code,
  compass,
  contrast,
  copy,
  database,
  devices,
  filterList,
  flag,
  folderOpen,
  info,
  layers,
  lock,
  networkNode,
  person,
  refresh,
  remove,
  settingsAlt,
  sync,
  target,
  terminal,
  verifiedUser,
  warning,
});

import '@ghchinoy/lustrous-lit/components/lustrous-badge';
import '@ghchinoy/lustrous-lit/components/lustrous-banner';
import '@ghchinoy/lustrous-lit/components/lustrous-box';
import '@ghchinoy/lustrous-lit/components/lustrous-button';
import '@ghchinoy/lustrous-lit/components/lustrous-dialog';
import '@ghchinoy/lustrous-lit/components/lustrous-flex';
import '@ghchinoy/lustrous-lit/components/lustrous-icon-button';
import '@ghchinoy/lustrous-lit/components/lustrous-menu';
import '@ghchinoy/lustrous-lit/components/lustrous-side-panel';
import '@ghchinoy/lustrous-lit/components/lustrous-skeleton';
import '@ghchinoy/lustrous-lit/components/lustrous-switch';
import '@ghchinoy/lustrous-lit/components/lustrous-tabs';
import '@ghchinoy/lustrous-lit/components/lustrous-text';
import '@ghchinoy/lustrous-lit/components/lustrous-text-input';
import '@ghchinoy/lustrous-lit/components/lustrous-tooltip';
import type { LustrousTextInput } from '@ghchinoy/lustrous-lit/components/lustrous-text-input';

import './beads-board';
import './beads-deployment-dialog';
import './beads-details';
import './beads-dispatch';
import './beads-tree';
import { BoardFilterChangeEvent } from './beads-board';
import { EMPTY_BOARD_FILTER, type BoardFilter } from './board-filter';
import {
  DispatchFilterChangeEvent,
} from './beads-dispatch';
import {
  DEFAULT_NAMESPACE,
  EMPTY_DISPATCH_FILTER,
  type DispatchFilter,
} from './dispatch-model';
import {
  fetchIssue,
  fetchProjectCatalog,
  fetchProjectIssues,
  fetchServiceInfo,
  formatApiError,
  formatProjectLabel,
  getGitHubTokenEntry,
  hasGitHubToken,
  isGitHubProjectId,
  isSchemaApiError,
  parseGitHubInput,
  setGitHubTokenForProject,
  syncProject,
  type ApiError,
  type IssueDetails,
  type ListedIssue,
  type ServiceInfo,
} from './api';
import { IssueSelectEvent } from './presentation';

const VIEWS = ['tree', 'graph', 'board', 'dispatch', 'timeline'] as const;
type View = (typeof VIEWS)[number];

const VIEW_TABS: LustrousTabItem[] = [
  { value: 'tree', label: 'Tree' },
  { value: 'graph', label: 'Graph' },
  { value: 'board', label: 'Board' },
  { value: 'dispatch', label: 'Dispatch' },
  { value: 'timeline', label: 'Timeline' },
];

const THEME_STORAGE_KEY = 'beads-run-theme';
const RECENT_GH_STORAGE_KEY = 'beads-run-recent-github';
const MAX_RECENT_GH = 8;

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
  { ms: 60_000, label: '1 minute' },
  { ms: 120_000, label: '2 minutes' },
  { ms: 300_000, label: '5 minutes' },
  { ms: 600_000, label: '10 minutes' },
  { ms: 0, label: 'Off' },
];

/**
 * Application shell: project picker, view tabs, and the issue detail side panel.
 * State that is worth sharing (project, view, filter, selection) lives in the
 * URL query string so links are bookmarkable.
 */
@customElement('beads-explorer')
export class BeadsExplorer extends LitElement {
  static override styles = [
    lustrousBase,
    lustrousFocusRing,
    css`
      :host {
        display: flex;
        flex-direction: column;
        height: 100vh;
        box-sizing: border-box;
        background-color: var(--lustrous-color-background);
        color: var(--lustrous-color-on-background);
      }
      header.topbar {
        display: flex;
        align-items: center;
        gap: var(--lustrous-space-m);
        flex-wrap: wrap;
        padding: var(--lustrous-space-m) var(--lustrous-space-xl);
        border-bottom: 1px solid var(--lustrous-color-on-surface-low);
        background: var(--lustrous-color-surface);
      }
      .brand {
        display: flex;
        align-items: center;
        gap: var(--lustrous-space-s);
        margin-inline-end: var(--lustrous-space-s);
      }
      .brand-title {
        ${lustrousType('body-large-emphasized')}
      }
      .brand-version-label {
        font-family: var(--lustrous-font-code);
      }
      .spacer {
        flex: 1;
      }
      .project-controls {
        display: flex;
        align-items: center;
        gap: var(--lustrous-space-s);
        flex-wrap: wrap;
      }
      .alerts {
        padding-inline: var(--lustrous-space-xl);
      }
      .alerts:not(:empty) {
        padding-top: var(--lustrous-space-m);
      }
      .workspace {
        flex: 1;
        min-height: 0;
        display: grid;
        grid-template-columns: minmax(0, 1fr);
      }
      .workspace.split {
        grid-template-columns: minmax(0, 1fr) 440px;
      }
      .workspace.takeover .main-pane {
        display: none;
      }
      .main-pane {
        display: flex;
        flex-direction: column;
        min-height: 0;
        padding: var(--lustrous-space-l) var(--lustrous-space-xl);
        gap: var(--lustrous-space-m);
      }
      .view-header {
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: var(--lustrous-space-m);
        flex-wrap: wrap;
      }
      .view-nav {
        display: flex;
        align-items: center;
        gap: var(--lustrous-space-m);
        flex-wrap: wrap;
      }
      .view-controls {
        display: flex;
        align-items: center;
        gap: var(--lustrous-space-m);
        flex-wrap: wrap;
      }
      .refresh-cluster {
        display: flex;
        align-items: center;
        gap: var(--lustrous-space-xs);
      }
      .control-divider {
        width: 0;
        height: 20px;
        border-inline-start: 1px solid var(--lustrous-color-on-surface-low);
      }
      lustrous-tooltip {
        --lustrous-tooltip-max-width: 240px;
      }
      @media (max-width: 768px) {
        header.topbar {
          padding: var(--lustrous-space-s) var(--lustrous-space-m);
          gap: var(--lustrous-space-s);
        }
        .alerts {
          padding-inline: var(--lustrous-space-m);
        }
        .main-pane {
          padding: var(--lustrous-space-m);
          gap: var(--lustrous-space-s);
        }
        .view-header {
          gap: var(--lustrous-space-s);
        }
        .view-controls {
          width: 100%;
          justify-content: space-between;
          gap: var(--lustrous-space-s);
        }
        .control-divider {
          display: none;
        }
      }
      .view-surface {
        flex: 1;
        min-height: 0;
        background: var(--lustrous-color-surface);
        border: 1px solid var(--lustrous-color-on-surface-low);
        border-radius: var(--lustrous-radius-xl);
        padding: var(--lustrous-space-l);
        overflow: auto;
        box-sizing: border-box;
      }
      .empty {
        display: flex;
        flex-direction: column;
        align-items: center;
        justify-content: center;
        gap: var(--lustrous-space-m);
        height: 100%;
        color: var(--lustrous-text-muted);
        text-align: center;
      }
      .onboarding-card {
        display: flex;
        flex-direction: column;
        align-items: center;
        gap: var(--lustrous-space-s);
        max-width: 640px;
        padding: var(--lustrous-space-m);
        border: 1px solid var(--lustrous-color-on-surface-low);
        border-radius: var(--lustrous-radius-l);
        background: var(--lustrous-color-background);
      }
      .onboarding-cmd {
        font-family: var(--lustrous-font-code);
        font-size: 0.85em;
        word-break: break-all;
        user-select: all;
        color: var(--lustrous-color-on-surface);
      }
      .schema-gate {
        display: flex;
        flex-direction: column;
        align-items: center;
        justify-content: center;
        height: 100%;
        padding: var(--lustrous-space-l);
      }
      .schema-gate-card {
        display: flex;
        flex-direction: column;
        gap: var(--lustrous-space-m);
        width: 100%;
        max-width: 680px;
        padding: var(--lustrous-space-xl);
        border: 1px solid var(--lustrous-color-warning);
        border-radius: var(--lustrous-radius-xl);
        background: var(--lustrous-color-background);
      }
      .schema-gate-card.mismatch {
        border-color: var(--lustrous-color-error);
      }
      .schema-gate-header {
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: var(--lustrous-space-s);
        flex-wrap: wrap;
      }
      .schema-gate-title {
        display: flex;
        align-items: center;
        gap: var(--lustrous-space-s);
        color: var(--lustrous-color-on-surface);
      }
      .schema-runtime-meta {
        display: flex;
        align-items: center;
        gap: var(--lustrous-space-s);
        flex-wrap: wrap;
      }
      .schema-remediation {
        display: flex;
        flex-direction: column;
        gap: var(--lustrous-space-s);
        padding: var(--lustrous-space-m);
        border: 1px solid var(--lustrous-color-on-surface-low);
        border-radius: var(--lustrous-radius-l);
        background: var(--lustrous-color-surface);
      }
      .schema-remediation-label {
        display: flex;
        align-items: center;
        gap: var(--lustrous-space-xs);
        color: var(--lustrous-text-muted);
        ${lustrousType('body-small-emphasized')}
      }
      .schema-cmd {
        margin: 0;
        padding: var(--lustrous-space-s) var(--lustrous-space-m);
        border-radius: var(--lustrous-radius-m);
        background: var(--lustrous-color-background);
        font-family: var(--lustrous-font-code);
        ${lustrousType('body-small')}
        color: var(--lustrous-color-on-surface);
        white-space: pre-wrap;
        word-break: break-word;
        user-select: all;
      }
      .schema-actions {
        display: flex;
        align-items: center;
        gap: var(--lustrous-space-s);
        flex-wrap: wrap;
      }
      .skeleton-stack {
        display: flex;
        flex-direction: column;
        gap: var(--lustrous-space-m);
        padding: var(--lustrous-space-m);
      }
      .panel-id {
        ${lustrousType('body-small-emphasized')}
        font-family: var(--lustrous-font-code);
        color: var(--lustrous-text-muted);
      }
    `,
  ];

  private readonly viewport = new LustrousViewportController(this);

  @state() private projects: string[] = [];
  @state() private githubProjects: string[] = [];
  @state() private recentGithubProjects: string[] = [];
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
  @state() private schemaError: ApiError | null = null;
  @state() private copiedRemediation = false;
  @state() private notice = '';
  @state() private schemaDrift = false;
  @state() private schemaDriftDismissedFor = '';
  @state() private appVersion = '';
  @state() private serviceInfo: ServiceInfo | null = null;
  @state() private deploymentDialogOpen = false;
  @state() private copiedOnboarding = false;
  @state() private refreshCadence = 60_000;
  @state() private theme: LustrousThemePreference = readLustrousThemePreference(THEME_STORAGE_KEY);
  @state() private githubDialogOpen = false;
  @state() private githubDialogEditing = false;
  @state() private githubInput = '';
  @state() private githubTokenInput = '';
  @state() private githubRememberToken = false;
  @state() private githubInputError: string | null = null;
  @state() private boardFilter: BoardFilter = { ...EMPTY_BOARD_FILTER };
  @state() private dispatchFilter: DispatchFilter = { ...EMPTY_DISPATCH_FILTER };
  /** Bumped on every refresh so self-fetching views reload. */
  @state() private refreshKey = 0;

  private refreshTimer?: number;
  private catalogRefreshing = false;

  override connectedCallback() {
    super.connectedCallback();
    setLustrousTheme(this.theme, { storageKey: THEME_STORAGE_KEY });
    this.recentGithubProjects = loadRecentGitHubProjects();
    this.readURL();
    this.addEventListener(IssueSelectEvent.eventName, this.onIssueSelect);
    void this.init();
  }

  override disconnectedCallback() {
    super.disconnectedCallback();
    this.removeEventListener(IssueSelectEvent.eventName, this.onIssueSelect);
    window.clearInterval(this.refreshTimer);
  }

  private async init() {
    void fetchServiceInfo()
      .then((info) => {
        this.serviceInfo = info;
        if (info.version) this.appVersion = info.version;
      })
      .catch(() => {
        // Non-fatal: discovery metadata and version badge are optional.
      });
    try {
      const catalog = await fetchProjectCatalog();
      this.projects = catalog.projects;
      this.githubProjects = catalog.github_projects;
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
    const ghParam = params.get('github');
    const parsedGH = ghParam ? parseGitHubInput(ghParam) : null;
    this.projectId = parsedGH ?? params.get('project') ?? '';
    const view = params.get('view') as View | null;
    if (view && VIEWS.includes(view)) this.view = view;
    this.showAll = params.get('all') === 'true';
    this.selectedId = params.get('issue') ?? '';
    this.boardFilter = {
      query: this.view === 'board' ? (params.get('q') ?? '') : '',
      assignee: this.view === 'board' ? (params.get('assignee') ?? '') : '',
    };
    this.dispatchFilter = {
      role: params.get('role') ?? '',
      surface: params.get('surface') ?? '',
      readyOnly: params.get('ready') === 'true',
      namespace: params.get('ns') || DEFAULT_NAMESPACE,
      query: this.view === 'dispatch' ? (params.get('q') ?? '') : '',
    };
  }

  private writeURL() {
    const params = new URLSearchParams();
    if (this.projectId) params.set('project', this.projectId);
    if (this.view !== 'tree') params.set('view', this.view);
    if (this.showAll) params.set('all', 'true');
    if (this.selectedId) params.set('issue', this.selectedId);
    if (this.view === 'board') {
      if (this.boardFilter.query) params.set('q', this.boardFilter.query);
      if (this.boardFilter.assignee) params.set('assignee', this.boardFilter.assignee);
    }
    if (this.view === 'dispatch') {
      if (this.dispatchFilter.role) params.set('role', this.dispatchFilter.role);
      if (this.dispatchFilter.surface) params.set('surface', this.dispatchFilter.surface);
      if (this.dispatchFilter.readyOnly) params.set('ready', 'true');
      if (this.dispatchFilter.namespace && this.dispatchFilter.namespace !== DEFAULT_NAMESPACE) {
        params.set('ns', this.dispatchFilter.namespace);
      }
      if (this.dispatchFilter.query) params.set('q', this.dispatchFilter.query);
    }
    const query = params.toString();
    history.replaceState(null, '', query ? `?${query}` : location.pathname);
  }

  private rememberGitHubProject(id: string) {
    if (!isGitHubProjectId(id) || this.githubProjects.includes(id)) return;
    const next = [id, ...this.recentGithubProjects.filter((p) => p !== id)].slice(0, MAX_RECENT_GH);
    this.recentGithubProjects = next;
    saveRecentGitHubProjects(next);
  }

  private removeRecentGitHubProject(id: string) {
    setGitHubTokenForProject(id, '', false);
    const next = this.recentGithubProjects.filter((p) => p !== id);
    this.recentGithubProjects = next;
    saveRecentGitHubProjects(next);
    if (this.projectId === id) {
      this.projectId = '';
      this.issues = [];
      this.selectedId = '';
      this.selected = null;
      this.error = '';
      this.schemaError = null;
      this.writeURL();
    }
  }

  private clearRecentGitHubProjects() {
    this.recentGithubProjects = [];
    saveRecentGitHubProjects([]);
  }

  private openGitHubDialog(editProjectId?: string) {
    const targetId = editProjectId && isGitHubProjectId(editProjectId) ? editProjectId : '';
    this.githubDialogEditing = Boolean(targetId);
    this.githubInput = targetId ? formatProjectLabel(targetId) : '';
    const entry = getGitHubTokenEntry(targetId || undefined);
    this.githubTokenInput = entry.token;
    this.githubRememberToken = entry.remembered;
    this.githubInputError = null;
    this.githubDialogOpen = true;
  }

  private submitGitHubInput(): boolean {
    const parsed = parseGitHubInput(this.githubInput);
    if (!parsed) {
      this.githubInputError = 'Enter owner/repo or a https://github.com/owner/repo URL.';
      return false;
    }
    setGitHubTokenForProject(parsed, this.githubTokenInput, this.githubRememberToken);
    this.githubInputError = null;
    this.githubDialogOpen = false;
    this.rememberGitHubProject(parsed);
    if (parsed === this.projectId) {
      void this.loadIssues();
    } else {
      this.selectProject(parsed);
    }
    return true;
  }

  private onGitHubDialogAction(e: CustomEvent<{ action: 'primary' | 'secondary' }>) {
    if (e.target !== e.currentTarget) return;
    if (e.detail.action === 'primary') {
      if (!this.submitGitHubInput()) {
        e.preventDefault();
      }
    } else {
      this.githubDialogOpen = false;
    }
  }

  private onGitHubInputKeydown(e: KeyboardEvent) {
    if (e.key === 'Enter') {
      e.preventDefault();
      this.submitGitHubInput();
    }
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
      const result = await fetchProjectIssues(this.projectId, this.showAll);
      this.issues = result.issues;
      this.schemaDrift = result.schemaDrift;
      if (isGitHubProjectId(this.projectId)) {
        this.rememberGitHubProject(this.projectId);
      }
      this.refreshKey++;
      this.error = '';
      this.schemaError = null;
    } catch (e) {
      if (isSchemaApiError(e)) {
        this.schemaError = e;
        this.error = '';
      } else {
        this.schemaError = null;
        this.error = `Failed to load issues: ${errorMessage(e)}`;
      }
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
        if (isSchemaApiError(e)) {
          this.schemaError = e;
          this.error = '';
        } else {
          this.error = `Failed to load ${issueId}: ${errorMessage(e)}`;
        }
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

  private closeDetails() {
    this.selectedId = '';
    this.selected = null;
    this.writeURL();
  }

  private selectProject(projectId: string) {
    if (projectId === this.projectId) return;
    this.projectId = projectId;
    this.issues = [];
    this.schemaDrift = false;
    this.error = '';
    this.schemaError = null;
    this.selectedId = '';
    this.selected = null;
    this.boardFilter = { ...EMPTY_BOARD_FILTER };
    this.dispatchFilter = { ...EMPTY_DISPATCH_FILTER };
    this.writeURL();
    void this.loadIssues();
  }

  private onBoardFilterChange(e: BoardFilterChangeEvent) {
    this.boardFilter = e.filter;
    this.writeURL();
  }

  private onDispatchFilterChange(e: DispatchFilterChangeEvent) {
    this.dispatchFilter = e.filter;
    this.writeURL();
  }

  private onShowAllChange(e: CustomEvent<{ checked: boolean }>) {
    this.showAll = e.detail.checked;
    this.writeURL();
    void this.loadIssues();
  }

  private onTabChange(e: CustomEvent<{ value: string }>) {
    if (e.target !== e.currentTarget) return;
    const name = e.detail.value as View;
    if (VIEWS.includes(name) && name !== this.view) {
      this.view = name;
      this.writeURL();
    }
  }

  private setCadence(ms: number) {
    this.refreshCadence = ms;
    this.startAutoRefresh();
  }

  private setThemePreference(pref: LustrousThemePreference) {
    this.theme = pref;
    setLustrousTheme(pref, { storageKey: THEME_STORAGE_KEY });
  }

  private async refreshProjectCatalog(force = true): Promise<string[]> {
    const prevProjects = this.projects;
    const catalog = await fetchProjectCatalog(force);
    const added = catalog.projects.filter((p) => !prevProjects.includes(p));
    if (!stringArraysEqual(this.projects, catalog.projects)) {
      this.projects = catalog.projects;
    }
    if (!stringArraysEqual(this.githubProjects, catalog.github_projects)) {
      this.githubProjects = catalog.github_projects;
    }
    return added;
  }

  private async refreshCatalogSilently() {
    if (this.catalogRefreshing) return;
    this.catalogRefreshing = true;
    try {
      await this.refreshProjectCatalog(true);
    } catch {
      // Non-fatal: keep showing the last known project list when opening the menu.
    } finally {
      this.catalogRefreshing = false;
    }
  }

  private onProjectMenuToggle(e: CustomEvent<{ open: boolean }>) {
    if (e.target !== e.currentTarget || !e.detail.open) return;
    void this.refreshCatalogSilently();
  }

  private async onSync() {
    this.syncing = true;
    this.notice = '';
    try {
      if (this.projectId) {
        await syncProject(this.projectId);
        let added: string[] = [];
        try {
          added = await this.refreshProjectCatalog(true);
        } catch {
          // Non-fatal: the project sync itself succeeded; keep existing project list.
        }
        const baseNotice = isGitHubProjectId(this.projectId)
          ? 'Pulled latest .beads/issues.jsonl from GitHub.'
          : 'Synced project with GCS Dolt remote.';
        this.notice = formatSyncNotice(baseNotice, added);
        await this.loadIssues(true);
      } else {
        const added = await this.refreshProjectCatalog(true);
        this.error = '';
        this.notice =
          added.length > 0
            ? formatSyncNotice('Refreshed GCS project list.', added)
            : 'Refreshed GCS project list. No new projects found.';
      }
    } catch (e) {
      if (this.projectId) {
        void this.refreshCatalogSilently();
      }
      if (isSchemaApiError(e)) {
        this.schemaError = e;
        this.error = '';
      } else {
        this.error = `Sync failed: ${errorMessage(e)}`;
      }
    } finally {
      this.syncing = false;
    }
  }

  private projectMenuItems(): LustrousMenuItem[] {
    const items: LustrousMenuItem[] = [];
    if (this.projects.length > 0) {
      items.push(
        { type: 'header', label: 'Federated Projects (GCS)' },
        ...this.projects.map(
          (p): LustrousMenuItem => ({
            type: 'selection',
            selectionType: 'single',
            label: p,
            icon: 'database',
            selected: p === this.projectId,
            onSelect: () => this.selectProject(p),
          }),
        ),
      );
    }

    if (this.githubProjects.length > 0) {
      if (items.length > 0) items.push({ type: 'divider' });
      items.push(
        { type: 'header', label: 'Watched GitHub Repos' },
        ...this.githubProjects.map(
          (p): LustrousMenuItem => ({
            type: 'selection',
            selectionType: 'single',
            label: formatProjectLabel(p),
            icon: 'code',
            badge: 'GitHub',
            selected: p === this.projectId,
            onSelect: () => this.selectProject(p),
          }),
        ),
      );
    }

    const recentOneOffs = this.recentGithubProjects.filter((p) => !this.githubProjects.includes(p));
    if (recentOneOffs.length > 0) {
      if (items.length > 0) items.push({ type: 'divider' });
      items.push(
        { type: 'header', label: 'Recent GitHub Repos' },
        ...recentOneOffs.map(
          (p): LustrousMenuItem => ({
            type: 'selection',
            selectionType: 'single',
            label: formatProjectLabel(p),
            icon: 'code',
            badge: hasGitHubToken(p) ? 'GitHub · Token' : 'GitHub',
            selected: p === this.projectId,
            onSelect: () => this.selectProject(p),
          }),
        ),
      );
    }

    if (items.length > 0) items.push({ type: 'divider' });
    items.push({
      type: 'action',
      label: 'Open GitHub Repo…',
      icon: 'add',
      onClick: () => this.openGitHubDialog(),
    });
    if (isGitHubProjectId(this.projectId)) {
      items.push({
        type: 'action',
        label: hasGitHubToken(this.projectId) ? 'Edit GitHub Repo / Token…' : 'Set GitHub Token…',
        icon: 'lock',
        onClick: () => this.openGitHubDialog(this.projectId),
      });
      if (recentOneOffs.includes(this.projectId)) {
        const target = this.projectId;
        items.push({
          type: 'action',
          label: `Remove ${formatProjectLabel(target)} from Recent`,
          icon: 'remove',
          destructive: true,
          onClick: () => this.removeRecentGitHubProject(target),
        });
      }
    }
    if (recentOneOffs.length > 0) {
      items.push({
        type: 'action',
        label: 'Clear Recent GitHub Repos',
        icon: 'close',
        onClick: () => this.clearRecentGitHubProjects(),
      });
    }
    return items;
  }

  private cadenceMenuItems(): LustrousMenuItem[] {
    return [
      { type: 'header', label: 'Auto-refresh interval' },
      ...CADENCES.map(
        (c): LustrousMenuItem => ({
          type: 'selection',
          selectionType: 'single',
          label: c.label,
          selected: this.refreshCadence === c.ms,
          onSelect: () => this.setCadence(c.ms),
        }),
      ),
    ];
  }

  private themeMenuItems(): LustrousMenuItem[] {
    const item = (val: LustrousThemePreference, label: string): LustrousMenuItem => ({
      type: 'selection',
      selectionType: 'single',
      label,
      selected: this.theme === val,
      onSelect: () => this.setThemePreference(val),
    });
    return [{ type: 'header', label: 'Appearance' }, item('light', 'Light'), item('dark', 'Dark'), item('system', 'System')];
  }

  private async copyOnboardingCommand(cmd: string) {
    try {
      await navigator.clipboard.writeText(cmd);
      this.copiedOnboarding = true;
      window.setTimeout(() => {
        this.copiedOnboarding = false;
      }, 2000);
    } catch {
      // Clipboard API unavailable; command text remains selectable.
    }
  }

  private async copyRemediationCommand(cmd: string) {
    try {
      await navigator.clipboard.writeText(cmd);
      this.copiedRemediation = true;
      window.setTimeout(() => {
        this.copiedRemediation = false;
      }, 2000);
    } catch {
      // Clipboard API unavailable; command text remains selectable.
    }
  }

  private renderSchemaErrorCard(err: ApiError) {
    const isMigration = err.code === 'schema_migration_required';
    const heading = isMigration ? 'Schema migration required' : 'Schema version mismatch';
    const badgeTone = isMigration ? 'warning' : 'error';
    const bdVer = this.serviceInfo?.bd_version;
    const doltVer = this.serviceInfo?.dolt_version;

    return html`
      <div class="schema-gate" role="alert">
        <section class="schema-gate-card ${isMigration ? '' : 'mismatch'}" aria-labelledby="schema-gate-heading">
          <div class="schema-gate-header">
            <div class="schema-gate-title">
              ${renderIcon('warning', 'm')}
              <lustrous-text id="schema-gate-heading" variant="headline-small" heading="2">
                ${heading}
              </lustrous-text>
            </div>
            <lustrous-badge tone=${badgeTone} icon="database">${err.code}</lustrous-badge>
          </div>

          <lustrous-text variant="body-medium">${err.detail}</lustrous-text>

          ${err.hint ? html`<lustrous-text variant="body-small" muted>${err.hint}</lustrous-text>` : nothing}

          ${bdVer || doltVer
            ? html`
                <div class="schema-runtime-meta">
                  <lustrous-text variant="body-small" muted>Instance runtime:</lustrous-text>
                  ${bdVer ? html`<lustrous-badge tone="default">bd ${bdVer}</lustrous-badge>` : nothing}
                  ${doltVer ? html`<lustrous-badge tone="default">Dolt ${doltVer}</lustrous-badge>` : nothing}
                </div>
              `
            : nothing}

          ${err.remediation
            ? html`
                <div class="schema-remediation">
                  <div class="schema-remediation-label">
                    ${renderIcon('terminal', 's')}
                    <span>${isMigration ? 'Run from the project checkout' : 'Remediation guidance'}</span>
                  </div>
                  <pre class="schema-cmd"><code>${err.remediation}</code></pre>
                  <div class="schema-actions">
                    <lustrous-button
                      variant="tonal"
                      size="s"
                      icon=${this.copiedRemediation ? 'check' : 'copy'}
                      @click=${() => this.copyRemediationCommand(err.remediation!)}
                    >
                      ${this.copiedRemediation ? 'Copied' : 'Copy command'}
                    </lustrous-button>
                    <lustrous-button
                      variant="on-surface"
                      size="s"
                      icon="refresh"
                      ?disabled=${this.loading}
                      @click=${() => this.loadIssues()}
                    >
                      Retry
                    </lustrous-button>
                  </div>
                </div>
              `
            : html`
                <div class="schema-actions">
                  <lustrous-button
                    variant="tonal"
                    size="s"
                    icon="refresh"
                    ?disabled=${this.loading}
                    @click=${() => this.loadIssues()}
                  >
                    Retry
                  </lustrous-button>
                </div>
              `}
        </section>
      </div>
    `;
  }

  private renderSkeleton() {
    return html`
      <div class="skeleton-stack" aria-busy="true" aria-label="Loading">
        <lustrous-skeleton width="65%" height="28"></lustrous-skeleton>
        <lustrous-skeleton width="100%" height="56"></lustrous-skeleton>
        <lustrous-skeleton width="90%" height="56"></lustrous-skeleton>
        <lustrous-skeleton width="80%" height="56"></lustrous-skeleton>
      </div>
    `;
  }

  private renderActiveView() {
    void LAZY_VIEWS[this.view]?.();
    if (!this.projectId) {
      return html`<div class="empty">
        ${renderIcon('folderOpen', 'xl')}
        <lustrous-text variant="body-large" muted>
          Select a federated project or open a GitHub repository with a .beads/issues.jsonl export.
        </lustrous-text>
        <lustrous-button variant="tonal" size="s" icon="add" @click=${() => this.openGitHubDialog()}>
          Open GitHub Repo…
        </lustrous-button>
      </div>`;
    }
    if (this.loading && !this.issues.length) {
      return this.renderSkeleton();
    }
    if (!this.issues.length && this.schemaError) {
      return this.renderSchemaErrorCard(this.schemaError);
    }
    if (!this.issues.length && this.error && isGitHubProjectId(this.projectId)) {
      const isRecent = this.recentGithubProjects.includes(this.projectId);
      const repoName = githubRepoShortName(this.projectId);
      const federatedMatch = repoName
        ? this.projects.find((p) => p.toLowerCase() === repoName.toLowerCase())
        : undefined;
      const onboardingCmd =
        repoName && this.serviceInfo?.onboarding_command
          ? this.serviceInfo.onboarding_command.replaceAll('<project_id>', repoName)
          : '';
      return html`<div class="empty">
        ${renderIcon(federatedMatch ? 'database' : 'lock', 'xl')}
        <lustrous-text variant="body-large">
          Unable to read <code>.beads/issues.jsonl</code> from <strong>${formatProjectLabel(this.projectId)}</strong>.
        </lustrous-text>
        ${federatedMatch
          ? html`
              <lustrous-text variant="body-small" muted>
                A federated GCS project named <strong>${federatedMatch}</strong> is already available in this Beads Run instance.
              </lustrous-text>
              <lustrous-button
                variant="tonal"
                size="s"
                icon="database"
                @click=${() => this.selectProject(federatedMatch)}
              >
                Open federated project ${federatedMatch} instead
              </lustrous-button>
            `
          : html`
              <lustrous-text variant="body-small" muted>
                This usually means the repository is private (needs a Personal Access Token with
                <code>Contents: Read-only</code> access) or uses Dolt-only <code>.beads/</code> without a committed
                <code>.beads/issues.jsonl</code> export.
              </lustrous-text>
            `}
        ${!federatedMatch && onboardingCmd
          ? html`
              <div class="onboarding-card">
                <lustrous-text variant="body-small" muted>
                  To federate a Dolt-only repository to this Beads Run bucket, run from its checkout:
                </lustrous-text>
                <code class="onboarding-cmd">${onboardingCmd}</code>
                <lustrous-button
                  variant="on-surface"
                  size="s"
                  icon="copy"
                  @click=${() => this.copyOnboardingCommand(onboardingCmd)}
                >
                  ${this.copiedOnboarding ? 'Copied' : 'Copy onboarding command'}
                </lustrous-button>
              </div>
            `
          : nothing}
        <lustrous-flex gap="s" wrap="wrap" justify="center">
          <lustrous-button variant="tonal" size="s" icon="lock" @click=${() => this.openGitHubDialog(this.projectId)}>
            ${hasGitHubToken(this.projectId) ? 'Update Token…' : 'Set Personal Access Token…'}
          </lustrous-button>
          ${isRecent
            ? html`<lustrous-button
                variant="on-surface"
                size="s"
                icon="remove"
                @click=${() => this.removeRecentGitHubProject(this.projectId)}
              >
                Remove from Recent
              </lustrous-button>`
            : nothing}
        </lustrous-flex>
      </div>`;
    }
    switch (this.view) {
      case 'tree':
        return html`<beads-tree .issues=${this.issues} .selectedId=${this.selectedId}></beads-tree>`;
      case 'board':
        return html`<beads-board
          .issues=${this.issues}
          .selectedId=${this.selectedId}
          ?showClosed=${this.showAll}
          .filter=${this.boardFilter}
          @board-filter-change=${this.onBoardFilterChange}
        ></beads-board>`;
      case 'dispatch':
        return html`<beads-dispatch
          .issues=${this.issues}
          .selectedId=${this.selectedId}
          .filter=${this.dispatchFilter}
          @dispatch-filter-change=${this.onDispatchFilterChange}
        ></beads-dispatch>`;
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

  override render() {
    const panelOpen = Boolean(this.selectedId);
    const panelMode = this.viewport.isShellMobile ? 'takeover' : 'split';
    const cadenceLabel = CADENCES.find((c) => c.ms === this.refreshCadence)?.label ?? 'Auto-refresh';
    const cadenceButtonLabel = this.refreshCadence > 0 ? cadenceLabel : 'Auto: Off';
    const isGitHub = isGitHubProjectId(this.projectId);
    const projectLabel = this.projectId ? formatProjectLabel(this.projectId) : 'Select project';
    const syncLabel = this.syncing
      ? isGitHub
        ? 'Pulling…'
        : 'Syncing…'
      : isGitHub
        ? 'Pull GitHub'
        : 'Sync remote';
    const syncTooltip = !this.projectId
      ? 'Refresh the GCS project list to discover newly onboarded projects'
      : isGitHub
        ? 'Pull the latest .beads/issues.jsonl from GitHub and refresh the GCS project list'
        : 'Force immediate bd sync with the GCS Dolt remote and refresh the GCS project list to discover newly onboarded projects';
    const refreshTooltip = !this.projectId
      ? 'Select a project to reload its current view'
      : 'Reload the current view’s issues, graph, or timeline from the server (does not run bd sync)';

    return html`
      <header class="topbar">
        <div class="brand">
          <lustrous-box display="inline-flex" padding="xs" background="accent-container" border-radius="s">
            ${renderIcon('networkNode', 's')}
          </lustrous-box>
          <span class="brand-title">Beads Explorer</span>
          ${this.appVersion || this.serviceInfo
            ? html`<lustrous-tooltip side="bottom" content="Deployment info & project onboarding">
                <lustrous-button
                  class="brand-version"
                  variant="on-surface"
                  size="xs"
                  shape="pill"
                  muted
                  trailing-icon="info"
                  aria-haspopup="dialog"
                  aria-label=${this.appVersion
                    ? `Deployment info and project onboarding (${this.appVersion})`
                    : 'Deployment info and project onboarding'}
                  @click=${() => {
                    this.deploymentDialogOpen = true;
                  }}
                >
                  <span class="brand-version-label">${this.appVersion || 'Info'}</span>
                </lustrous-button>
              </lustrous-tooltip>`
            : nothing}
        </div>

        <div class="project-controls" role="group" aria-label="Project source">
          <lustrous-menu
            label="Select project"
            width="max-content"
            max-height="available"
            .items=${this.projectMenuItems()}
            @lustrous-toggle=${this.onProjectMenuToggle}
          >
            <lustrous-button
              slot="trigger"
              variant="tonal"
              size="s"
              icon=${isGitHub ? 'code' : this.projectId ? 'database' : 'folderOpen'}
              trailing-icon="chevronDown"
              aria-label=${this.projectId ? `Project: ${projectLabel}` : 'Select project'}
            >
              ${projectLabel}
            </lustrous-button>
          </lustrous-menu>

          ${isGitHub
            ? html`
                <lustrous-badge tone="accent">GitHub</lustrous-badge>
                <lustrous-tooltip
                  side="bottom"
                  content=${hasGitHubToken(this.projectId)
                    ? 'Manage Personal Access Token for this GitHub repository'
                    : 'Set a Personal Access Token for private GitHub repositories'}
                >
                  <lustrous-button
                    variant="on-surface"
                    size="s"
                    icon=${hasGitHubToken(this.projectId) ? 'verifiedUser' : 'lock'}
                    @click=${() => this.openGitHubDialog(this.projectId)}
                  >
                    ${hasGitHubToken(this.projectId) ? 'Token active' : 'Set token…'}
                  </lustrous-button>
                </lustrous-tooltip>
              `
            : nothing}

          <lustrous-tooltip side="bottom" content=${syncTooltip}>
            <lustrous-button
              variant="outline"
              size="s"
              icon="sync"
              title=${this.syncing || this.loading ? syncTooltip : nothing}
              aria-label=${syncLabel}
              aria-busy=${this.syncing ? 'true' : 'false'}
              ?disabled=${this.syncing || this.loading}
              @click=${this.onSync}
            >
              ${syncLabel}
            </lustrous-button>
          </lustrous-tooltip>
        </div>

        <span class="spacer"></span>

        <lustrous-menu label="Appearance" .items=${this.themeMenuItems()}>
          <lustrous-icon-button
            slot="trigger"
            variant="on-surface"
            size="s"
            icon="contrast"
            title="Appearance settings"
            aria-label="Appearance settings"
          ></lustrous-icon-button>
        </lustrous-menu>
      </header>

      <div class="alerts">
        ${this.error
          ? html`<lustrous-banner
              variant="error"
              heading="Error"
              description=${this.error}
              dismissible
              @lustrous-close-request=${() => (this.error = '')}
            ></lustrous-banner>`
          : nothing}
        ${this.schemaError && this.issues.length > 0
          ? html`<lustrous-banner
              variant=${this.schemaError.code === 'schema_migration_required' ? 'warning' : 'error'}
              heading=${this.schemaError.code === 'schema_migration_required'
                ? 'Schema migration required'
                : 'Schema version mismatch'}
              description=${formatApiError(this.schemaError)}
              dismissible
              @lustrous-close-request=${() => (this.schemaError = null)}
            ></lustrous-banner>`
          : nothing}
        ${this.notice
          ? html`<lustrous-banner
              variant="info"
              heading="Sync complete"
              description=${this.notice}
              dismissible
              @lustrous-close-request=${() => (this.notice = '')}
            ></lustrous-banner>`
          : nothing}
        ${this.schemaDrift && this.schemaDriftDismissedFor !== this.projectId
          ? html`<lustrous-banner
              variant="warning"
              heading="Remote uses an older bd schema"
              description="This project's GCS remote has not been migrated to the latest bd schema yet, so Beads Explorer is refreshing via clean re-clones. Run 'bd migrate schema --force && bd dolt push' from the project's owning checkout to upgrade it."
              dismissible
              @lustrous-close-request=${() => (this.schemaDriftDismissedFor = this.projectId)}
            ></lustrous-banner>`
          : nothing}
      </div>

      <div class="workspace ${panelOpen ? panelMode : ''}">
        <main class="main-pane">
          <div class="view-header">
            <div class="view-nav">
              <lustrous-tabs
                label="Project views"
                .tabs=${VIEW_TABS}
                .value=${this.view}
                @lustrous-change=${this.onTabChange}
              ></lustrous-tabs>
              ${this.projectId && this.issues.length
                ? html`<lustrous-badge tone="default">${this.issues.length} issues</lustrous-badge>`
                : nothing}
            </div>

            <div class="view-controls" role="group" aria-label="View controls">
              <lustrous-switch ?checked=${this.showAll} @lustrous-change=${this.onShowAllChange}>
                Include closed
              </lustrous-switch>

              <span class="control-divider" aria-hidden="true"></span>

              <div class="refresh-cluster" role="group" aria-label="View refresh">
                <lustrous-tooltip side="bottom" content=${refreshTooltip}>
                  <lustrous-button
                    variant="on-surface"
                    size="s"
                    icon="refresh"
                    title=${!this.projectId || this.loading || this.syncing ? refreshTooltip : nothing}
                    aria-label=${this.loading ? 'Refreshing view' : 'Refresh view'}
                    aria-busy=${this.loading ? 'true' : 'false'}
                    ?disabled=${!this.projectId || this.loading || this.syncing}
                    @click=${() => this.loadIssues()}
                  >
                    ${this.loading ? 'Refreshing…' : 'Refresh'}
                  </lustrous-button>
                </lustrous-tooltip>

                <lustrous-menu label="Auto-refresh interval" .items=${this.cadenceMenuItems()}>
                  <lustrous-button
                    slot="trigger"
                    variant="on-surface"
                    size="s"
                    icon="clock"
                    trailing-icon="chevronDown"
                    title="Auto-refresh interval for reloading the current view"
                    aria-label=${`Auto-refresh interval: ${cadenceLabel}`}
                  >
                    ${cadenceButtonLabel}
                  </lustrous-button>
                </lustrous-menu>
              </div>
            </div>
          </div>
          <div class="view-surface">${this.renderActiveView()}</div>
        </main>

        <lustrous-side-panel
          label="Issue details"
          ?open=${panelOpen}
          presentation=${panelMode}
          @lustrous-close-request=${(e: Event) => e.target === e.currentTarget && this.closeDetails()}
        >
          <lustrous-flex slot="header" align="center" justify="space-between" padding="m">
            <span class="panel-id">${this.selectedId || 'Issue details'}</span>
            <lustrous-icon-button
              icon="close"
              size="s"
              variant="on-surface"
              aria-label="Close issue details"
              @click=${this.closeDetails}
            ></lustrous-icon-button>
          </lustrous-flex>
          <lustrous-box padding="l">
            ${this.detailsLoading
              ? this.renderSkeleton()
              : html`<beads-details .issue=${this.selected}></beads-details>`}
          </lustrous-box>
        </lustrous-side-panel>
      </div>

      <lustrous-dialog
        modal
        heading=${this.githubDialogEditing ? 'Edit GitHub Repository & Token' : 'Open GitHub Repository'}
        primary-action=${this.githubDialogEditing ? 'Save & Reload' : 'Open'}
        secondary-action="Cancel"
        ?open=${this.githubDialogOpen}
        @lustrous-action=${this.onGitHubDialogAction}
        @lustrous-toggle=${(e: CustomEvent<{ open: boolean }>) => {
          if (e.target !== e.currentTarget) return;
          this.githubDialogOpen = e.detail.open;
        }}
      >
        <lustrous-flex direction="column" gap="m">
          <lustrous-text variant="body-small" muted>
            Inspect any GitHub repository that exports its issues to <code>.beads/issues.jsonl</code>.
          </lustrous-text>
          <lustrous-text-input
            label="Repository or GitHub URL"
            placeholder="owner/repo or https://github.com/owner/repo"
            supporting-text="Optional branch or tag: owner/repo@branch"
            .value=${this.githubInput}
            .error=${this.githubInputError}
            @input=${(e: Event) => {
              this.githubInput = (e.currentTarget as LustrousTextInput).value;
              if (this.githubInputError) this.githubInputError = null;
            }}
            @keydown=${this.onGitHubInputKeydown}
          ></lustrous-text-input>
          <lustrous-text-input
            type="password"
            label="Personal Access Token"
            caption="Optional (private repos)"
            placeholder="github_pat_..."
            supporting-text="Leave blank for public repos, or clear to remove a saved token."
            .value=${this.githubTokenInput}
            @input=${(e: Event) => {
              this.githubTokenInput = (e.currentTarget as LustrousTextInput).value;
            }}
            @keydown=${this.onGitHubInputKeydown}
          >
            ${this.githubTokenInput
              ? html`<lustrous-icon-button
                  slot="trailing"
                  size="s"
                  variant="on-surface"
                  icon="close"
                  aria-label="Clear token"
                  @click=${() => {
                    this.githubTokenInput = '';
                  }}
                ></lustrous-icon-button>`
              : nothing}
          </lustrous-text-input>
          <lustrous-switch
            ?checked=${this.githubRememberToken}
            @lustrous-change=${(e: CustomEvent<{ checked: boolean }>) => {
              this.githubRememberToken = e.detail.checked;
            }}
          >
            Remember token in this browser (localStorage)
          </lustrous-switch>
        </lustrous-flex>
      </lustrous-dialog>
      <beads-deployment-dialog
        ?open=${this.deploymentDialogOpen}
        .info=${this.serviceInfo}
        .appVersion=${this.appVersion}
        @deployment-dialog-toggle=${(e: CustomEvent<{ open: boolean }>) => {
          if (e.target !== e.currentTarget) return;
          this.deploymentDialogOpen = e.detail.open;
        }}
      ></beads-deployment-dialog>
    `;
  }
}

function loadRecentGitHubProjects(): string[] {
  try {
    const raw = localStorage.getItem(RECENT_GH_STORAGE_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.filter((x): x is string => typeof x === 'string' && isGitHubProjectId(x));
  } catch {
    return [];
  }
}

function saveRecentGitHubProjects(ids: string[]) {
  try {
    localStorage.setItem(RECENT_GH_STORAGE_KEY, JSON.stringify(ids));
  } catch {
    // Ignore storage quota or privacy-mode errors.
  }
}

function githubRepoShortName(projectId: string): string {
  if (!isGitHubProjectId(projectId)) return '';
  const parts = projectId.slice(3).split(':');
  return parts.length >= 2 ? parts[1] : '';
}

function stringArraysEqual(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((v, i) => v === b[i]);
}

function formatSyncNotice(base: string, added: string[]): string {
  if (added.length === 0) return base;
  if (added.length === 1) return `${base} Found new project: ${added[0]}.`;
  return `${base} Found ${added.length} new projects: ${added.join(', ')}.`;
}

function errorMessage(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}
