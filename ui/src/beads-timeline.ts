import { LitElement, css, html, nothing, type PropertyValues } from 'lit';
import { customElement, property, query, state } from 'lit/decorators.js';
import { lustrousBase, lustrousFocusRing, lustrousStateLayer, lustrousType } from '@ghchinoy/lustrous-lit/theme';
import '@ghchinoy/lustrous-lit/components/lustrous-badge';
import '@ghchinoy/lustrous-lit/components/lustrous-banner';
import '@ghchinoy/lustrous-lit/components/lustrous-box';
import '@ghchinoy/lustrous-lit/components/lustrous-flex';
import '@ghchinoy/lustrous-lit/components/lustrous-progress-bar';
import '@ghchinoy/lustrous-lit/components/lustrous-text';

import * as echarts from 'echarts/core';
import { BarChart, CustomChart, LineChart } from 'echarts/charts';
import {
  DataZoomComponent,
  GridComponent,
  LegendComponent,
  TooltipComponent,
} from 'echarts/components';
import { CanvasRenderer } from 'echarts/renderers';
import type { CustomSeriesRenderItemAPI, CustomSeriesRenderItemParams } from 'echarts/types/dist/shared';

import { fetchEpics, fetchIssues, type EpicStatus, type ListedIssue } from './api';
import { IssueSelectEvent, statusColor, statusLabel } from './presentation';

echarts.use([
  BarChart,
  CustomChart,
  LineChart,
  DataZoomComponent,
  GridComponent,
  LegendComponent,
  TooltipComponent,
  CanvasRenderer,
]);

const DAY_MS = 24 * 60 * 60 * 1000;
/** Gantt rows are capped so the chart stays legible on large projects. */
const MAX_GANTT_ROWS = 60;
const THROUGHPUT_DAYS = 30;

function dayKey(ts: number): string {
  return new Date(ts).toISOString().slice(0, 10);
}

/** Daily created/closed counts for the last `days` days, oldest first. */
export function throughput(issues: ListedIssue[], days: number, now = Date.now()) {
  const start = now - (days - 1) * DAY_MS;
  const keys: string[] = [];
  for (let t = start; t <= now; t += DAY_MS) keys.push(dayKey(t));
  const created = new Map(keys.map((k) => [k, 0]));
  const closed = new Map(keys.map((k) => [k, 0]));
  for (const issue of issues) {
    const c = issue.created_at && dayKey(Date.parse(issue.created_at));
    if (c && created.has(c)) created.set(c, created.get(c)! + 1);
    const d = issue.closed_at && dayKey(Date.parse(issue.closed_at));
    if (d && closed.has(d)) closed.set(d, closed.get(d)! + 1);
  }
  return {
    days: keys,
    created: keys.map((k) => created.get(k)!),
    closed: keys.map((k) => closed.get(k)!),
  };
}

/**
 * Project progress over time: epic completion, a created→started→closed Gantt
 * chart, and daily throughput.
 */
@customElement('beads-timeline')
export class BeadsTimeline extends LitElement {
  static override styles = [
    lustrousBase,
    lustrousFocusRing,
    lustrousStateLayer,
    css`
      :host {
        display: block;
      }
      section {
        margin-bottom: var(--lustrous-space-2xl);
      }
      .epic {
        display: grid;
        grid-template-columns: minmax(0, 1fr) 180px max-content;
        align-items: center;
        gap: var(--lustrous-space-m);
        padding: var(--lustrous-space-xs) var(--lustrous-space-s);
        border-radius: var(--lustrous-radius-m);
        cursor: pointer;
        border: none;
        background: transparent;
        color: var(--lustrous-color-on-surface);
        width: 100%;
        text-align: start;
        font: inherit;
      }
      .epic:hover .name {
        color: var(--lustrous-color-primary);
      }
      .name {
        ${lustrousType('body-small')}
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .id {
        ${lustrousType('body-small-emphasized')}
        font-family: var(--lustrous-font-code);
      }
      .count {
        ${lustrousType('body-small')}
        color: var(--lustrous-text-muted);
        font-variant-numeric: tabular-nums;
        display: inline-flex;
        align-items: center;
        gap: var(--lustrous-space-xs);
      }
      .chart {
        width: 100%;
        height: 320px;
      }
    `,
  ];

