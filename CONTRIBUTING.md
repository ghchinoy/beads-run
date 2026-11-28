# Contributing to Beads Run

**`beads-run` follows an Issues-Only contribution policy.** We do not accept unsolicited external pull requests.

Why? This keeps the codebase aligned with strict architectural, security, and quality invariants (including `go-readability`, `make check`, Confused Deputy protections for GitHub tokens, and `bd` issue tracking), and avoids automated PR spam.

## How to Contribute

1. **Bug Reports:** Open a [Bug Report](../../issues/new?template=bug_report.yml) with your `beads-run` version (`./bin/beads-api -version` or `GET /api/info`), source mode (GCS Federated or GitHub JSONL), and reproduction steps.
2. **Feature Requests:** Open a [Feature Request](../../issues/new?template=feature_request.yml) describing the use case and expected behavior.
3. **Forking:** `beads-run` is licensed under [Apache-2.0](LICENSE) — you are welcome to fork and customize it freely for your own environment.

External PRs opened by non-collaborators are automatically closed with a redirect to Issues.
