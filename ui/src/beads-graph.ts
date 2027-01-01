import { LitElement, css, html, nothing, type PropertyValues } from 'lit';
import { customElement, property, query, state } from 'lit/decorators.js';
import { lustrousBase, lustrousFocusRing, lustrousType } from '@ghchinoy/lustrous-lit/theme';
import {
  activity,
  arrowDownward,
  arrowForward,
  aspectRatio,
  chevronLeft,
  chevronRight,
  pause,
  play,
  registerLustrousIcons,
  undo,
} from '@ghchinoy/lustrous-lit/icons';

registerLustrousIcons({
  activity,
  arrowDownward,
  arrowForward,
  aspectRatio,
  chevronLeft,
  chevronRight,
  pause,
  play,
  undo,
});

import '@ghchinoy/lustrous-lit/components/lustrous-badge';
import '@ghchinoy/lustrous-lit/components/lustrous-banner';
import '@ghchinoy/lustrous-lit/components/lustrous-box';
import '@ghchinoy/lustrous-lit/components/lustrous-button';
import '@ghchinoy/lustrous-lit/components/lustrous-flex';
import '@ghchinoy/lustrous-lit/components/lustrous-icon-button';
import '@ghchinoy/lustrous-lit/components/lustrous-segmented-control';
import type { LustrousSegmentOption } from '@ghchinoy/lustrous-lit/components/lustrous-segmented-control';
import '@ghchinoy/lustrous-lit/components/lustrous-text';

import cytoscape, { type Core, type ElementDefinition, type StylesheetJson } from 'cytoscape';
import elk from 'cytoscape-elk';

import { fetchGraph, fetchTimeline, type IssueGraph, type ProjectCommit, type ProjectTimeline } from './api';
import { IssueSelectEvent, STATUS_COLORS, formatDate, statusColor, statusLabel } from './presentation';

cytoscape.use(elk);

type Direction = 'RIGHT' | 'DOWN';

