import { LitElement, css, html, nothing, type PropertyValues } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { repeat } from 'lit/directives/repeat.js';

import type { ListedIssue } from './api';
import {
  IssueSelectEvent,
  priorityVariant,
  statusLabel,
  statusVariant,
  typeIcon,
} from './presentation';

interface TreeNode {
  issue: ListedIssue;
  children: TreeNode[];
}

/** Nests issues under their parent; orphans (parent filtered out) become roots. */
export function buildTree(issues: ListedIssue[]): TreeNode[] {
  const nodes = new Map<string, TreeNode>();
  for (const issue of issues) nodes.set(issue.id, { issue, children: [] });
  const roots: TreeNode[] = [];
  for (const node of nodes.values()) {
    const parent = node.issue.parent ? nodes.get(node.issue.parent) : undefined;
    (parent ? parent.children : roots).push(node);
  }
  const byPriority = (a: TreeNode, b: TreeNode) =>
    a.issue.priority - b.issue.priority || a.issue.id.localeCompare(b.issue.id);
  const sortAll = (list: TreeNode[]) => {
    list.sort(byPriority);
    list.forEach((n) => sortAll(n.children));
  };
  sortAll(roots);
  return roots;
}

/** Hierarchical (parent/child) view of issues. */
@customElement('beads-tree')
export class BeadsTree extends LitElement {
  static styles = css`
    :host {
      display: block;
    }
    wa-tree-item::part(label) {
      display: flex;
      flex: 1;
      min-width: 0;
    }
    .row {
      display: flex;
      justify-content: space-between;
      align-items: center;
      width: 100%;
      gap: var(--wa-space-m);
      padding: var(--wa-space-3xs) 0;
    }
    .title {
      display: flex;
      align-items: center;
      gap: var(--wa-space-xs);
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
    }
    .badges {
      display: flex;
      gap: var(--wa-space-3xs);
      flex-shrink: 0;
    }
    wa-tree-item::part(base) {
      border-left: 3px solid transparent;
      padding-left: var(--wa-space-3xs);
    }
    wa-tree-item.p0::part(base) {
      border-left-color: var(--wa-color-danger-50);
    }
    wa-tree-item.p1::part(base) {
      border-left-color: var(--wa-color-warning-50);
    }
    wa-tree-item.p2::part(base) {
      border-left-color: var(--wa-color-brand-50);
    }
    wa-tree-item.p3::part(base),
    wa-tree-item.p4::part(base) {
      border-left-color: var(--wa-color-neutral-80);
    }
  `;

  @property({ attribute: false }) issues: ListedIssue[] = [];
  @property() selectedId = '';

  /**
   * Expanded items survive re-renders (e.g. auto-refresh) because expansion is
   * driven from this set rather than left to the DOM.
   */
  @state() private expanded = new Set<string>();

  protected willUpdate(changed: PropertyValues<this>) {
    // Reveal the selected issue (e.g. from a shared link or another view).
    if ((changed.has('selectedId') || changed.has('issues')) && this.selectedId) {
      const parents = new Map(this.issues.map((i) => [i.id, i.parent]));
      const next = new Set(this.expanded);
      for (let p = parents.get(this.selectedId); p && !next.has(p); p = parents.get(p)) next.add(p);
      if (next.size !== this.expanded.size) this.expanded = next;
    }
  }

  private onToggle(e: Event, expand: boolean) {
    const item = e.target as HTMLElement;
    const id = item.dataset.issueId;
    if (!id) return;
    const next = new Set(this.expanded);
    if (expand) next.add(id);
    else next.delete(id);
    this.expanded = next;
  }

  private onSelectionChange(e: CustomEvent<{ selection: HTMLElement[] }>) {
    const id = e.detail.selection[0]?.dataset.issueId;
    if (id && id !== this.selectedId) this.dispatchEvent(new IssueSelectEvent(id));
  }

  private renderNode(node: TreeNode): unknown {
    const { issue } = node;
    return html`
      <wa-tree-item
        data-issue-id=${issue.id}
        class="p${issue.priority}"
        ?expanded=${this.expanded.has(issue.id)}
        ?selected=${issue.id === this.selectedId}
      >
        <div class="row">
          <div class="title">
            <wa-icon name=${typeIcon(issue.issue_type)}></wa-icon>
            <strong>${issue.id}</strong> ${issue.title}
          </div>
          <div class="badges">
            <wa-badge variant=${statusVariant(issue.status)} pill>${statusLabel(issue.status)}</wa-badge>
            <wa-badge variant=${priorityVariant(issue.priority)} pill>P${issue.priority}</wa-badge>
          </div>
        </div>
        ${node.children.length
          ? repeat(node.children, (c) => c.issue.id, (c) => this.renderNode(c))
          : nothing}
      </wa-tree-item>
    `;
  }

  render() {
    const roots = buildTree(this.issues);
    return html`
      <wa-tree
        @wa-selection-change=${this.onSelectionChange}
        @wa-expand=${(e: Event) => this.onToggle(e, true)}
        @wa-collapse=${(e: Event) => this.onToggle(e, false)}
      >
        ${repeat(roots, (n) => n.issue.id, (n) => this.renderNode(n))}
      </wa-tree>
    `;
  }
}