  @property() projectId = '';
  @property({ type: Number }) refreshKey = 0;

  @state() private epics: EpicStatus[] = [];
  @state() private issues: ListedIssue[] = [];
  @state() private error = '';

  @query('#gantt') private ganttEl!: HTMLDivElement;
  @query('#throughput') private throughputEl!: HTMLDivElement;

  private gantt?: echarts.ECharts;
  private flow?: echarts.ECharts;
  private resizeObserver = new ResizeObserver(() => {
    this.gantt?.resize();
    this.flow?.resize();
  });

  override connectedCallback() {
    super.connectedCallback();
    this.resizeObserver.observe(this);
  }

  override disconnectedCallback() {
    super.disconnectedCallback();
    this.resizeObserver.disconnect();
    this.gantt?.dispose();
    this.flow?.dispose();
    this.gantt = this.flow = undefined;
  }

  // Untyped so private @state fields can be checked too.
  protected override updated(changed: PropertyValues) {
    if (changed.has('projectId') || changed.has('refreshKey')) void this.load();
    if (changed.has('issues')) this.drawCharts();
  }

  private async load() {
    if (!this.projectId) return;
    try {
      const [epics, issues] = await Promise.all([
        fetchEpics(this.projectId),
        fetchIssues(this.projectId, true),
      ]);
      this.epics = epics.sort(
        (a, b) => Number(a.epic.status === 'closed') - Number(b.epic.status === 'closed') ||
          a.epic.priority - b.epic.priority,
      );
      this.issues = issues;
      this.error = '';
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    }
  }

  private drawCharts() {
    this.drawGantt();
    this.drawThroughput();
  }

  private drawGantt() {
    const now = Date.now();
    const rows = this.issues
      .filter((i) => i.created_at && i.issue_type !== 'epic')
      .sort((a, b) => Date.parse(b.updated_at ?? b.created_at!) - Date.parse(a.updated_at ?? a.created_at!))
      .slice(0, MAX_GANTT_ROWS)
      .sort((a, b) => Date.parse(a.created_at!) - Date.parse(b.created_at!));

    // Each datum: [row, created, started, end, id, status, title].
    const data = rows.map((i, row) => {
      const created = Date.parse(i.created_at!);
      const started = i.started_at ? Date.parse(i.started_at) : NaN;
      const end = i.closed_at ? Date.parse(i.closed_at) : now;
      return [row, created, started, end, i.id, i.status, i.title];
    });

    this.gantt ??= echarts.init(this.ganttEl);
    this.gantt.off('click');
    this.gantt.on('click', (p) => {
      const id = (p.data as unknown[] | undefined)?.[4];
      if (typeof id === 'string') this.dispatchEvent(new IssueSelectEvent(id));
    });
    this.gantt.setOption(
      {
        grid: { left: 110, right: 24, top: 10, bottom: 50 },
        tooltip: {
          formatter: (p: { data: unknown[] }) => {
            const [, created, started, end, id, status, title] = p.data as [
              number, number, number, number, string, string, string,
            ];
            const fmt = (t: number) => new Date(t).toLocaleString();
            return [
              `<b>${id}</b> ${escapeHTML(title)}`,
              `Status: ${statusLabel(status)}`,
              `Created: ${fmt(created)}`,
              Number.isNaN(started) ? '' : `Started: ${fmt(started)}`,
              status === 'closed' ? `Closed: ${fmt(end)}` : '',
            ]
              .filter(Boolean)
              .join('<br>');
          },
        },
        xAxis: { type: 'time' },
        yAxis: {
          type: 'category',
          data: rows.map((i) => i.id),
          inverse: true,
          axisLabel: { fontSize: 10 },
        },
        dataZoom: [{ type: 'slider', xAxisIndex: 0, height: 16, bottom: 10 }, { type: 'inside', xAxisIndex: 0 }],
        series: [
          {
            type: 'custom',
            encode: { x: [1, 3], y: 0 },
            data,
            renderItem: (_params: CustomSeriesRenderItemParams, api: CustomSeriesRenderItemAPI) => {
              const row = api.value(0) as number;
              const created = api.value(1) as number;
              const started = api.value(2) as number;
              const end = api.value(3) as number;
              const status = api.value(5) as string;
              const bandHeight = (api.size!([0, 1]) as number[])[1] * 0.6;
              const [x0, y] = api.coord([created, row]);
              const [xEnd] = api.coord([end, row]);
              const color = statusColor(status);
              const children: object[] = [];
              // Waiting (created → started, or → end if never started): faint.
              const waitEnd = Number.isNaN(started) ? xEnd : api.coord([started, row])[0];
              children.push({
                type: 'rect',
                shape: { x: x0, y: y - bandHeight / 2, width: Math.max(waitEnd - x0, 2), height: bandHeight },
                style: { fill: color, opacity: 0.25 },
              });
              // Active (started → end): solid.
              if (!Number.isNaN(started)) {
                children.push({
                  type: 'rect',
                  shape: { x: waitEnd, y: y - bandHeight / 2, width: Math.max(xEnd - waitEnd, 2), height: bandHeight },
                  style: { fill: color },
                });
              }
              return { type: 'group', children };
            },
          },
        ],
      },
      true,
    );
    this.gantt.resize({ height: Math.max(200, rows.length * 18 + 70) });
  }

