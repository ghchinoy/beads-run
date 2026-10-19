import { LitElement, css, html, nothing } from 'lit';
import { customElement, property } from 'lit/decorators.js';
import { lumiBase, lumiFocusRing, lumiStateLayer, lumiType } from '@ghchinoy/luminous-lit/theme';
import '@ghchinoy/luminous-lit/components/lumi-badge';
import '@ghchinoy/luminous-lit/components/lumi-box';
import '@ghchinoy/luminous-lit/components/lumi-flex';
import '@ghchinoy/luminous-lit/components/lumi-text';
import '@ghchinoy/luminous-lit/components/lumi-timeline';

import type { IssueDetails, RelatedIssue } from './api';
import {
  IssueSelectEvent,
  formatDate,
  priorityTone,
  statusLabel,
  statusTone,
  typeIcon,
} from './presentation';

/** The detail pane for a single issue. */
@customElement('beads-details')
export class BeadsDetails extends LitElement {
  static override styles = [
    lumiBase,
    lumiFocusRing,
    lumiStateLayer,
    css`
      :host {
        display: block;
      }
      .metadata {
        display: grid;
        grid-template-columns: max-content minmax(0, 1fr);
        gap: var(--lumi-space-s) var(--lumi-space-l);
        align-items: baseline;
      }
      .label {
        ${lumiType('body-small-emphasized')}
        color: var(--lumi-text-muted);
        text-align: end;
      }
      .value {
        ${lumiType('body-small')}
        color: var(--lumi-sys-color-on-surface);
        overflow-wrap: anywhere;
      }
      .mono {
        font-family: var(--lumi-font-code);
      }
      ul.related {
        list-style: none;
        padding: 0;
        margin: 0;
        display: flex;
        flex-direction: column;
        gap: var(--lumi-space-xs);
      }
      .related-item {
        display: flex;
        align-items: center;
        gap: var(--lumi-space-s);
        padding: var(--lumi-space-xs) var(--lumi-space-s);
        border-radius: var(--lumi-radius-m);
        background: var(--lumi-sys-color-surface-container-low);
        border: 1px solid var(--lumi-sys-color-on-surface-low);
        cursor: pointer;
        width: 100%;
        text-align: start;
        font: inherit;
        color: inherit;
      }
      .related-id {
        ${lumiType('body-small-emphasized')}
        font-family: var(--lumi-font-code);
        color: var(--lumi-sys-color-primary);
        flex-shrink: 0;
      }
      .related-title {
        ${lumiType('body-small')}
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
        flex: 1;
      }
    `,
  ];

  @property({ attribute: false }) issue: IssueDetails | null = null;

  private renderDate(value?: string) {
    const formatted = formatDate(value);
    if (!formatted) return html`<lumi-text variant="body-small" muted>N/A</lumi-text>`;
    return html`<lumi-text variant="body-small">${formatted}</lumi-text>`;
  }

  private renderLifecycle(issue: IssueDetails) {
    if (!issue.created_at && !issue.started_at && !issue.closed_at) return nothing;
    const isClosed = issue.status === 'closed';
    const isStarted = Boolean(issue.started_at) || issue.status === 'in_progress';

    return html`
      <lumi-box margin-top="l">
        <lumi-text variant="body-medium-emphasized" heading="3" block margin-bottom="s">
          Lifecycle
        </lumi-text>
        <lumi-timeline label="Issue lifecycle">
          ${issue.created_at
            ? html`<lumi-timeline-item
                status=${isStarted || isClosed ? 'past' : 'active'}
                marker-label="Created"
                heading="Opened ${issue.created_by ? `by ${issue.created_by}` : ''}"
                heading-variant="body-medium-emphasized"
                time-label=${formatDate(issue.created_at)}
              ></lumi-timeline-item>`
            : nothing}
          ${issue.started_at
            ? html`<lumi-timeline-item
                status=${isClosed ? 'past' : 'active'}
                marker-label="In progress"
                heading="Started ${issue.assignee ? `by ${issue.assignee}` : ''}"
                heading-variant="body-medium-emphasized"
                time-label=${formatDate(issue.started_at)}
              ></lumi-timeline-item>`
            : nothing}
          ${issue.closed_at
            ? html`<lumi-timeline-item
                status="active"
                icon="checkCircle"
                heading="Closed"
                heading-variant="body-medium-emphasized"
                time-label=${formatDate(issue.closed_at)}
              >
                ${issue.close_reason
                  ? html`<lumi-text variant="body-small" muted>${issue.close_reason}</lumi-text>`
                  : nothing}
              </lumi-timeline-item>`
            : nothing}
        </lumi-timeline>
      </lumi-box>
    `;
  }

