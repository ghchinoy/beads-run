import { LitElement, html, css } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';

// Web Awesome CSS
import '@awesome.me/webawesome/dist/styles/themes/shoelace.css';

// Set base path for lazy-loaded assets (SVGs, etc)
import { setBasePath } from '@awesome.me/webawesome/dist/utilities/base-path.js';
setBasePath('https://unpkg.com/@awesome.me/webawesome/dist/');

// Web Awesome Components
import '@awesome.me/webawesome/dist/components/tree/tree.js';
import '@awesome.me/webawesome/dist/components/tree-item/tree-item.js';
import '@awesome.me/webawesome/dist/components/select/select.js';
import '@awesome.me/webawesome/dist/components/option/option.js';
import '@awesome.me/webawesome/dist/components/button/button.js';
import '@awesome.me/webawesome/dist/components/switch/switch.js';
import '@awesome.me/webawesome/dist/components/icon/icon.js';
import '@awesome.me/webawesome/dist/components/dropdown/dropdown.js';
import '@awesome.me/webawesome/dist/components/dropdown-item/dropdown-item.js';
import '@awesome.me/webawesome/dist/components/spinner/spinner.js';
import '@awesome.me/webawesome/dist/components/details/details.js';
import '@awesome.me/webawesome/dist/components/badge/badge.js';
import '@awesome.me/webawesome/dist/components/split-panel/split-panel.js';
import '@awesome.me/webawesome/dist/components/format-date/format-date.js';
import '@awesome.me/webawesome/dist/components/card/card.js';
import '@awesome.me/webawesome/dist/components/divider/divider.js';

interface Issue {
  id: string;
  title: string;
  description: string;
  status: string;
  priority: number;
  issue_type: string;
  owner?: string;
  created_by?: string;
  created_at?: string;
  updated_at?: string;
  closed_at?: string;
  close_reason?: string;
  children?: Issue[];
}

@customElement('beads-explorer')
export class BeadsExplorer extends LitElement {
  static styles = css`
    :host {
      display: block;
      padding: 2rem;
      max-width: 1200px;
      margin: 0 auto;
    }
    .header {
      display: flex;
      gap: 1rem;
      margin-bottom: 2rem;
      align-items: flex-end;
    }
    .layout {
      margin-top: 1rem;
    }
    wa-split-panel {
      height: 80vh;
      --divider-width: 8px;
    }
    .panel {
      background: white;
      padding: 1.5rem;
      border-radius: var(--wa-border-radius-m);
      box-shadow: var(--wa-shadow-x-small);
      height: 100%;
      overflow-y: auto;
      box-sizing: border-box;
    }
    .metadata-grid {
      display: grid;
      grid-template-columns: max-content 1fr;
      gap: 0.5rem 1rem;
      margin-bottom: 1rem;
      font-size: var(--wa-font-size-s);
    }
    .metadata-label {
      color: var(--wa-color-neutral-500);
      font-weight: var(--wa-font-weight-semibold);
      text-align: right;
    }
    .empty-state {
      display: flex;
      flex-direction: column;
      align-items: center;
      justify-content: center;
      height: 100%;
      color: var(--wa-color-neutral-400);
      text-align: center;
      gap: 1rem;
    }
    .empty-state wa-icon {
      font-size: 3rem;
      color: var(--wa-color-neutral-300);
    }
    wa-tree {
      margin-top: 1rem;
    }
    
    /* Make the label part of wa-tree-item take full width so our flex container works */
    wa-tree-item::part(label) {
      display: flex;
      flex: 1;
      width: 100%;
    }

    .tree-item-content {
      display: flex;
      justify-content: space-between;
      align-items: center;
      width: 100%;
      padding: 0.25rem 0;
    }
    
    .tree-item-title {
      display: flex;
      align-items: center;
      gap: 0.5rem;
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
    }
    
    .tree-item-badges {
      display: flex;
      gap: 0.25rem;
      align-items: center;
      flex-shrink: 0;
      margin-left: 1rem;
    }

    /* Color code the tree items based on priority using base part */
    wa-tree-item.priority-0::part(base) { border-left: 3px solid var(--wa-color-danger-500); padding-left: 0.25rem; }
    wa-tree-item.priority-1::part(base) { border-left: 3px solid var(--wa-color-warning-500); padding-left: 0.25rem; }
    wa-tree-item.priority-2::part(base) { border-left: 3px solid var(--wa-color-primary-500); padding-left: 0.25rem; }
    wa-tree-item.priority-3::part(base) { border-left: 3px solid var(--wa-color-neutral-300); padding-left: 0.25rem; }
    wa-tree-item.priority-4::part(base) { border-left: 3px solid var(--wa-color-neutral-300); padding-left: 0.25rem; }

    .status-open { color: var(--wa-color-success-600); }
    .status-in_progress { color: var(--wa-color-primary-600); }
    .status-blocked { color: var(--wa-color-danger-600); }
    .status-closed { color: var(--wa-color-neutral-500); }
    
    .loading {
      display: flex;
      align-items: center;
      gap: 0.5rem;
      color: var(--wa-color-neutral-500);
    }
  `;

