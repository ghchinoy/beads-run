import { LitElement, css, html, nothing } from 'lit';
import { customElement, property } from 'lit/decorators.js';

import type { IssueDetails, RelatedIssue } from './api';
import {
  IssueSelectEvent,
  priorityVariant,
  statusLabel,
  statusVariant,
  typeIcon,
} from './presentation';

/** The detail pane for a single issue. */
@customElement('beads-details')
export class BeadsDetails extends LitElement {
  static styles = css`
    :host {
      display: block;
    }
    h2 {
      margin-top: 0;
    }
    .badges {
      display: flex;
      gap: var(--wa-space-xs);
      align-items: center;
      flex-wrap: wrap;
      margin-bottom: var(--wa-space-l);
    }
    .metadata {
      display: grid;
      grid-template-columns: max-content 1fr;
      gap: var(--wa-space-xs) var(--wa-space-m);
      font-size: var(--wa-font-size-s);
    }
    .label {
      color: var(--wa-color-text-quiet);
      font-weight: var(--wa-font-weight-semibold);
      text-align: right;
    }
    wa-card {
      width: 100%;
      margin-bottom: var(--wa-space-l);
    }
    .description {
      white-space: pre-wrap;
      line-height: 1.6;
    }
    .quiet {
      color: var(--wa-color-text-quiet);
    }
    ul.related {
      list-style: none;
      padding: 0;
      margin: 0;
    }
    ul.related li {
      display: flex;
      align-items: center;
      gap: var(--wa-space-xs);
      padding: var(--wa-space-2xs) 0;
    }
    ul.related a {
      cursor: pointer;
      color: var(--wa-color-text-link);
    }
  `;

  @property({ attribute: false }) issue: IssueDetails | null = null;

  private renderDate(value?: string) {
    if (!value) return html`<span class="quiet">N/A</span>`;
    return html`<wa-format-date
      date=${value}
      month="short"
      day="numeric"
      year="numeric"
      hour="numeric"
      minute="numeric"
    ></wa-format-date>`;
  }

  private renderRelated(title: string, related?: RelatedIssue[]) {
    if (!related?.length) return nothing;
    return html`
      <h3>${title}</h3>
      <ul class="related">
        ${related.map(
          (r) => html`<li>
            <wa-badge variant=${statusVariant(r.status)} pill>${statusLabel(r.status)}</wa-badge>
            ${r.dependency_type
              ? html`<wa-tag size="s">${r.dependency_type}</wa-tag>`
              : nothing}
            <a @click=${() => this.dispatchEvent(new IssueSelectEvent(r.id))}>${r.id}</a>
            <span>${r.title}</span>
          </li>`,
        )}
      </ul>
    `;
  }

  render() {
    const issue = this.issue;
    if (!issue) {
      return html`<div class="quiet">Select an issue to see details.</div>`;
    }
    return html`
      <h2>${issue.title}</h2>
      <div class="badges">
        <wa-badge variant="neutral" pill>${issue.id}</wa-badge>
        <wa-badge variant=${statusVariant(issue.status)} pill>${statusLabel(issue.status)}</wa-badge>
        <wa-badge variant=${priorityVariant(issue.priority)} pill>P${issue.priority}</wa-badge>
        <wa-badge variant="neutral" pill>
          <wa-icon name=${typeIcon(issue.issue_type)}></wa-icon>&nbsp;${issue.issue_type}
        </wa-badge>
        ${issue.labels?.map((l) => html`<wa-tag size="s">${l}</wa-tag>`)}
      </div>

      <wa-card>
        <div class="metadata">
          <div class="label">Assignee</div>
          <div>${issue.assignee || html`<span class="quiet">Unassigned</span>`}</div>
          <div class="label">Owner</div>
          <div>${issue.owner || html`<span class="quiet">Unknown</span>`}</div>
          <div class="label">Author</div>
          <div>${issue.created_by || html`<span class="quiet">Unknown</span>`}</div>
          <div class="label">Created</div>
          <div>${this.renderDate(issue.created_at)}</div>
          ${issue.started_at
            ? html`<div class="label">Started</div>
                <div>${this.renderDate(issue.started_at)}</div>`
            : nothing}
          ${issue.updated_at
            ? html`<div class="label">Updated</div>
                <div>${this.renderDate(issue.updated_at)}</div>`
            : nothing}
          ${issue.closed_at
            ? html`<div class="label">Closed</div>
                <div>${this.renderDate(issue.closed_at)}</div>
                <div class="label">Reason</div>
                <div>${issue.close_reason || 'Unknown'}</div>`
            : nothing}
        </div>
      </wa-card>

      <h3>Description</h3>
      <div class="description">
        ${issue.description || html`<em class="quiet">No description provided.</em>`}
      </div>

      ${this.renderRelated('Depends on', issue.dependencies)}
      ${this.renderRelated('Dependents', issue.dependents)}
    `;
  }
}
