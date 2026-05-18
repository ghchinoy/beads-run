import { LitElement, html, css } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { setBasePath } from '@shoelace-style/shoelace/dist/utilities/base-path.js';

setBasePath('https://cdn.jsdelivr.net/npm/@shoelace-style/shoelace@2.19.1/cdn/');

import '@shoelace-style/shoelace/dist/components/tree/tree.js';
import '@shoelace-style/shoelace/dist/components/tree-item/tree-item.js';
import '@shoelace-style/shoelace/dist/components/input/input.js';
import '@shoelace-style/shoelace/dist/components/select/select.js';
import '@shoelace-style/shoelace/dist/components/option/option.js';
import '@shoelace-style/shoelace/dist/components/button/button.js';
import '@shoelace-style/shoelace/dist/components/details/details.js';
import '@shoelace-style/shoelace/dist/components/spinner/spinner.js';
import '@shoelace-style/shoelace/dist/components/switch/switch.js';
import '@shoelace-style/shoelace/dist/components/icon/icon.js';
import '@shoelace-style/shoelace/dist/components/icon-button/icon-button.js';
import '@shoelace-style/shoelace/dist/components/dropdown/dropdown.js';
import '@shoelace-style/shoelace/dist/components/menu/menu.js';
import '@shoelace-style/shoelace/dist/components/menu-item/menu-item.js';
import '@shoelace-style/shoelace/dist/components/badge/badge.js';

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
      border-radius: var(--sl-border-radius-medium);
      box-shadow: var(--sl-shadow-x-small);
      min-height: 400px;
    }
    sl-tree {
      margin-top: 1rem;
    }
    .status-open { color: var(--sl-color-success-600); }
    .status-in_progress { color: var(--sl-color-primary-600); }
    .status-blocked { color: var(--sl-color-danger-600); }
    .status-closed { color: var(--sl-color-neutral-500); }
    
    .loading {
      display: flex;
      align-items: center;
      gap: 0.5rem;
      color: var(--sl-color-neutral-500);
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
      const flatData = await response.json();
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

    // Shoelace sl-tree-item might not expose 'value' as a property in all versions, safe fallback to attribute
    const issueId = (item as any).value || item.getAttribute('value');
    if (!issueId) return;

    this.detailsLoading = true;
    try {
      const response = await fetch(`/api/projects/${this.projectId}/issues/${issueId}`);
      if (response.ok) {
        const data = await response.json();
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

  private renderTreeItem(issue: Issue): any {
    return html`
      <sl-tree-item value="${issue.id}">
        <strong>${issue.id}</strong>: ${issue.title} 
        <sl-badge variant="${this.getStatusVariant(issue.status)}" pill>${issue.status}</sl-badge>
        <sl-badge variant="${this.getPriorityVariant(issue.priority)}" pill>P${issue.priority}</sl-badge>
        ${issue.children && issue.children.length > 0
          ? issue.children.map(child => this.renderTreeItem(child))
          : ''}
      </sl-tree-item>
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
        <sl-select
          label="Project ID"
          placeholder="Select a project"
          .value="${this.projectId}"
          @sl-change="${this.handleProjectChange}"
          style="min-width: 250px;"
        >
          ${this.availableProjects.map(p => html`<sl-option value="${p}">${p}</sl-option>`)}
        </sl-select>
        <sl-button variant="primary" @click="${() => this.fetchIssues()}" ?loading="${this.loading}">
          Load
        </sl-button>
        <sl-switch
          ?checked="${this.showAll}"
          @sl-change="${(e: any) => {
            this.showAll = e.target.checked;
            this.fetchIssues();
          }}"
        >
          Show All
        </sl-switch>
        <sl-dropdown>
          <sl-icon-button slot="trigger" name="gear" label="Settings"></sl-icon-button>
          <sl-menu @sl-select="${this.handleCadenceChange}">
            <sl-menu-item value="5000" type="checkbox" ?checked="${this.refreshCadence === 5000}">5 seconds</sl-menu-item>
            <sl-menu-item value="10000" type="checkbox" ?checked="${this.refreshCadence === 10000}">10 seconds</sl-menu-item>
            <sl-menu-item value="30000" type="checkbox" ?checked="${this.refreshCadence === 30000}">30 seconds</sl-menu-item>
            <sl-menu-item value="60000" type="checkbox" ?checked="${this.refreshCadence === 60000}">60 seconds</sl-menu-item>
            <sl-menu-item value="0" type="checkbox" ?checked="${this.refreshCadence === 0}">Off</sl-menu-item>
          </sl-menu>
        </sl-dropdown>
      </div>

      ${this.error ? html`<div style="color: red; margin-bottom: 1rem;">${this.error}</div>` : ''}

      <div class="layout">
        <div class="panel">
          <h2>Issues Tree</h2>
          ${this.issues.length === 0 && !this.loading 
            ? html`<p>No issues loaded.</p>` 
            : html`
              <sl-tree @sl-selection-change="${this.handleSelect}">
                ${this.issues.map(issue => this.renderTreeItem(issue))}
              </sl-tree>
            `}
        </div>

        <div class="panel">
          <h2>Issue Details</h2>
          ${this.detailsLoading 
            ? html`<div class="loading"><sl-spinner></sl-spinner> Loading details...</div>` 
            : this.selectedIssue ? html`
            <sl-details summary="${this.selectedIssue.id}: ${this.selectedIssue.title}" open>
              <div style="margin-bottom: 1rem; display: flex; gap: 0.5rem; align-items: center;">
                <sl-badge variant="${this.getStatusVariant(this.selectedIssue.status)}" pill>${this.selectedIssue.status}</sl-badge>
                <sl-badge variant="${this.getPriorityVariant(this.selectedIssue.priority)}" pill>P${this.selectedIssue.priority}</sl-badge>
                <sl-badge variant="neutral">${this.selectedIssue.issue_type}</sl-badge>
              </div>
              <hr />
              <div style="white-space: pre-wrap;">${this.selectedIssue.description}</div>
            </sl-details>
          ` : html`
            <p>Select an issue from the tree to see details.</p>
          `}
        </div>
      </div>
    `;
  }
}