  @property({ type: String }) projectId = '';
  @state() private availableProjects: string[] = [];
  @state() private issues: Issue[] = [];
  @state() private selectedIssue: Issue | null = null;
  @state() private loading = false;
  @state() private error = '';
  @state() private showAll = false;
  @state() private detailsLoading = false;
  @state() private refreshCadence = 10000;
  
  private refreshInterval: number | null = null;

  async connectedCallback() {
    super.connectedCallback();
    await this.fetchProjects();
    this.startAutoRefresh();
  }

  private async fetchProjects() {
    try {
      const response = await fetch('/api/projects');
      if (response.ok) {
        const data = await response.json();
        this.availableProjects = data.projects || [];
      } else {
        console.error("Failed to fetch projects");
      }
    } catch (e) {
      console.error("Error fetching projects", e);
    }
  }

  disconnectedCallback() {
    super.disconnectedCallback();
    this.stopAutoRefresh();
  }

  private startAutoRefresh() {
    this.stopAutoRefresh();
    if (this.refreshCadence > 0) {
      this.refreshInterval = window.setInterval(() => {
        if (this.projectId && !this.loading) {
          this.fetchIssues(true);
        }
      }, this.refreshCadence) as unknown as number;
    }
  }

  private stopAutoRefresh() {
    if (this.refreshInterval) {
      clearInterval(this.refreshInterval);
    }
  }

  private async fetchIssues(silent = false) {
    if (!this.projectId) return;
    if (!silent) this.loading = true;
    this.error = '';

    try {
      const endpoint = this.showAll 
        ? `/api/projects/${this.projectId}/issues/all`
        : `/api/projects/${this.projectId}/issues`;
      const response = await fetch(endpoint);
      if (!response.ok) {
        throw new Error(`Error ${response.status}: ${await response.text()}`);
      }
      const jsonResponse = await response.json();
      const flatData = jsonResponse.data || jsonResponse;
      this.issues = this.buildTree(flatData);
    } catch (e: any) {
      this.error = e.message || 'Failed to fetch issues';
    } finally {
      this.loading = false;
    }
  }

  private buildTree(flatIssues: any[]): Issue[] {
    const issueMap = new Map<string, Issue>();
    const roots: Issue[] = [];

    flatIssues.forEach(issue => {
      issueMap.set(issue.id, { ...issue, children: [] });
    });

    issueMap.forEach(issue => {
      const parentId = (issue as any).parent;
      if (parentId && issueMap.has(parentId)) {
        issueMap.get(parentId)!.children!.push(issue);
      } else {
        roots.push(issue);
      }
    });

    return roots;
  }

