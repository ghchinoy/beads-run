import { LitElement, html, css } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';

// Web Awesome CSS
import '@awesome.me/webawesome/dist/styles/themes/default.css';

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

interface Issue {
  id: string;
  title: string;
  description: string;
  status: string;
  priority: number;
  issue_type: string;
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
      display: grid;
      grid-template-columns: 1fr 1fr;
      gap: 2rem;
    }
    .panel {
      background: white;
      padding: 1.5rem;
      border-radius: var(--wa-border-radius-medium);
      box-shadow: var(--wa-shadow-x-small);
      min-height: 400px;
    }
    wa-tree {
      margin-top: 1rem;
    }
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
      <wa-tree-item value="${issue.id}">
        <wa-icon name="${this.getIconForType(issue.issue_type)}" style="margin-right: 0.25rem; color: var(--wa-color-neutral-600);"></wa-icon>
        <strong>${issue.id}</strong>: ${issue.title}
        <wa-badge variant="${this.getStatusVariant(issue.status)}" pill>${issue.status}</wa-badge>
        <wa-badge variant="${this.getPriorityVariant(issue.priority)}" pill>P${issue.priority}</wa-badge>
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

      <div class="layout">
        <div class="panel">
          <h2>Issues Tree</h2>
          ${this.issues.length === 0 && !this.loading 
            ? html`<p>No issues loaded.</p>` 
            : html`
              <wa-tree @wa-selection-change="${this.handleSelect}">
                ${this.issues.map(issue => this.renderTreeItem(issue))}
              </wa-tree>
            `}
        </div>

        <div class="panel">
          <h2>Issue Details</h2>
          ${this.detailsLoading 
            ? html`<div class="loading"><wa-spinner></wa-spinner> Loading details...</div>` 
            : this.selectedIssue ? html`
            <wa-details summary="${this.selectedIssue.id}: ${this.selectedIssue.title}" open>
              <div style="margin-bottom: 1rem; display: flex; gap: 0.5rem; align-items: center;">
                <wa-badge variant="${this.getStatusVariant(this.selectedIssue.status)}" pill>${this.selectedIssue.status}</wa-badge>
                <wa-badge variant="${this.getPriorityVariant(this.selectedIssue.priority)}" pill>P${this.selectedIssue.priority}</wa-badge>
                <wa-badge variant="neutral">${this.selectedIssue.issue_type}</wa-badge>
              </div>
              <hr />
              <div style="white-space: pre-wrap;">${this.selectedIssue.description}</div>
            </wa-details>
          ` : html`
            <p>Select an issue from the tree to see details.</p>
          `}
        </div>
      </div>
    `;
  }
}
