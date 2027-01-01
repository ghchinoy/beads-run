import { LitElement, css, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';

import {
  lustrousBase,
  lustrousFocusRing,
  lustrousType,
} from '@ghchinoy/lustrous-lit/theme';
import { renderIcon } from '@ghchinoy/lustrous-lit/components/lustrous-icon';
import type { LustrousTextInput } from '@ghchinoy/lustrous-lit/components/lustrous-text-input';

import '@ghchinoy/lustrous-lit/components/lustrous-badge';
import '@ghchinoy/lustrous-lit/components/lustrous-box';
import '@ghchinoy/lustrous-lit/components/lustrous-button';
import '@ghchinoy/lustrous-lit/components/lustrous-code-block';
import '@ghchinoy/lustrous-lit/components/lustrous-dialog';
import '@ghchinoy/lustrous-lit/components/lustrous-flex';
import '@ghchinoy/lustrous-lit/components/lustrous-grid';
import '@ghchinoy/lustrous-lit/components/lustrous-icon-button';
import '@ghchinoy/lustrous-lit/components/lustrous-segmented-control';
import '@ghchinoy/lustrous-lit/components/lustrous-text';
import '@ghchinoy/lustrous-lit/components/lustrous-text-input';
import '@ghchinoy/lustrous-lit/components/lustrous-tooltip';

import type { ServiceInfo } from './api';

type SnippetMode = 'agent' | 'cli';

const SNIPPET_OPTIONS = [
  { value: 'agent', label: 'Agent Prompt' },
  { value: 'cli', label: 'CLI Commands' },
];

const PROJECT_ID_RE = /^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/;

/**
 * Sanitizes a user-supplied project ID to match the server's idPattern
 * (`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`). Returns an empty string when no
 * valid leading alphanumeric character remains.
 */
export function sanitizeProjectId(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return '';
  const cleaned = trimmed
    .replace(/\s+/g, '-')
    .replace(/[^A-Za-z0-9._-]/g, '')
    .replace(/^[^A-Za-z0-9]+/, '')
    .slice(0, 128);
  return PROJECT_ID_RE.test(cleaned) ? cleaned : '';
}

/**
 * Top-layer modal dialog displaying runtime deployment metadata from
 * `GET /api/info` and copyable onboarding instructions (Agent Prompt & CLI
 * Commands) with live `<project_id>` substitution.
 */
@customElement('beads-deployment-dialog')
export class BeadsDeploymentDialog extends LitElement {
  static override styles = [
    lustrousBase,
    lustrousFocusRing,
    css`
      :host {
        display: contents;
      }
      .dialog-body {
        display: flex;
        flex-direction: column;
        gap: var(--lustrous-space-xl);
      }
      .section {
        display: flex;
        flex-direction: column;
        gap: var(--lustrous-space-m);
      }
      .section-header {
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: var(--lustrous-space-s);
        flex-wrap: wrap;
      }
      .section-title {
        display: flex;
        align-items: center;
        gap: var(--lustrous-space-xs);
        color: var(--lustrous-color-on-surface);
      }
      .meta-card {
        display: flex;
        flex-direction: column;
        gap: var(--lustrous-space-xs);
        padding: var(--lustrous-space-m);
        border: 1px solid var(--lustrous-color-on-surface-low);
        border-radius: var(--lustrous-radius-l);
        background: var(--lustrous-color-surface-container-low);
      }
      .meta-value {
        ${lustrousType('body-medium-emphasized')}
        font-family: var(--lustrous-font-code);
        color: var(--lustrous-color-on-surface);
        word-break: break-word;
      }
      .uri-row {
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: var(--lustrous-space-s);
        padding: var(--lustrous-space-s) var(--lustrous-space-m);
        border: 1px solid var(--lustrous-color-on-surface-low);
        border-radius: var(--lustrous-radius-l);
        background: var(--lustrous-color-surface-container-low);
      }
      .uri-meta {
        display: flex;
        flex-direction: column;
        gap: var(--lustrous-space-xs);
        min-width: 0;
        flex: 1;
      }
      .uri-value {
        ${lustrousType('body-small')}
        font-family: var(--lustrous-font-code);
        color: var(--lustrous-color-on-surface);
        word-break: break-all;
        user-select: all;
      }
      .divider {
        height: 1px;
        background: var(--lustrous-color-on-surface-low);
      }
      .snippet-toolbar {
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: var(--lustrous-space-s);
        flex-wrap: wrap;
      }
      .github-only-note {
        display: flex;
        flex-direction: column;
        gap: var(--lustrous-space-s);
        padding: var(--lustrous-space-m);
        border: 1px solid var(--lustrous-color-on-surface-low);
        border-radius: var(--lustrous-radius-l);
        background: var(--lustrous-color-surface-container-low);
      }
      .actions-row {
        display: flex;
        align-items: center;
        justify-content: flex-end;
        gap: var(--lustrous-space-s);
        flex-wrap: wrap;
        width: 100%;
      }
      .sr-only {
        position: absolute;
        width: 1px;
        height: 1px;
        padding: 0;
        margin: -1px;
        overflow: hidden;
        clip: rect(0, 0, 0, 0);
        white-space: nowrap;
        border: 0;
      }
    `,
  ];

  @property({ type: Boolean }) open = false;
  @property({ attribute: false }) info: ServiceInfo | null = null;
  @property({ type: String }) appVersion = '';

  @state() private projectIdInput = '';
  @state() private snippetMode: SnippetMode = 'agent';
  @state() private copiedTarget: '' | 'gcs' | 'snippet' = '';
  @state() private copyAnnouncement = '';

  private copyTimer?: number;

  override disconnectedCallback() {
    super.disconnectedCallback();
    window.clearTimeout(this.copyTimer);
  }

  private emitOpenChange(open: boolean) {
    this.dispatchEvent(
      new CustomEvent<{ open: boolean }>('deployment-dialog-toggle', {
        detail: { open },
        bubbles: false,
        composed: false,
      }),
    );
  }

  private onDialogToggle(e: CustomEvent<{ open: boolean }>) {
    if (e.target !== e.currentTarget) return;
    if (this.open !== e.detail.open) {
      this.emitOpenChange(e.detail.open);
    }
  }

  private onSnippetModeChange(e: CustomEvent<{ value: string }>) {
    if (e.target !== e.currentTarget) return;
    if (e.detail.value === 'agent' || e.detail.value === 'cli') {
      this.snippetMode = e.detail.value;
    }
  }

  private async copyText(text: string, target: 'gcs' | 'snippet', label: string) {
    try {
      await navigator.clipboard.writeText(text);
      this.copiedTarget = target;
      this.copyAnnouncement = `${label} copied to clipboard.`;
      window.clearTimeout(this.copyTimer);
      this.copyTimer = window.setTimeout(() => {
        this.copiedTarget = '';
        this.copyAnnouncement = '';
      }, 2200);
    } catch {
      this.copyAnnouncement = 'Clipboard unavailable; select and copy the text manually.';
    }
  }

  private resolvedProjectState(): {
    projectId: string;
    remoteUri: string;
    error: string | null;
    supportingText: string;
  } {
    const base = (this.info?.base_gcs_uri ?? '').replace(/\/+$/, '');
    const raw = this.projectIdInput.trim();
    if (!raw) {
      const remoteUri = base ? `${base}/<project_id>` : '';
      return {
        projectId: '<project_id>',
        remoteUri,
        error: null,
        supportingText: remoteUri
          ? `Remote URI preview: ${remoteUri}`
          : 'Letters, digits, ".", "_", or "-".',
      };
    }

    const sanitized = sanitizeProjectId(raw);
    if (!sanitized) {
      const remoteUri = base ? `${base}/<project_id>` : '';
      return {
        projectId: '<project_id>',
        remoteUri,
        error: 'Project ID must start with a letter or digit and use only letters, digits, ".", "_", or "-".',
        supportingText: remoteUri ? `Remote URI preview: ${remoteUri}` : '',
      };
    }

    const remoteUri = base ? `${base}/${sanitized}` : '';
    const wasSanitized = sanitized !== raw;
    return {
      projectId: sanitized,
      remoteUri,
      error: null,
      supportingText: wasSanitized
        ? `Sanitized to "${sanitized}" — Remote URI: ${remoteUri}`
        : `Remote URI preview: ${remoteUri}`,
    };
  }

  private buildAgentPrompt(remoteUri: string): string {
    const bdVer = this.info?.bd_version;
    const doltVer = this.info?.dolt_version;
    const runtimeNote = bdVer
      ? `This beads-run instance runs bd ${bdVer}${doltVer ? ` and Dolt ${doltVer}` : ''}. Verify local compatibility with \`bd version\` and \`bd doctor\` first; bd refuses auto-migration on remote-backed DBs, so run \`bd migrate schema --force\` if your local schema is older.`
      : 'Verify local `bd version` and `bd doctor` compatibility with this beads-run instance first (run `bd migrate schema --force` if needed before pushing).';

    return [
      `Onboard this repository's Beads (.beads/) Dolt database to Beads Run at:`,
      `${remoteUri}`,
      '',
      `1. Runtime check: ${runtimeNote}`,
      `2. Verify the target path is unused: \`gcloud storage ls "${remoteUri}/"\` (must not already contain another project).`,
      `3. Check existing Dolt remotes with \`bd dolt remote list\`:`,
      `   - Case A (no \`origin\` remote yet):`,
      `     \`bd dolt remote add origin ${remoteUri} && bd dolt push --no-adopt\``,
      `     Caution for public repos: \`bd dolt remote add origin\` writes \`sync.remote\` to \`.beads/config.yaml\`. Do not commit that bucket URI to a public repository if the bucket should stay private (keep it uncommitted or use Case B's named remote instead).`,
      `     Ongoing sync: \`bd sync\``,
      `   - Case B (project already has an \`origin\` Dolt remote, e.g. GitHub/DoltHub):`,
      `     \`bd dolt remote add beads-run ${remoteUri} && bd dolt push --no-adopt --remote beads-run\``,
      `     Ongoing sync: \`bd sync && bd sync --remote beads-run\``,
    ].join('\n');
  }

  private buildCliCommands(remoteUri: string): string {
    return [
      '# Case A: No existing Dolt origin remote',
      `bd dolt remote add origin ${remoteUri} && bd dolt push --no-adopt`,
      '',
      '# Case B: Existing Dolt origin remote (keep origin, add beads-run)',
      `bd dolt remote add beads-run ${remoteUri} && bd dolt push --no-adopt --remote beads-run`,
      '',
      '# Ongoing session sync',
      '# Case A: bd sync',
      '# Case B: bd sync && bd sync --remote beads-run',
    ].join('\n');
  }

  override render() {
    const serviceVersion = this.info?.version || this.appVersion || 'Unknown';
    const bdVersion = this.info?.bd_version || 'Not reported';
    const doltVersion = this.info?.dolt_version || 'Not reported';
    const baseGcsUri = (this.info?.base_gcs_uri ?? '').replace(/\/+$/, '');
    const hasGcs = Boolean(baseGcsUri);
    const { remoteUri, error: projectIdError, supportingText } = this.resolvedProjectState();
    const snippet = hasGcs
      ? this.snippetMode === 'agent'
        ? this.buildAgentPrompt(remoteUri)
        : this.buildCliCommands(remoteUri)
      : '';
    const snippetLabel = this.snippetMode === 'agent' ? 'Agent Onboarding Prompt' : 'Shell Commands (bash)';
    const copyButtonLabel =
      this.copiedTarget === 'snippet'
        ? 'Copied'
        : this.snippetMode === 'agent'
          ? 'Copy Agent Prompt'
          : 'Copy CLI Commands';

    return html`
      <lustrous-dialog
        modal
        size="l"
        dismissible
        mobile-drawer
        heading="Deployment Info & Onboarding"
        ?open=${this.open}
        @lustrous-toggle=${this.onDialogToggle}
      >
        <div class="dialog-body">
          <section class="section" aria-labelledby="deployment-runtime-heading">
            <div class="section-header">
              <div class="section-title">
                ${renderIcon('info', 's')}
                <lustrous-text id="deployment-runtime-heading" variant="body-large-emphasized" heading="3">
                  Deployment & Runtime Info
                </lustrous-text>
              </div>
              <lustrous-badge tone=${hasGcs ? 'positive' : 'accent'} icon=${hasGcs ? 'database' : 'code'}>
                ${hasGcs ? 'GCS Federated + GitHub' : 'GitHub-only mode'}
              </lustrous-badge>
            </div>

            <lustrous-grid columns="3" mobile-columns="1" gap="s">
              <div class="meta-card">
                <lustrous-text variant="caption" muted>Service version</lustrous-text>
                <span class="meta-value">${serviceVersion}</span>
              </div>
              <div class="meta-card">
                <lustrous-text variant="caption" muted>bd CLI</lustrous-text>
                <span class="meta-value">${bdVersion}</span>
              </div>
              <div class="meta-card">
                <lustrous-text variant="caption" muted>Dolt engine</lustrous-text>
                <span class="meta-value">${doltVersion}</span>
              </div>
            </lustrous-grid>

            ${hasGcs
              ? html`
                  <div class="uri-row">
                    <div class="uri-meta">
                      <lustrous-text variant="caption" muted>Base GCS URI (BASE_GCS_URI)</lustrous-text>
                      <code class="uri-value">${baseGcsUri}</code>
                    </div>
                    <lustrous-tooltip side="top" content=${this.copiedTarget === 'gcs' ? 'Copied' : 'Copy Base GCS URI'}>
                      <lustrous-icon-button
                        size="s"
                        variant="on-surface"
                        icon=${this.copiedTarget === 'gcs' ? 'check' : 'copy'}
                        aria-label="Copy Base GCS URI"
                        @click=${() => this.copyText(baseGcsUri, 'gcs', 'Base GCS URI')}
                      ></lustrous-icon-button>
                    </lustrous-tooltip>
                  </div>
                `
              : html`
                  <div class="github-only-note">
                    <lustrous-text variant="body-small-emphasized">
                      GCS federation is not configured on this instance
                    </lustrous-text>
                    <lustrous-text variant="body-small" muted>
                      <code>BASE_GCS_URI</code> is empty, so this deployment operates in GitHub-only mode. Open any
                      repository that exports <code>.beads/issues.jsonl</code> from the project menu or via
                      <code>?github=owner/repo</code>.
                    </lustrous-text>
                  </div>
                `}
          </section>

          <div class="divider" role="separator"></div>

          <section class="section" aria-labelledby="onboard-project-heading">
            <div class="section-header">
              <div class="section-title">
                ${renderIcon('terminal', 's')}
                <lustrous-text id="onboard-project-heading" variant="body-large-emphasized" heading="3">
                  Onboard a New Project
                </lustrous-text>
              </div>
            </div>

            ${hasGcs
              ? html`
                  <lustrous-text variant="body-small" muted>
                    Federate a local <code>.beads/</code> Dolt database to this instance's GCS bucket. Enter an
                    optional project ID to substitute it live into the remote URI and snippets below.
                  </lustrous-text>

                  <lustrous-text-input
                    label="Project ID"
                    caption="Optional"
                    placeholder="<project_id> (e.g. my-service)"
                    .supportingText=${supportingText}
                    .value=${this.projectIdInput}
                    .error=${projectIdError}
                    @input=${(e: Event) => {
                      this.projectIdInput = (e.currentTarget as LustrousTextInput).value;
                    }}
                  >
                    ${this.projectIdInput
                      ? html`<lustrous-icon-button
                          slot="trailing"
                          size="s"
                          variant="on-surface"
                          icon="close"
                          aria-label="Clear project ID"
                          @click=${() => {
                            this.projectIdInput = '';
                          }}
                        ></lustrous-icon-button>`
                      : nothing}
                  </lustrous-text-input>

                  <div class="snippet-toolbar">
                    <lustrous-segmented-control
                      label="Onboarding snippet format"
                      size="s"
                      .options=${SNIPPET_OPTIONS}
                      .value=${this.snippetMode}
                      @lustrous-change=${this.onSnippetModeChange}
                    ></lustrous-segmented-control>
                    <lustrous-button
                      variant="tonal"
                      size="s"
                      icon=${this.copiedTarget === 'snippet' ? 'check' : 'copy'}
                      @click=${() => this.copyText(snippet, 'snippet', snippetLabel)}
                    >
                      ${copyButtonLabel}
                    </lustrous-button>
                  </div>

                  <lustrous-code-block
                    label=${snippetLabel}
                    copy-label=${`Copy ${snippetLabel}`}
                    .code=${snippet}
                    wrap
                  ></lustrous-code-block>
                `
              : html`
                  <lustrous-text variant="body-small" muted>
                    To enable GCS-federated project onboarding, deploy Beads Run with <code>BASE_GCS_URI</code> set to
                    your GCS bucket prefix (for example <code>gs://your-bucket/beads</code>).
                  </lustrous-text>
                `}
          </section>

          <span class="sr-only" role="status" aria-live="polite">${this.copyAnnouncement}</span>
        </div>

        <div slot="actions" class="actions-row">
          <lustrous-button variant="on-surface" size="s" @click=${() => this.emitOpenChange(false)}>
            Close
          </lustrous-button>
        </div>
      </lustrous-dialog>
    `;
  }
}
