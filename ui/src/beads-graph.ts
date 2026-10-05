import { LitElement, css, html, nothing, type PropertyValues } from 'lit';
import { customElement, property, query, state } from 'lit/decorators.js';
import cytoscape, { type Core, type ElementDefinition, type StylesheetJson } from 'cytoscape';
import elk from 'cytoscape-elk';

import { fetchGraph, type IssueGraph } from './api';
import { IssueSelectEvent, STATUS_COLORS, statusColor, statusLabel } from './presentation';

cytoscape.use(elk);

type Direction = 'RIGHT' | 'DOWN';

const GRAPH_STYLE: StylesheetJson = [
  {
    selector: 'node',
    style: {
      shape: 'round-rectangle',
      width: 190,
      height: 46,
      'background-color': '#ffffff',
      'border-width': 2,
      'border-color': (n: cytoscape.NodeSingular) => statusColor(n.data('status')),
      label: (n: cytoscape.NodeSingular) => `${n.id()}\n${truncate(n.data('label'), 30)}`,
      'text-wrap': 'wrap',
      'text-max-width': '176px',
      'line-height': 1.3,
      'text-valign': 'center',
      'text-halign': 'center',
      'font-size': 11,
      color: '#1f2937',
    },
  },
  {
    // Thicker border for urgent (P0/P1) work.
    selector: 'node[priority <= 1]',
    style: { 'border-width': 4 },
  },
  {
    selector: 'node[status = "closed"]',
    style: { opacity: 0.55, 'border-style': 'dashed' },
  },
  {
    selector: 'node[issue_type = "bug"]',
    style: { shape: 'cut-rectangle' },
  },
  {
    // Compound nodes: epics (or any parent) containing their children.
    selector: ':parent',
    style: {
      shape: 'round-rectangle',
      'background-color': '#f3f4f6',
      'background-opacity': 0.6,
      'border-color': (n: cytoscape.NodeSingular) => statusColor(n.data('status')),
      'border-width': 2,
      label: (n: cytoscape.NodeSingular) => `${n.id()} · ${truncate(n.data('label'), 48)}`,
      // The label sits just above the box, in room that ELK reserves via the
      // extra top padding in nodeLayoutOptions (see runLayout).
      'text-valign': 'top',
      'text-halign': 'center',
      'text-margin-y': -4,
      'font-size': 12,
      'font-weight': 'bold',
      padding: '12px',
    },
  },
  {
    selector: 'edge',
    style: {
      width: 2,
      'curve-style': 'bezier',
      'line-color': '#94a3b8',
      'target-arrow-color': '#94a3b8',
      'target-arrow-shape': 'triangle',
      'arrow-scale': 1.1,
    },
  },
  {
    selector: 'edge[type = "blocks"]',
    style: { 'line-color': '#dc2626', 'target-arrow-color': '#dc2626' },
  },
  {
    selector: 'edge[type = "relates-to"]',
    style: { 'line-style': 'dashed', 'target-arrow-shape': 'none', 'source-arrow-shape': 'none' },
  },
  {
    selector: '.faded',
    style: { opacity: 0.15 },
  },
  {
    selector: 'node:selected',
    style: { 'overlay-color': '#0284c7', 'overlay-opacity': 0.15, 'overlay-padding': 6 },
  },
];

function truncate(s: string, max: number): string {
  return s.length > max ? `${s.slice(0, max - 1)}…` : s;
}

/** Stable fingerprint of the graph's structure (not its node data). */
function topology(graph: IssueGraph): string {
  const nodes = graph.nodes.map((n) => `${n.data.id}<${n.data.parent ?? ''}`);
  const edges = graph.edges.map((e) => e.data.id);
  return nodes.join(',') + '|' + edges.join(',');
}

/**
 * Dependency graph of a project's issues, rendered with Cytoscape.js.
 *
 * Epics are compound nodes containing their children; "blocks" edges point
 * from the blocker to the blocked issue, so the ELK layered layout reads in
 * execution order.
 */
@customElement('beads-graph')
export class BeadsGraph extends LitElement {
  static styles = css`
    :host {
      display: flex;
      flex-direction: column;
      height: 100%;
      min-height: 400px;
    }
    .toolbar {
      display: flex;
      align-items: center;
      gap: var(--wa-space-s);
      flex-wrap: wrap;
      margin-bottom: var(--wa-space-s);
    }
    .legend {
      display: flex;
      gap: var(--wa-space-s);
      flex-wrap: wrap;
      font-size: var(--wa-font-size-xs);
      color: var(--wa-color-text-quiet);
      margin-left: auto;
    }
    .swatch {
      display: inline-block;
      width: 10px;
      height: 10px;
      border-radius: 2px;
      margin-right: 4px;
      vertical-align: middle;
    }
    .line {
      display: inline-block;
      width: 18px;
      height: 0;
      border-top: 2px solid #94a3b8;
      margin-right: 4px;
      vertical-align: middle;
    }
    #cy {
      position: relative;
      flex: 1;
      min-height: 0;
      border: 1px solid var(--wa-color-surface-border);
      border-radius: var(--wa-border-radius-m);
      background: var(--wa-color-surface-default);
    }
    .message {
      color: var(--wa-color-text-quiet);
      padding: var(--wa-space-m);
    }
  `;

  @property() projectId = '';
  @property({ type: Boolean }) showAll = false;
  /** Bumped by the parent to request a refetch (auto-refresh). */
  @property({ type: Number }) refreshKey = 0;
  @property() selectedId = '';

  @state() private error = '';
  @state() private empty = false;
  @state() private direction: Direction = 'RIGHT';

  @query('#cy') private container!: HTMLDivElement;

