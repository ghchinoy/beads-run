import { LitElement, css, html, nothing } from 'lit';
import { customElement, property } from 'lit/decorators.js';
import { lustrousBase, lustrousFocusRing, lustrousStateLayer, lustrousType } from '@ghchinoy/lustrous-lit/theme';
import '@ghchinoy/lustrous-lit/components/lustrous-badge';
import '@ghchinoy/lustrous-lit/components/lustrous-box';
import '@ghchinoy/lustrous-lit/components/lustrous-flex';
import '@ghchinoy/lustrous-lit/components/lustrous-text';
import '@ghchinoy/lustrous-lit/components/lustrous-timeline';

import type { IssueComment, IssueDetails, RelatedIssue } from './api';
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
    lustrousBase,
    lustrousFocusRing,
    lustrousStateLayer,
    css`
      :host {
        display: block;
      }
      .metadata {
        display: grid;
        grid-template-columns: max-content minmax(0, 1fr);
        gap: var(--lustrous-space-s) var(--lustrous-space-l);
        align-items: baseline;
      }
      .label {
        ${lustrousType('body-small-emphasized')}
        color: var(--lustrous-text-muted);
        text-align: end;
      }
      .value {
        ${lustrousType('body-small')}
        color: var(--lustrous-color-on-surface);
        overflow-wrap: anywhere;
      }
      .mono {
        font-family: var(--lustrous-font-code);
      }
      ul.related {
        list-style: none;
        padding: 0;
        margin: 0;
        display: flex;
        flex-direction: column;
        gap: var(--lustrous-space-xs);
      }
      .related-item {
        display: flex;
        align-items: center;
        gap: var(--lustrous-space-s);
        padding: var(--lustrous-space-xs) var(--lustrous-space-s);
        border-radius: var(--lustrous-radius-m);
        background: var(--lustrous-color-surface-container-low);
        border: 1px solid var(--lustrous-color-on-surface-low);
        cursor: pointer;
        width: 100%;
        text-align: start;
        font: inherit;
        color: inherit;
      }
      .related-id {
        ${lustrousType('body-small-emphasized')}
        font-family: var(--lustrous-font-code);
        color: var(--lustrous-color-primary);
        flex-shrink: 0;
      }
      .related-title {
        ${lustrousType('body-small')}
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
        flex: 1;
      }
      ul.comments {
        list-style: none;
        padding: 0;
        margin: 0;
        display: flex;
        flex-direction: column;
        gap: var(--lustrous-space-s);
      }
      .comment-card {
        display: flex;
        flex-direction: column;
        gap: var(--lustrous-space-xs);
        padding: var(--lustrous-space-s) var(--lustrous-space-m);
        border-radius: var(--lustrous-radius-m);
        background: var(--lustrous-color-surface-container-low);
        border: 1px solid var(--lustrous-color-on-surface-low);
        overflow-wrap: anywhere;
      }
      .comment-header {
        display: flex;
        align-items: baseline;
        justify-content: space-between;
        gap: var(--lustrous-space-s);
        flex-wrap: wrap;
      }
      .comment-author {
        ${lustrousType('body-small-emphasized')}
        color: var(--lustrous-color-on-surface);
        overflow-wrap: anywhere;
      }
      .comment-time {
        ${lustrousType('body-small')}
        color: var(--lustrous-text-muted);
        flex-shrink: 0;
      }
    `,
  ];

  @property({ attribute: false }) issue: IssueDetails | null = null;

  private renderDate(value?: string) {
    const formatted = formatDate(value);
    if (!formatted) return html`<lustrous-text variant="body-small" muted>N/A</lustrous-text>`;
    return html`<lustrous-text variant="body-small">${formatted}</lustrous-text>`;
  }

  private renderTextSection(title: string, content?: string) {
    const trimmed = content?.trim();
    if (!trimmed) return nothing;
    return html`
      <lustrous-box>
        <lustrous-text variant="body-medium-emphasized" heading="3" block margin-bottom="xs">
          ${title}
        </lustrous-text>
        <lustrous-box
          background="surface-container-low"
          border
          border-radius="m"
          padding="m"
          overflow-wrap="anywhere"
        >
          <lustrous-text variant="body-medium" wrap="pre-wrap" block>${trimmed}</lustrous-text>
        </lustrous-box>
      </lustrous-box>
    `;
  }

  private renderComments(comments?: IssueComment[]) {
    if (!comments?.length) return nothing;
    return html`
      <lustrous-box>
        <lustrous-flex align="center" gap="s" margin-bottom="s">
          <lustrous-text variant="body-medium-emphasized" heading="3">Comments</lustrous-text>
          <lustrous-badge tone="default">${comments.length}</lustrous-badge>
        </lustrous-flex>
        <ul class="comments">
          ${comments.map((c) => {
            const body = (c.text ?? c.body ?? '').trim();
            const timestamp = formatDate(c.created_at);
            return html`
              <li class="comment-card">
                <div class="comment-header">
                  <span class="comment-author">${c.author || 'Unknown'}</span>
                  ${timestamp ? html`<span class="comment-time">${timestamp}</span>` : nothing}
                </div>
                ${body
                  ? html`<lustrous-text variant="body-small" wrap="pre-wrap" block>${body}</lustrous-text>`
                  : html`<lustrous-text variant="body-small" muted block>Empty comment.</lustrous-text>`}
              </li>
            `;
          })}
        </ul>
      </lustrous-box>
    `;
  }

  private renderLifecycle(issue: IssueDetails) {
    if (!issue.created_at && !issue.started_at && !issue.closed_at) return nothing;
    const isClosed = issue.status === 'closed';
    const isStarted = Boolean(issue.started_at) || issue.status === 'in_progress';

    return html`
      <lustrous-box margin-top="l">
        <lustrous-text variant="body-medium-emphasized" heading="3" block margin-bottom="s">
          Lifecycle
        </lustrous-text>
        <lustrous-timeline label="Issue lifecycle">
          ${issue.created_at
            ? html`<lustrous-timeline-item
                status=${isStarted || isClosed ? 'past' : 'active'}
                marker-label="Created"
                heading="Opened ${issue.created_by ? `by ${issue.created_by}` : ''}"
                heading-variant="body-medium-emphasized"
                time-label=${formatDate(issue.created_at)}
              ></lustrous-timeline-item>`
            : nothing}
          ${issue.started_at
            ? html`<lustrous-timeline-item
                status=${isClosed ? 'past' : 'active'}
                marker-label="In progress"
                heading="Started ${issue.assignee ? `by ${issue.assignee}` : ''}"
                heading-variant="body-medium-emphasized"
                time-label=${formatDate(issue.started_at)}
              ></lustrous-timeline-item>`
            : nothing}
          ${issue.closed_at
            ? html`<lustrous-timeline-item
                status="active"
                icon="checkCircle"
                heading="Closed"
                heading-variant="body-medium-emphasized"
                time-label=${formatDate(issue.closed_at)}
              >
                ${issue.close_reason
                  ? html`<lustrous-text variant="body-small" muted>${issue.close_reason}</lustrous-text>`
                  : nothing}
              </lustrous-timeline-item>`
            : nothing}
        </lustrous-timeline>
      </lustrous-box>
    `;
  }

  private renderRelated(title: string, related?: RelatedIssue[]) {
    if (!related?.length) return nothing;
    return html`
      <lustrous-box margin-top="l">
        <lustrous-text variant="body-medium-emphasized" heading="3" block margin-bottom="s">
          ${title}
        </lustrous-text>
        <ul class="related">
          ${related.map(
            (r) => html`<li>
              <button
                type="button"
                class="related-item state-layer focus-ring"
                @click=${() => this.dispatchEvent(new IssueSelectEvent(r.id))}
              >
                <lustrous-badge tone=${statusTone(r.status)}>${statusLabel(r.status)}</lustrous-badge>
                ${r.dependency_type
                  ? html`<lustrous-badge tone="default">${r.dependency_type}</lustrous-badge>`
                  : nothing}
                <span class="related-id">${r.id}</span>
                <span class="related-title">${r.title}</span>
              </button>
            </li>`,
          )}
        </ul>
      </lustrous-box>
    `;
  }

  override render() {
    const issue = this.issue;
    if (!issue) {
      return html`<lustrous-text muted>Select an issue to see details.</lustrous-text>`;
    }
    return html`
      <lustrous-flex direction="column" gap="m">
        <lustrous-text variant="headline-small" heading="2" block>${issue.title}</lustrous-text>

        <lustrous-flex gap="xs" wrap="wrap" align="center">
          <lustrous-badge tone="default"><span class="mono">${issue.id}</span></lustrous-badge>
          <lustrous-badge tone=${statusTone(issue.status)}>${statusLabel(issue.status)}</lustrous-badge>
          <lustrous-badge tone=${priorityTone(issue.priority)}>P${issue.priority}</lustrous-badge>
          <lustrous-badge tone="default" icon=${typeIcon(issue.issue_type)}>${issue.issue_type}</lustrous-badge>
          ${issue.labels?.map((l) => html`<lustrous-badge tone="violet">${l}</lustrous-badge>`)}
        </lustrous-flex>

        <lustrous-box background="surface-container" border-radius="l" padding="l">
          <div class="metadata">
            <div class="label">Assignee</div>
            <div class="value">
              ${issue.assignee || html`<lustrous-text variant="body-small" muted>Unassigned</lustrous-text>`}
            </div>
            <div class="label">Owner</div>
            <div class="value">
              ${issue.owner || html`<lustrous-text variant="body-small" muted>Unknown</lustrous-text>`}
            </div>
            <div class="label">Author</div>
            <div class="value">
              ${issue.created_by || html`<lustrous-text variant="body-small" muted>Unknown</lustrous-text>`}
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
        </lustrous-box>

        <lustrous-box>
          <lustrous-text variant="body-medium-emphasized" heading="3" block margin-bottom="xs">
            Description
          </lustrous-text>
          ${issue.description
            ? html`<lustrous-text variant="body-medium" wrap="pre-wrap" block>${issue.description}</lustrous-text>`
            : html`<lustrous-text variant="body-medium" muted block>No description provided.</lustrous-text>`}
        </lustrous-box>

        ${this.renderTextSection('Design', issue.design)}
        ${this.renderTextSection('Acceptance Criteria', issue.acceptance_criteria)}
        ${this.renderTextSection('Notes', issue.notes)}
        ${this.renderComments(issue.comments)}

        ${this.renderLifecycle(issue)}
        ${this.renderRelated('Depends on', issue.dependencies)}
        ${this.renderRelated('Dependents', issue.dependents)}
      </lustrous-flex>
    `;
  }
}
