import { LitElement, css, html, nothing, type PropertyValues } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { repeat } from 'lit/directives/repeat.js';
import { lumiBase, lumiFocusRing, lumiStateLayer, lumiType } from '@ghchinoy/luminous-lit/theme';
import { renderIcon } from '@ghchinoy/luminous-lit/components/lumi-icon';
import '@ghchinoy/luminous-lit/components/lumi-badge';
import '@ghchinoy/luminous-lit/components/lumi-icon-button';
import '@ghchinoy/luminous-lit/components/lumi-text';

import type { ListedIssue } from './api';
import {
  IssueSelectEvent,
  PRIORITY_COLORS,
  priorityTone,
  statusLabel,
  statusTone,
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
  static override styles = [
    lumiBase,
    lumiFocusRing,
    lumiStateLayer,
    css`
      :host {
        display: block;
      }
      ul.tree,
      ul.group {
        list-style: none;
        margin: 0;
        padding: 0;
      }
      ul.group {
        padding-inline-start: var(--lumi-space-l);
        border-inline-start: 1px dashed var(--lumi-sys-color-on-surface-low);
        margin-inline-start: var(--lumi-space-m);
      }
      .tree-node {
        display: flex;
        align-items: center;
        gap: var(--lumi-space-xs);
        margin-block: 2px;
      }
      .toggle-spacer {
        width: 24px;
        height: 24px;
        flex-shrink: 0;
      }
      .row {
        display: flex;
        justify-content: space-between;
        align-items: center;
        flex: 1;
        min-width: 0;
        gap: var(--lumi-space-m);
        padding: var(--lumi-space-xs) var(--lumi-space-m);
        border-radius: var(--lumi-radius-m);
        border: 1px solid transparent;
        border-inline-start: 3px solid var(--priority-color, transparent);
        background: transparent;
        color: var(--lumi-sys-color-on-surface);
        font: inherit;
        cursor: pointer;
        text-align: start;
      }
      .row.selected {
        background: var(--lumi-sys-color-primary-container);
        color: var(--lumi-sys-color-on-primary-container);
        border-color: var(--lumi-sys-color-primary);
      }
      .title {
        display: flex;
        align-items: center;
        gap: var(--lumi-space-s);
        min-width: 0;
        overflow: hidden;
      }
      .id {
        ${lumiType('body-small-emphasized')}
        font-family: var(--lumi-font-code);
        flex-shrink: 0;
      }
      .summary {
        ${lumiType('body-medium')}
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .badges {
        display: flex;
        gap: var(--lumi-space-xs);
        flex-shrink: 0;
        align-items: center;
      }
      .empty {
        padding: var(--lumi-space-xl);
        text-align: center;
      }
    `,
  ];

  @property({ attribute: false }) issues: ListedIssue[] = [];
  @property() selectedId = '';

  /**
   * Expanded items survive re-renders (e.g. auto-refresh) because expansion is
   * driven from this set rather than left to the DOM.
   */
  @state() private expanded = new Set<string>();

  protected override willUpdate(changed: PropertyValues<this>) {
    // Reveal the selected issue (e.g. from a shared link or another view).
    if ((changed.has('selectedId') || changed.has('issues')) && this.selectedId) {
      const parents = new Map(this.issues.map((i) => [i.id, i.parent]));
      const next = new Set(this.expanded);
      for (let p = parents.get(this.selectedId); p && !next.has(p); p = parents.get(p)) next.add(p);
      if (next.size !== this.expanded.size) this.expanded = next;
    }
  }

  private toggleExpand(id: string, e: Event) {
    e.stopPropagation();
    const next = new Set(this.expanded);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    this.expanded = next;
  }

  private selectIssue(id: string) {
    if (id !== this.selectedId) {
      this.dispatchEvent(new IssueSelectEvent(id));
    }
  }

  private renderNode(node: TreeNode): unknown {
    const { issue } = node;
    const hasChildren = node.children.length > 0;
    const isExpanded = this.expanded.has(issue.id);
    const isSelected = issue.id === this.selectedId;
    const priorityColor = PRIORITY_COLORS[issue.priority] ?? PRIORITY_COLORS[3];

    return html`
      <li role="treeitem" aria-expanded=${hasChildren ? String(isExpanded) : nothing} aria-selected=${String(isSelected)}>
        <div class="tree-node">
          ${hasChildren
            ? html`<lumi-icon-button
                size="xs"
                variant="on-surface-variant"
                icon=${isExpanded ? 'chevronDown' : 'chevronRight'}
                aria-label=${isExpanded ? `Collapse ${issue.id}` : `Expand ${issue.id}`}
                @click=${(e: Event) => this.toggleExpand(issue.id, e)}
              ></lumi-icon-button>`
            : html`<span class="toggle-spacer"></span>`}
          <button
            type="button"
            class="row state-layer focus-ring ${isSelected ? 'selected' : ''}"
            style="--priority-color: ${priorityColor}"
            @click=${() => this.selectIssue(issue.id)}
          >
            <div class="title">
              ${renderIcon(typeIcon(issue.issue_type), 'xs')}
              <span class="id">${issue.id}</span>
              <span class="summary">${issue.title}</span>
            </div>
            <div class="badges">
              <lumi-badge tone=${statusTone(issue.status)}>${statusLabel(issue.status)}</lumi-badge>
              <lumi-badge tone=${priorityTone(issue.priority)}>P${issue.priority}</lumi-badge>
            </div>
          </button>
        </div>
        ${hasChildren && isExpanded
          ? html`<ul class="group" role="group">
              ${repeat(node.children, (c) => c.issue.id, (c) => this.renderNode(c))}
            </ul>`
          : nothing}
      </li>
    `;
  }

  override render() {
    const roots = buildTree(this.issues);
    if (!roots.length) {
      return html`<div class="empty"><lumi-text muted>No issues found.</lumi-text></div>`;
    }
    return html`
      <ul class="tree" role="tree" aria-label="Project issues">
        ${repeat(roots, (n) => n.issue.id, (n) => this.renderNode(n))}
      </ul>
    `;
  }
}
