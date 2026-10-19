import { LitElement, css, html, nothing, type PropertyValues } from 'lit';
import { customElement, property, query, state } from 'lit/decorators.js';
import cytoscape, { type Core, type ElementDefinition, type StylesheetJson } from 'cytoscape';
import elk from 'cytoscape-elk';

import { fetchGraph, fetchTimeline, type IssueGraph, type ProjectCommit, type ProjectTimeline } from './api';
import { IssueSelectEvent, STATUS_COLORS, statusColor, statusLabel } from './presentation';
import '@awesome.me/webawesome/dist/components/slider/slider.js';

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
    .replay-bar {
      display: flex;
      flex-direction: column;
      gap: var(--wa-space-xs);
      background: var(--wa-color-surface-raised, #f8fafc);
      border: 1px solid var(--wa-color-surface-border, #e2e8f0);
      border-radius: var(--wa-border-radius-m, 6px);
      padding: var(--wa-space-xs) var(--wa-space-m);
      margin-bottom: var(--wa-space-s);
    }
    .replay-bar.flattened {
      opacity: 0.55;
      background: var(--wa-color-surface-lowered, #f1f5f9);
    }
    .replay-header {
      display: flex;
      align-items: center;
      gap: var(--wa-space-m);
      flex-wrap: wrap;
    }
    .replay-controls {
      display: flex;
      align-items: center;
      gap: var(--wa-space-2xs);
    }
    .slider-container {
      width: 100%;
      padding: 0 var(--wa-space-2xs);
    }
    .commit-info {
      display: flex;
      align-items: center;
      gap: var(--wa-space-s);
      font-size: var(--wa-font-size-xs, 12px);
      color: var(--wa-color-text-quiet, #64748b);
      flex-wrap: wrap;
      flex: 1;
    }
    .commit-step {
      font-weight: 600;
      color: var(--wa-color-text-normal, #0f172a);
      font-variant-numeric: tabular-nums;
    }
    .commit-msg {
      font-family: var(--wa-font-family-mono, monospace);
      color: var(--wa-color-text-link, #0284c7);
      background: var(--wa-color-surface-default, #ffffff);
      border: 1px solid var(--wa-color-surface-border, #e2e8f0);
      padding: 2px 8px;
      border-radius: 4px;
      max-width: 480px;
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
    }
    .commit-meta {
      color: var(--wa-color-text-quiet, #64748b);
      font-size: var(--wa-font-size-2xs, 11px);
    }
    .live-badge {
      display: inline-flex;
      align-items: center;
      gap: 6px;
      font-weight: 600;
      color: #16a34a;
      font-size: var(--wa-font-size-xs, 12px);
    }
    .live-dot {
      width: 8px;
      height: 8px;
      border-radius: 50%;
      background: #16a34a;
      box-shadow: 0 0 0 2px rgba(22, 163, 74, 0.25);
    }
    .meta {
      color: var(--wa-color-text-quiet, #64748b);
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
  @state() private timeline: ProjectTimeline | null = null;
  @state() private commitIndex = -1;
  @state() private isPlaying = false;
  @state() private playbackSpeed = 600;

  @query('#cy') private container!: HTMLDivElement;

  private cy?: Core;
  private lastTopology = '';
  private resizeObserver = new ResizeObserver(() => this.cy?.resize());
  private playTimer?: number;
  private activeRequest = 0;

  firstUpdated() {
    this.resizeObserver.observe(this.container);
  }

  disconnectedCallback() {
    super.disconnectedCallback();
    this.pause();
    this.resizeObserver.disconnect();
    this.cy?.destroy();
    this.cy = undefined;
    this.lastTopology = '';
  }

  protected updated(changed: PropertyValues<this>) {
    if (changed.has('projectId')) {
      this.pause();
      this.commitIndex = -1;
      this.timeline = null;
    }
    if (changed.has('projectId') || changed.has('showAll') || changed.has('refreshKey')) {
      void this.load(changed.has('projectId') || changed.has('showAll'));
    }
    if (changed.has('selectedId')) this.highlightSelected();
  }

  private get currentCommit(): ProjectCommit | null {
    if (!this.timeline || this.commitIndex < 0 || this.commitIndex >= this.timeline.commits.length) {
      return null;
    }
    return this.timeline.commits[this.commitIndex];
  }

  private async load(reset: boolean) {
    if (!this.projectId) return;
    try {
      const [timeline, graph] = await Promise.all([
        fetchTimeline(this.projectId).catch((err) => {
          console.warn('Failed to fetch timeline:', err);
          return null;
        }),
        this.commitIndex === -1
          ? fetchGraph(this.projectId, this.showAll)
          : fetchGraph(this.projectId, true, this.timeline?.commits[this.commitIndex]?.hash),
      ]);
      this.timeline = timeline;
      this.error = '';
      this.empty = graph.nodes.length === 0;
      this.render_(graph, reset);
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    }
  }

  private async goToCommit(index: number) {
    if (!this.timeline || this.timeline.flattened || index < 0 || index >= this.timeline.commits.length) {
      return;
    }
    this.commitIndex = index;
    const reqId = ++this.activeRequest;
    const hash = this.timeline.commits[index].hash;
    try {
      const graph = await fetchGraph(this.projectId, true, hash);
      if (reqId !== this.activeRequest) return;
      this.error = '';
      this.empty = graph.nodes.length === 0;
      this.render_(graph, false);
    } catch (e) {
      if (reqId === this.activeRequest) {
        this.error = e instanceof Error ? e.message : String(e);
      }
    }
  }

  private togglePlay() {
    if (this.isPlaying) {
      this.pause();
    } else {
      this.play();
    }
  }

  private play() {
    if (!this.timeline || this.timeline.flattened || this.timeline.commits.length <= 1) return;
    this.isPlaying = true;
    if (this.commitIndex === -1 || this.commitIndex >= this.timeline.commits.length - 1) {
      void this.goToCommit(0);
    }
    this.playTimer = window.setInterval(() => {
      if (!this.timeline || this.commitIndex >= this.timeline.commits.length - 1) {
        this.pause();
        return;
      }
      void this.goToCommit(this.commitIndex + 1);
    }, this.playbackSpeed);
  }

  private pause() {
    this.isPlaying = false;
    if (this.playTimer !== undefined) {
      clearInterval(this.playTimer);
      this.playTimer = undefined;
    }
  }

  private stepBackward() {
    this.pause();
    if (!this.timeline || this.commitIndex <= 0) return;
    void this.goToCommit(this.commitIndex - 1);
  }

  private stepForward() {
    this.pause();
    if (!this.timeline) return;
    if (this.commitIndex === -1) return;
    if (this.commitIndex < this.timeline.commits.length - 1) {
      void this.goToCommit(this.commitIndex + 1);
    }
  }

  private toggleSpeed() {
    if (this.playbackSpeed === 800) this.playbackSpeed = 400;
    else if (this.playbackSpeed === 400) this.playbackSpeed = 200;
    else this.playbackSpeed = 800;

    if (this.isPlaying) {
      this.pause();
      this.play();
    }
  }

  private resetToLive() {
    this.pause();
    this.commitIndex = -1;
    void this.load(false);
  }

  private onSliderInput(e: Event) {
    const target = e.target as HTMLElement & { value: number | string };
    const val = Number(target.value);
    if (!Number.isNaN(val) && val !== this.commitIndex) {
      this.pause();
      void this.goToCommit(val);
    }
  }

  private onSliderChange(e: Event) {
    const target = e.target as HTMLElement & { value: number | string };
    const val = Number(target.value);
    if (!Number.isNaN(val) && val !== this.commitIndex) {
      this.pause();
      void this.goToCommit(val);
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
    const totalCommits = this.timeline?.commits.length ?? 0;
    const isFlattened = Boolean(this.timeline?.flattened);
    const sliderMax = Math.max(0, totalCommits - 1);
    const sliderVal = this.commitIndex === -1 ? sliderMax : this.commitIndex;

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

      <div class="replay-bar ${isFlattened ? 'flattened' : ''}">
        <div class="replay-header">
          <div class="replay-controls">
            <wa-button
              size="s"
              appearance=${this.isPlaying ? 'filled' : 'outlined'}
              variant=${this.isPlaying ? 'primary' : 'default'}
              ?disabled=${!this.timeline || isFlattened}
              @click=${this.togglePlay}
              title=${this.isPlaying ? 'Pause replay' : 'Play replay'}
            >
              <wa-icon slot="start" name=${this.isPlaying ? 'pause' : 'play'}></wa-icon>
              ${this.isPlaying ? 'Pause' : 'Play'}
            </wa-button>
            <wa-button
              size="s"
              appearance="outlined"
              ?disabled=${!this.timeline || isFlattened || this.commitIndex <= 0}
              @click=${this.stepBackward}
              title="Previous commit"
            >
              <wa-icon slot="start" name="backward-step"></wa-icon>
            </wa-button>
            <wa-button
              size="s"
              appearance="outlined"
              ?disabled=${!this.timeline || isFlattened || (this.commitIndex >= totalCommits - 1 && this.commitIndex !== -1)}
              @click=${this.stepForward}
              title="Next commit"
            >
              <wa-icon slot="start" name="forward-step"></wa-icon>
            </wa-button>
            <wa-button
              size="s"
              appearance="outlined"
              ?disabled=${!this.timeline || isFlattened}
              @click=${this.toggleSpeed}
              title="Playback speed"
            >
              ${this.playbackSpeed === 200 ? '4x' : this.playbackSpeed === 400 ? '2x' : '1x'}
            </wa-button>
            <wa-button
              size="s"
              appearance=${this.commitIndex === -1 ? 'filled' : 'outlined'}
              variant=${this.commitIndex === -1 ? 'brand' : 'default'}
              @click=${this.resetToLive}
              title="Return to live HEAD state"
            >
              <wa-icon slot="start" name="clock-rotate-left"></wa-icon>
              Live
            </wa-button>
          </div>

          <div class="commit-info">
            ${isFlattened
              ? html`<wa-badge variant="neutral" pill>Flattened history · replay unavailable</wa-badge>`
              : this.commitIndex === -1
                ? html`
                    <span class="live-badge"><span class="live-dot"></span> LIVE HEAD</span>
                    <span class="meta">${this.timeline ? `${this.timeline.total_commits} commits in project history` : ''}</span>
                  `
                : html`
                    <span class="commit-step">Step ${this.commitIndex + 1}/${totalCommits}</span>
                    <span class="commit-msg">${this.currentCommit?.message}</span>
                    <span class="commit-meta">
                      ${this.currentCommit?.date ? new Date(this.currentCommit.date).toLocaleString() : ''}
                      · ${this.currentCommit?.committer}
                    </span>
                  `}
          </div>
        </div>

        <div class="slider-container">
          <wa-slider
            min="0"
            max=${sliderMax}
            value=${sliderVal}
            ?disabled=${!this.timeline || isFlattened}
            @input=${this.onSliderInput}
            @change=${this.onSliderChange}
          ></wa-slider>
        </div>
      </div>

      ${this.error ? html`<wa-callout variant="danger">${this.error}</wa-callout>` : nothing}
      ${this.empty ? html`<div class="message">No issues to graph.</div>` : nothing}
      <div id="cy"></div>
    `;
  }
}