  private renderRelated(title: string, related?: RelatedIssue[]) {
    if (!related?.length) return nothing;
    return html`
      <lumi-box margin-top="l">
        <lumi-text variant="body-medium-emphasized" heading="3" block margin-bottom="s">
          ${title}
        </lumi-text>
        <ul class="related">
          ${related.map(
            (r) => html`<li>
              <button
                type="button"
                class="related-item state-layer focus-ring"
                @click=${() => this.dispatchEvent(new IssueSelectEvent(r.id))}
              >
                <lumi-badge tone=${statusTone(r.status)}>${statusLabel(r.status)}</lumi-badge>
                ${r.dependency_type
                  ? html`<lumi-badge tone="default">${r.dependency_type}</lumi-badge>`
                  : nothing}
                <span class="related-id">${r.id}</span>
                <span class="related-title">${r.title}</span>
              </button>
            </li>`,
          )}
        </ul>
      </lumi-box>
    `;
  }

  override render() {
    const issue = this.issue;
    if (!issue) {
      return html`<lumi-text muted>Select an issue to see details.</lumi-text>`;
    }
    return html`
      <lumi-flex direction="column" gap="m">
        <lumi-text variant="headline-small" heading="2" block>${issue.title}</lumi-text>

        <lumi-flex gap="xs" wrap="wrap" align="center">
          <lumi-badge tone="default"><span class="mono">${issue.id}</span></lumi-badge>
          <lumi-badge tone=${statusTone(issue.status)}>${statusLabel(issue.status)}</lumi-badge>
          <lumi-badge tone=${priorityTone(issue.priority)}>P${issue.priority}</lumi-badge>
          <lumi-badge tone="default" icon=${typeIcon(issue.issue_type)}>${issue.issue_type}</lumi-badge>
          ${issue.labels?.map((l) => html`<lumi-badge tone="violet">${l}</lumi-badge>`)}
        </lumi-flex>

        <lumi-box background="surface-container" border-radius="l" padding="l">
          <div class="metadata">
            <div class="label">Assignee</div>
            <div class="value">
              ${issue.assignee || html`<lumi-text variant="body-small" muted>Unassigned</lumi-text>`}
            </div>
            <div class="label">Owner</div>
            <div class="value">
              ${issue.owner || html`<lumi-text variant="body-small" muted>Unknown</lumi-text>`}
            </div>
            <div class="label">Author</div>
            <div class="value">
              ${issue.created_by || html`<lumi-text variant="body-small" muted>Unknown</lumi-text>`}
            </div>
            <div class="label">Created</div>
            <div class="value">${this.renderDate(issue.created_at)}</div>
            ${issue.started_at
              ? html`<div class="label">Started</div>
                  <div class="value">${this.renderDate(issue.started_at)}</div>`
              : nothing}
            ${issue.updated_at
              ? html`<div class="label">Updated</div>
                  <div class="value">${this.renderDate(issue.updated_at)}</div>`
              : nothing}
            ${issue.closed_at
              ? html`<div class="label">Closed</div>
                  <div class="value">${this.renderDate(issue.closed_at)}</div>
                  <div class="label">Reason</div>
                  <div class="value">${issue.close_reason || 'Unknown'}</div>`
              : nothing}
          </div>
        </lumi-box>

        <lumi-box>
          <lumi-text variant="body-medium-emphasized" heading="3" block margin-bottom="xs">
            Description
          </lumi-text>
          ${issue.description
            ? html`<lumi-text variant="body-medium" wrap="pre-wrap" block>${issue.description}</lumi-text>`
            : html`<lumi-text variant="body-medium" muted block>No description provided.</lumi-text>`}
        </lumi-box>

        ${this.renderLifecycle(issue)}
        ${this.renderRelated('Depends on', issue.dependencies)}
        ${this.renderRelated('Dependents', issue.dependents)}
      </lumi-flex>
    `;
  }
}