  private drawThroughput() {
    const { days, created, closed } = throughput(this.issues, THROUGHPUT_DAYS);
    this.flow ??= echarts.init(this.throughputEl);
    this.flow.setOption(
      {
        grid: { left: 40, right: 24, top: 36, bottom: 30 },
        legend: { top: 0 },
        tooltip: { trigger: 'axis' },
        xAxis: { type: 'category', data: days.map((d) => d.slice(5)) },
        yAxis: { type: 'value', minInterval: 1 },
        series: [
          { name: 'Created', type: 'bar', data: created, itemStyle: { color: statusColor('in_progress') } },
          { name: 'Closed', type: 'bar', data: closed, itemStyle: { color: statusColor('open') } },
        ],
      },
      true,
    );
  }

  override render() {
    return html`
      ${this.error
        ? html`<lustrous-box margin-bottom="m">
            <lustrous-banner variant="error" heading="Failed to load timeline" description=${this.error}></lustrous-banner>
          </lustrous-box>`
        : nothing}
      <section>
        <lustrous-text variant="headline-small" heading="3" block margin-bottom="s">Epic progress</lustrous-text>
        ${this.epics.length
          ? this.epics.map(
              (e) => html`
                <button
                  type="button"
                  class="epic state-layer focus-ring"
                  @click=${() => this.dispatchEvent(new IssueSelectEvent(e.epic.id))}
                >
                  <span class="name"><span class="id">${e.epic.id}</span> ${e.epic.title}</span>
                  <lustrous-progress-bar
                    value=${e.total_children ? (100 * e.closed_children) / e.total_children : 0}
                    label="${e.epic.id} progress"
                  ></lustrous-progress-bar>
                  <span class="count">
                    ${e.closed_children}/${e.total_children}
                    ${e.eligible_for_close && e.epic.status !== 'closed'
                      ? html`<lustrous-badge tone="positive" icon="checkCircle">ready to close</lustrous-badge>`
                      : nothing}
                  </span>
                </button>
              `,
            )
          : html`<lustrous-text variant="body-small" muted>No open epics.</lustrous-text>`}
      </section>
      <section>
        <lustrous-text variant="headline-small" heading="3" block margin-bottom="s">
          Throughput (last ${THROUGHPUT_DAYS} days)
        </lustrous-text>
        <div id="throughput" class="chart"></div>
      </section>
      <section>
        <lustrous-text variant="headline-small" heading="3" block margin-bottom="xs">Timeline</lustrous-text>
        <lustrous-text variant="body-small" muted block margin-bottom="s">
          Most recently updated ${MAX_GANTT_ROWS} issues. Faint = waiting (created → started), solid = in
          progress (started → closed or now).
        </lustrous-text>
        <div id="gantt" class="chart"></div>
      </section>
    `;
  }
}

function escapeHTML(s: string): string {
  return s.replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);
}