  private async handleSelect(e: CustomEvent) {
    const selection = e.detail.selection;
    if (!selection || !selection.length) {
      this.selectedIssue = null;
      return;
    }

    const item = selection[0] as HTMLElement;
    if (!item) return;

    // Shoelace wa-tree-item might not expose 'value' as a property in all versions, safe fallback to attribute
    const issueId = (item as any).value || item.getAttribute('value');
    if (!issueId) return;

    this.detailsLoading = true;
    try {
      const response = await fetch(`/api/projects/${this.projectId}/issues/${issueId}`);
      if (response.ok) {
        const jsonResponse = await response.json();
        const data = jsonResponse.data || jsonResponse;
        // bd show returns an array of matching issues
        this.selectedIssue = data.length ? data[0] : null;
      }
    } catch (e) {
      console.error("Failed to load issue details", e);
    } finally {
      this.detailsLoading = false;
    }
  }

  private getStatusVariant(status: string): string {
    switch(status) {
      case 'open': return 'success';
      case 'in_progress': return 'primary';
      case 'blocked': return 'danger';
      case 'deferred': return 'warning';
      case 'closed': return 'neutral';
      default: return 'neutral';
    }
  }

  private getPriorityVariant(priority: number): string {
    switch(priority) {
      case 0: return 'danger';
      case 1: return 'warning';
      case 2: return 'primary';
      case 3:
      case 4: return 'neutral';
      default: return 'neutral';
    }
  }

  private getIconForType(issueType: string): string {
    switch(issueType.toLowerCase()) {
      case 'bug': return 'bug';
      case 'epic': return 'layer-group';
      case 'task': return 'square-check';
      case 'chore': return 'wrench';
      default: return 'circle-dot';
    }
  }

  private renderTreeItem(issue: Issue): any {
    return html`
      <wa-tree-item value="${issue.id}" class="priority-${issue.priority}">
        <div class="tree-item-content">
          <div class="tree-item-title">
            <wa-icon name="${this.getIconForType(issue.issue_type)}" style="color: var(--wa-color-neutral-600);"></wa-icon>
            <strong>${issue.id}</strong>: ${issue.title}
          </div>
          <div class="tree-item-badges">
            <wa-badge variant="${this.getStatusVariant(issue.status)}" pill>${issue.status}</wa-badge>
            <wa-badge variant="${this.getPriorityVariant(issue.priority)}" pill>P${issue.priority}</wa-badge>
          </div>
        </div>
        ${issue.children && issue.children.length > 0
          ? issue.children.map(child => this.renderTreeItem(child))
          : ''}
      </wa-tree-item>
    `;
  }
  private handleProjectChange(e: CustomEvent) {
    const select = e.target as any;
    this.projectId = select.value;
    if (this.projectId) {
      this.fetchIssues();
    }
  }

  private handleCadenceChange(e: CustomEvent) {
    const item = e.detail.item;
    this.refreshCadence = parseInt(item.value, 10);
    this.startAutoRefresh();
  }