const DIRECTION_OPTIONS: LustrousSegmentOption[] = [
  { value: 'RIGHT', label: 'Left-right', icon: 'arrowForward' },
  { value: 'DOWN', label: 'Top-down', icon: 'arrowDownward' },
];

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
  static override styles = [
    lustrousBase,
    lustrousFocusRing,
    css`
      :host {
        display: flex;
        flex-direction: column;
        height: 100%;
        min-height: 420px;
      }
      .toolbar {
        display: flex;
        align-items: center;
        gap: var(--lustrous-space-s);
        flex-wrap: wrap;
        margin-bottom: var(--lustrous-space-s);
      }
      .legend {
        display: flex;
        gap: var(--lustrous-space-s);
        flex-wrap: wrap;
        ${lustrousType('caption')}
        color: var(--lustrous-text-muted);
        margin-inline-start: auto;
      }
      .swatch {
        display: inline-block;
        width: 10px;
        height: 10px;
        border-radius: 2px;
        margin-inline-end: 4px;
        vertical-align: middle;
        background: var(--lustrous-color-outline);
      }
      .swatch[data-status='open'] {
        background: var(--lustrous-color-positive);
      }
      .swatch[data-status='in_progress'] {
        background: var(--lustrous-color-primary);
      }
      .swatch[data-status='blocked'] {
        background: var(--lustrous-color-error);
      }
      .swatch[data-status='deferred'] {
        background: var(--lustrous-color-warning);
      }
      .swatch[data-status='closed'] {
        background: var(--lustrous-color-outline);
      }
      .line {
        display: inline-block;
        width: 18px;
        height: 0;
        border-top: 2px solid var(--lustrous-color-outline);
        margin-inline-end: 4px;
        vertical-align: middle;
      }
      .line.blocks {
        border-color: var(--lustrous-color-error);
      }
      .line.relates {
        border-top-style: dashed;
      }
      #cy {
        position: relative;
        flex: 1;
        min-height: 0;
        border: 1px solid var(--lustrous-color-on-surface-low);
        border-radius: var(--lustrous-radius-l);
        background: var(--lustrous-color-surface-bright);
      }
      .replay-bar {
        display: flex;
        flex-direction: column;
        gap: var(--lustrous-space-xs);
        background: var(--lustrous-color-surface-container);
        border: 1px solid var(--lustrous-color-on-surface-low);
        border-radius: var(--lustrous-radius-l);
        padding: var(--lustrous-space-s) var(--lustrous-space-m);
        margin-bottom: var(--lustrous-space-s);
      }
      .replay-bar.flattened {
        opacity: 0.55;
        background: var(--lustrous-color-surface-dim);
      }
      .replay-header {
        display: flex;
        align-items: center;
        gap: var(--lustrous-space-m);
        flex-wrap: wrap;
      }
      .replay-controls {
        display: flex;
        align-items: center;
        gap: var(--lustrous-space-xs);
      }
      .slider-container {
        width: 100%;
        display: flex;
        align-items: center;
      }
      input.scrubber {
        width: 100%;
        height: 6px;
        accent-color: var(--lustrous-color-primary);
        cursor: pointer;
      }
      input.scrubber:disabled {
        cursor: not-allowed;
      }
      .commit-info {
        display: flex;
        align-items: center;
        gap: var(--lustrous-space-s);
        ${lustrousType('caption')}
        color: var(--lustrous-text-muted);
        flex-wrap: wrap;
        flex: 1;
      }
      .commit-step {
        ${lustrousType('body-small-emphasized')}
        color: var(--lustrous-color-on-surface);
        font-variant-numeric: tabular-nums;
      }
      .commit-msg {
        font-family: var(--lustrous-font-code);
        color: var(--lustrous-color-primary);
        background: var(--lustrous-color-surface-bright);
        border: 1px solid var(--lustrous-color-on-surface-low);
        padding: 2px 8px;
        border-radius: var(--lustrous-radius-s);
        max-width: 480px;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .message {
        padding: var(--lustrous-space-l);
      }
    `,
  ];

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

  override firstUpdated() {
    this.resizeObserver.observe(this.container);
  }

  override disconnectedCallback() {
    super.disconnectedCallback();
    this.pause();
    this.resizeObserver.disconnect();
    this.cy?.destroy();
    this.cy = undefined;
    this.lastTopology = '';
  }

  protected override updated(changed: PropertyValues<this>) {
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

  private onSpeedChange(e: CustomEvent<{ value: string }>) {
    const next = Number(e.detail.value);
    if (!Number.isNaN(next) && next > 0) {
      this.playbackSpeed = next;
      if (this.isPlaying) {
        this.pause();
        this.play();
      }
    }
  }

  private resetToLive() {
    this.pause();
    this.commitIndex = -1;
    void this.load(false);
  }

  private onSliderInput(e: Event) {
    const target = e.target as HTMLInputElement;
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

  private onDirectionChange(e: CustomEvent<{ value: string }>) {
    const dir = e.detail.value as Direction;
    if ((dir === 'RIGHT' || dir === 'DOWN') && dir !== this.direction) {
      this.direction = dir;
      this.runLayout();
    }
  }

  private speedOptions(disabled: boolean): LustrousSegmentOption[] {
    return [
      { value: '800', label: '1x', disabled },
      { value: '400', label: '2x', disabled },
      { value: '200', label: '4x', disabled },
    ];
  }

  override render() {
    const totalCommits = this.timeline?.commits.length ?? 0;
    const isFlattened = Boolean(this.timeline?.flattened);
    const replayDisabled = !this.timeline || isFlattened;
    const sliderMax = Math.max(0, totalCommits - 1);
    const sliderVal = this.commitIndex === -1 ? sliderMax : this.commitIndex;

    return html`
      <div class="toolbar">
        <lustrous-button size="s" variant="on-surface" icon="aspectRatio" @click=${() => this.cy?.fit(undefined, 24)}>
          Fit
        </lustrous-button>
        <lustrous-button size="s" variant="on-surface" icon="networkNode" @click=${() => this.runLayout()}>
          Re-layout
        </lustrous-button>
        <lustrous-segmented-control
          size="s"
          label="Graph layout direction"
          .options=${DIRECTION_OPTIONS}
          .value=${this.direction}
          @lustrous-change=${this.onDirectionChange}
        ></lustrous-segmented-control>
        <div class="legend">
          ${Object.keys(STATUS_COLORS).map(
            (s) => html`<span><span class="swatch" data-status=${s}></span>${statusLabel(s)}</span>`,
          )}
          <span><span class="line blocks"></span>blocks</span>
          <span><span class="line relates"></span>relates to</span>
          <span>thick border = P0/P1 · dashed = closed</span>
        </div>
      </div>

      <div class="replay-bar ${isFlattened ? 'flattened' : ''}">
        <div class="replay-header">
          <div class="replay-controls">
            <lustrous-button
              size="s"
              variant=${this.isPlaying ? 'accent' : 'tonal'}
              icon=${this.isPlaying ? 'pause' : 'play'}
              ?disabled=${replayDisabled}
              @click=${this.togglePlay}
            >
              ${this.isPlaying ? 'Pause' : 'Play'}
            </lustrous-button>
            <lustrous-icon-button
              size="s"
              variant="on-surface"
              icon="chevronLeft"
              aria-label="Previous commit"
              ?disabled=${replayDisabled || this.commitIndex <= 0}
              @click=${this.stepBackward}
            ></lustrous-icon-button>
            <lustrous-icon-button
              size="s"
              variant="on-surface"
              icon="chevronRight"
              aria-label="Next commit"
              ?disabled=${replayDisabled || (this.commitIndex >= totalCommits - 1 && this.commitIndex !== -1)}
              @click=${this.stepForward}
            ></lustrous-icon-button>
            <lustrous-segmented-control
              size="s"
              label="Playback speed"
              .options=${this.speedOptions(replayDisabled)}
              .value=${String(this.playbackSpeed)}
              @lustrous-change=${this.onSpeedChange}
            ></lustrous-segmented-control>
            <lustrous-button
              size="s"
              variant=${this.commitIndex === -1 ? 'accent' : 'on-surface'}
              icon="undo"
              @click=${this.resetToLive}
            >
              Live
            </lustrous-button>
          </div>

          <div class="commit-info">
            ${isFlattened
              ? html`<lustrous-badge tone="default" icon="lock">Flattened history · replay unavailable</lustrous-badge>`
              : this.commitIndex === -1
                ? html`
                    <lustrous-badge tone="positive" icon="activity">LIVE HEAD</lustrous-badge>
                    <span>${this.timeline ? `${this.timeline.total_commits} commits in project history` : ''}</span>
                  `
                : html`
                    <span class="commit-step">Step ${this.commitIndex + 1}/${totalCommits}</span>
                    <span class="commit-msg">${this.currentCommit?.message}</span>
                    <span>
                      ${formatDate(this.currentCommit?.date)} · ${this.currentCommit?.committer}
                    </span>
                  `}
          </div>
        </div>

        <div class="slider-container">
          <input
            type="range"
            class="scrubber focus-ring"
            aria-label="History timeline scrubber"
            min="0"
            max=${sliderMax}
            .value=${String(sliderVal)}
            ?disabled=${!this.timeline || isFlattened}
            @input=${this.onSliderInput}
            @change=${this.onSliderInput}
          />
        </div>
      </div>

      ${this.error
        ? html`<lustrous-box margin-bottom="s">
            <lustrous-banner variant="error" heading="Graph error" description=${this.error}></lustrous-banner>
          </lustrous-box>`
        : nothing}
      ${this.empty ? html`<div class="message"><lustrous-text muted>No issues to graph.</lustrous-text></div>` : nothing}
      <div id="cy"></div>
    `;
  }
}