  private cy?: Core;
  private lastTopology = '';
  private resizeObserver = new ResizeObserver(() => this.cy?.resize());

  firstUpdated() {
    this.resizeObserver.observe(this.container);
  }

  disconnectedCallback() {
    super.disconnectedCallback();
    this.resizeObserver.disconnect();
    this.cy?.destroy();
    this.cy = undefined;
    this.lastTopology = '';
  }

  protected updated(changed: PropertyValues<this>) {
    if (changed.has('projectId') || changed.has('showAll') || changed.has('refreshKey')) {
      void this.load(changed.has('projectId') || changed.has('showAll'));
    }
    if (changed.has('selectedId')) this.highlightSelected();
  }

  private async load(reset: boolean) {
    if (!this.projectId) return;
    try {
      const graph = await fetchGraph(this.projectId, this.showAll);
      this.error = '';
      this.empty = graph.nodes.length === 0;
      this.render_(graph, reset);
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    }
  }

  // Named with a trailing underscore to avoid clashing with LitElement.render.
  private render_(graph: IssueGraph, reset: boolean) {
    const shape = topology(graph);
    if (this.cy && !reset && shape === this.lastTopology) {
      // Same structure: update data in place and keep the user's viewport.
      this.cy.batch(() => {
        for (const n of graph.nodes) this.cy!.getElementById(n.data.id).data(n.data);
      });
      return;
    }
    this.lastTopology = shape;
    const elements: ElementDefinition[] = [
      ...graph.nodes.map((n) => ({ group: 'nodes' as const, data: { ...n.data } })),
      ...graph.edges.map((e) => ({ group: 'edges' as const, data: { ...e.data } })),
    ];
    if (!this.cy) {
      this.cy = cytoscape({
        container: this.container,
        style: GRAPH_STYLE,
        minZoom: 0.1,
        maxZoom: 3,
        boxSelectionEnabled: false,
      });
      this.cy.on('tap', 'node', (evt) => {
        this.dispatchEvent(new IssueSelectEvent(evt.target.id()));
      });
      this.cy.on('mouseover', 'node', (evt) => {
        const hood = evt.target.closedNeighborhood().union(evt.target.ancestors());
        this.cy!.elements().not(hood).addClass('faded');
      });
      this.cy.on('mouseout', 'node', () => this.cy!.elements().removeClass('faded'));
    }
    this.cy.elements().remove();
    this.cy.add(elements);
    this.runLayout(); // Selection is re-applied when the layout stops.
  }

  private runLayout() {
    if (!this.cy) return;
    this.cy.resize(); // The container may have changed size since init.
    this.cy
      .layout({
        name: 'elk',
        fit: true,
        padding: 24,
        nodeDimensionsIncludeLabels: false,
        nodeLayoutOptions: (node: cytoscape.NodeSingular) =>
          node.isParent() ? { 'elk.padding': '[top=40,left=12,bottom=12,right=12]' } : {},
        elk: {
          algorithm: 'layered',
          'elk.direction': this.direction,
          'elk.hierarchyHandling': 'INCLUDE_CHILDREN',
          'elk.layered.spacing.nodeNodeBetweenLayers': 50,
          'elk.spacing.nodeNode': 24,
        },
        // ELK runs asynchronously, so fit and re-select only once it is done.
        stop: () => {
          this.cy?.fit(undefined, 24);
          this.highlightSelected();
        },
      } as cytoscape.LayoutOptions)
      .run();
  }

  private highlightSelected() {
    if (!this.cy) return;
    this.cy.$(':selected').unselect();
    if (!this.selectedId) return;
    const node = this.cy.getElementById(this.selectedId);
    if (node.nonempty()) {
      node.select();
      if (!node.renderedBoundingBox().w || !this.isInView(node)) {
        this.cy.animate({ center: { eles: node }, duration: 250 });
      }
    }
  }

  private isInView(node: cytoscape.NodeSingular): boolean {
    const bb = node.renderedBoundingBox();
    return bb.x1 >= 0 && bb.y1 >= 0 && bb.x2 <= this.cy!.width() && bb.y2 <= this.cy!.height();
  }

  private toggleDirection() {
    this.direction = this.direction === 'RIGHT' ? 'DOWN' : 'RIGHT';
    this.runLayout();
  }

  render() {
    return html`
      <div class="toolbar">
        <wa-button size="s" appearance="outlined" @click=${() => this.cy?.fit(undefined, 24)}>
          <wa-icon slot="start" name="expand"></wa-icon>Fit
        </wa-button>
        <wa-button size="s" appearance="outlined" @click=${() => this.runLayout()}>
          <wa-icon slot="start" name="diagram-project"></wa-icon>Re-layout
        </wa-button>
        <wa-button size="s" appearance="outlined" @click=${this.toggleDirection}>
          <wa-icon slot="start" name=${this.direction === 'RIGHT' ? 'arrow-down' : 'arrow-right'}></wa-icon>
          ${this.direction === 'RIGHT' ? 'Top-down' : 'Left-right'}
        </wa-button>
        <div class="legend">
          ${Object.entries(STATUS_COLORS).map(
            ([s, c]) => html`<span><span class="swatch" style="background:${c}"></span>${statusLabel(s)}</span>`,
          )}
          <span><span class="line" style="border-color:#dc2626"></span>blocks</span>
          <span><span class="line" style="border-top-style:dashed"></span>relates to</span>
          <span>thick border = P0/P1 · dashed = closed</span>
        </div>
      </div>
      ${this.error ? html`<wa-callout variant="danger">${this.error}</wa-callout>` : nothing}
      ${this.empty ? html`<div class="message">No issues to graph.</div>` : nothing}
      <div id="cy"></div>
    `;
  }
}