  render() {
    return html`
      <div class="header">
        <wa-select
          label="Project ID"
          placeholder="Select a project"
          .value="${this.projectId}"
          @change="${this.handleProjectChange}"
          style="min-width: 250px;"
        >
          ${this.availableProjects.map(p => html`<wa-option value="${p}">${p}</wa-option>`)}
        </wa-select>
        <wa-button variant="primary" @click="${() => this.fetchIssues()}" ?loading="${this.loading}">
          Load
        </wa-button>
        <wa-switch
          ?checked="${this.showAll}"
          @change="${(e: any) => {
            this.showAll = e.target.checked;
            this.fetchIssues();
          }}"
        >
          Show All
        </wa-switch>
        <wa-dropdown @wa-select="${this.handleCadenceChange}">
          <wa-button slot="trigger" variant="text">
            <wa-icon name="gear"></wa-icon>
            Settings
          </wa-button>
          <wa-dropdown-item value="5000" type="checkbox" ?checked="${this.refreshCadence === 5000}">5 seconds</wa-dropdown-item>
          <wa-dropdown-item value="10000" type="checkbox" ?checked="${this.refreshCadence === 10000}">10 seconds</wa-dropdown-item>
          <wa-dropdown-item value="30000" type="checkbox" ?checked="${this.refreshCadence === 30000}">30 seconds</wa-dropdown-item>
          <wa-dropdown-item value="60000" type="checkbox" ?checked="${this.refreshCadence === 60000}">60 seconds</wa-dropdown-item>
          <wa-dropdown-item value="0" type="checkbox" ?checked="${this.refreshCadence === 0}">Off</wa-dropdown-item>
        </wa-dropdown>
      </div>

      ${this.error ? html`<div style="color: red; margin-bottom: 1rem;">${this.error}</div>` : ''}

      <wa-split-panel position="50" snap="50">
        <div slot="start" class="panel">
          <h2>Issues Tree</h2>
          ${this.issues.length === 0 && !this.loading 
            ? html`
              <div class="empty-state">
                <wa-icon name="folder-open"></wa-icon>
                <p>Select a project and click Load</p>
              </div>
            ` 
            : html`
              <wa-tree @wa-selection-change="${this.handleSelect}">
                ${this.issues.map(issue => this.renderTreeItem(issue))}
              </wa-tree>
            `}
        </div>

        <div slot="end" class="panel">
          ${this.detailsLoading 
            ? html`<div class="loading" style="height: 100%; justify-content: center;"><wa-spinner style="font-size: 2rem;"></wa-spinner></div>` 
            : this.selectedIssue ? html`
            <h2 style="margin-top: 0;">${this.selectedIssue.title}</h2>
            <div style="margin-bottom: 1.5rem; display: flex; gap: 0.5rem; align-items: center; flex-wrap: wrap;">
              <wa-badge variant="neutral" pill><wa-icon name="hashtag" style="margin-right:0.25rem"></wa-icon>${this.selectedIssue.id}</wa-badge>
              <wa-badge variant="${this.getStatusVariant(this.selectedIssue.status)}" pill>${this.selectedIssue.status}</wa-badge>
              <wa-badge variant="${this.getPriorityVariant(this.selectedIssue.priority)}" pill>P${this.selectedIssue.priority}</wa-badge>
              <wa-badge variant="neutral" pill><wa-icon name="${this.getIconForType(this.selectedIssue.issue_type)}" style="margin-right:0.25rem"></wa-icon>${this.selectedIssue.issue_type}</wa-badge>
            </div>
            
            <wa-card style="width: 100%; margin-bottom: 1.5rem; --padding: 1rem;">
              <div class="metadata-grid">
                <div class="metadata-label">Owner:</div>
                <div>${this.selectedIssue.owner || 'Unassigned'}</div>
                
                <div class="metadata-label">Author:</div>
                <div>${this.selectedIssue.created_by || 'Unknown'}</div>
                
                <div class="metadata-label">Created:</div>
                <div>
                  ${this.selectedIssue.created_at ? html`<wa-format-date date="${this.selectedIssue.created_at}" month="short" day="numeric" year="numeric" hour="numeric" minute="numeric"></wa-format-date>` : 'N/A'}
                </div>
                
                ${this.selectedIssue.updated_at ? html`
                  <div class="metadata-label">Updated:</div>
                  <div><wa-format-date date="${this.selectedIssue.updated_at}" month="short" day="numeric" year="numeric" hour="numeric" minute="numeric"></wa-format-date></div>
                ` : ''}

                ${this.selectedIssue.closed_at ? html`
                  <div class="metadata-label">Closed:</div>
                  <div><wa-format-date date="${this.selectedIssue.closed_at}" month="short" day="numeric" year="numeric" hour="numeric" minute="numeric"></wa-format-date></div>
                  <div class="metadata-label">Reason:</div>
                  <div><wa-badge variant="neutral">${this.selectedIssue.close_reason || 'Unknown'}</wa-badge></div>
                ` : ''}
              </div>
            </wa-card>

            <h3>Description</h3>
            <div style="white-space: pre-wrap; line-height: 1.6; color: var(--wa-color-neutral-800);">${this.selectedIssue.description || html`<em style="color: var(--wa-color-neutral-400)">No description provided.</em>`}</div>
            
          ` : html`
            <div class="empty-state">
              <wa-icon name="file-lines"></wa-icon>
              <p>Select an issue from the tree to see details</p>
            </div>
          `}
        </div>
      </wa-split-panel>
    `;
  }
}
