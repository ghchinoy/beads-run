# Changelog

## [0.7.0](https://github.com/ghchinoy/beads-run/compare/v0.6.0...v0.7.0) (2027-01-01)


### Features

* **ui:** render issue comments, notes, design, and acceptance criteria in details panel (beads-run-7xs) ([a96639a](https://github.com/ghchinoy/beads-run/commit/a96639a6954603ec59f8dfce919ecef9c57e268d))


### Bug Fixes

* **dolt:** drop orphaned server database when cloneInto fails (beads-run-071) ([a9afbfa](https://github.com/ghchinoy/beads-run/commit/a9afbfaafad8338a9440f4f69b56b1576bbee60e))
* **mcp:** typed OutputSchema, GCS show unwrap, assignee/limit filters & sync errors (beads-run-744) ([973dd77](https://github.com/ghchinoy/beads-run/commit/973dd775277022581dd85c4a7d78ce5bfa516a6d))

## [0.6.0](https://github.com/ghchinoy/beads-run/compare/v0.5.0...v0.6.0) (2027-01-01)


### Features

* **info:** expose supported bd and Dolt versions in /api/info, OCI labels, and release metadata (beads-run-pqz) ([20fb677](https://github.com/ghchinoy/beads-run/commit/20fb67742e2c785f84c1dae4cd5ccd2502345fa4))
* **mcp:** adopt mcpkit/transport multiplexer, netsec ingress hardening, and NewHTTPServer (beads-run-72o.3) ([d6cb976](https://github.com/ghchinoy/beads-run/commit/d6cb9762b82f4345f8e8e1781ff49775169b1389))
* **mcp:** singleton MCP server, X-GitHub-Token context middleware, and mcpkit/telemetry (beads-run-72o.2) ([03d9a8a](https://github.com/ghchinoy/beads-run/commit/03d9a8a4f74324b398c9fb910635efe13d9d04a2))
* **mcp:** upgrade MCP domain surface, beads:// resources, and in-memory client tests (beads-run-72o.4) ([6e3fa0b](https://github.com/ghchinoy/beads-run/commit/6e3fa0bd9ece84397f5c66e62e441cd888f46c90))
* **ui:** add deployment info and agent onboarding modal in header (beads-run-yw8) ([b63e721](https://github.com/ghchinoy/beads-run/commit/b63e7218bdcb806035f19369994455c07bd32588))


### Bug Fixes

* **sync:** discover newly onboarded GCS projects on Sync remote and project menu open (beads-run-10c) ([2fea38c](https://github.com/ghchinoy/beads-run/commit/2fea38c64a88c71bb6c7a7b2d5f277da3d558022))

## [0.5.0](https://github.com/ghchinoy/beads-run/compare/v0.4.0...v0.5.0) (2027-01-01)


### Features

* **bd:** upgrade to bd v1.5.1 (schema v75) and Dolt v2.9.1 (beads-run-4h7) ([8e8c387](https://github.com/ghchinoy/beads-run/commit/8e8c387f41a8dd00c31c206e297be2f94af318ea))

## [0.4.0](https://github.com/ghchinoy/beads-run/compare/v0.3.0...v0.4.0) (2027-01-01)


### Features

* **api,ui:** surface structured schema-migration and version-mismatch errors (beads-run-ksa) ([7c86aa8](https://github.com/ghchinoy/beads-run/commit/7c86aa82e48d24b3892f0bfef0212f90a5fdca98))
* **ui:** upgrade @ghchinoy/lustrous-lit to v0.8.3 and fix CSP/icon/event audits ([8af4344](https://github.com/ghchinoy/beads-run/commit/8af434486cae4fd38b390e51b521378d6c51bb33))


### Bug Fixes

* **dolt:** run shared managed dolt sql-server to support Dolt 2.x remotes (beads-run-c9n) ([c2c8b24](https://github.com/ghchinoy/beads-run/commit/c2c8b24582690ba471d00de8bdeb19eb47f1613f))
* **graph:** query remotes/origin/main for timeline and log bd JSON envelope errors (beads-run-248) ([b239433](https://github.com/ghchinoy/beads-run/commit/b2394337a818af06a811e6d9c03f2a8051983916))
* **ui:** group Sync with project source and Refresh with view controls (beads-run-qr6) ([7fbf8c4](https://github.com/ghchinoy/beads-run/commit/7fbf8c463528a8ad172290d7b680fd4730d09654))


### Performance Improvements

* **deploy:** prebuilt bd on Debian runtime, e2-highcpu-8 Cloud Build, and GHCR release deploys (beads-run-6vp, beads-run-tsd, beads-run-ul3) ([eef768c](https://github.com/ghchinoy/beads-run/commit/eef768ce400e7b395d2c903ab4fbab3b1c6e22dd))

## [0.3.0](https://github.com/ghchinoy/beads-run/compare/v0.2.0...v0.3.0) (2026-12-05)


### Features

* **release:** publish multi-arch GHCR container images on release ([3f677c4](https://github.com/ghchinoy/beads-run/commit/3f677c43f6252c469ade748f1c6dfe0fb7cf5f1e))


### Bug Fixes

* **security:** bump Go floor to 1.26.10, pin CI Node 24.22.1, and harden container/ignores ([9ab1b12](https://github.com/ghchinoy/beads-run/commit/9ab1b12f1a5b3035684f8f2f338081202410ac03))

## [0.2.0](https://github.com/ghchinoy/beads-run/compare/v0.1.0...v0.2.0) (2026-11-28)


### Features

* **companion:** add GET /api/summary, /ready, IAP caller ergonomics, and Node 24 ([f105d3d](https://github.com/ghchinoy/beads-run/commit/f105d3d80cb2e515ff34fddc9ce7354ce5c9b22e))

## 0.1.0 (2026-11-28)


### Features

* add details loading spinner and refresh cadence settings ([176461c](https://github.com/ghchinoy/beads-run/commit/176461c1dff30780c18be21042c5b3623d9278e9))
* add GET /projects endpoint to dynamically list GCS directories ([a472428](https://github.com/ghchinoy/beads-run/commit/a472428ecffbee3a282c7a61a5499a5738ca959f))
* add GitHub .beads/issues.jsonl ingestion and watched repos ([9c5e8fa](https://github.com/ghchinoy/beads-run/commit/9c5e8fa3397f61d7417e304a25022d96140a189b))
* add issue type icons to tree items and create a custom bead favicon ([4fd3edd](https://github.com/ghchinoy/beads-run/commit/4fd3eddb42f82363b55ed2ad2a13b98052ece625))
* add show-all toggle and fix selection error ([1fd1054](https://github.com/ghchinoy/beads-run/commit/1fd105492ee66962d6b857d7cf6cbd55657cfc20))
* **api,ui:** use brief list payloads and add Dispatch view (beads-run-brf, beads-run-viz.8) ([8d50c5b](https://github.com/ghchinoy/beads-run/commit/8d50c5b720ed7d8add74943b8fd7257dfcfce95f))
* build Lit+Shoelace UI explorer ([5e4e22a](https://github.com/ghchinoy/beads-run/commit/5e4e22a3714da64ac712ac071270278d30d62bbd))
* **companion:** add GET /api/info, Streamable HTTP /mcp, and /?github= 404 fallback UX ([d9f0421](https://github.com/ghchinoy/beads-run/commit/d9f04214fd240568f19abba1928571bca37fbc19))
* **deploy:** support IAP_MEMBERS, native Cloud Run --iap, and caller SA ([36cb2b0](https://github.com/ghchinoy/beads-run/commit/36cb2b00ea0978bbf6c1a291601fa3d8913e0286))
* **github:** add secure private repo support with scoped tokens and isolated cache ([394af5d](https://github.com/ghchinoy/beads-run/commit/394af5d8330cf57db121aec4b540c088d6ddea5a))
* **graph:** add historical replay with timeline playback and flattened check ([e2d26f6](https://github.com/ghchinoy/beads-run/commit/e2d26f6e20eee1e2946d97ff86a80c0b5544f750))
* implement dynamic path-based access to beads remotes ([5773ca6](https://github.com/ghchinoy/beads-run/commit/5773ca67c4ad2fac5785bbe35671b360ab411844))
* implement split panel layout, rich metadata grid, and polished empty states ([d621c8b](https://github.com/ghchinoy/beads-run/commit/d621c8b224cac9799b0f65afdf854510d680cad7))
* recover from remote schema drift, add port flag and 60s refresh cadences ([e98b25f](https://github.com/ghchinoy/beads-run/commit/e98b25fce9b0c9c443e568387072d7e460d674d0))
* **release:** add app versioning, UI version badge, release-please, and GoReleaser ([a1ffe56](https://github.com/ghchinoy/beads-run/commit/a1ffe56bfe0583af1ca210c551634c4781511c35))
* replace project ID input with a dynamic picklist ([7301c82](https://github.com/ghchinoy/beads-run/commit/7301c82e02f377264ef729dcf101bb3bd93f385d))
* **ui,docs:** upgrade @ghchinoy/luminous-lit to v0.23.0 and enable max-content menus (beads-run-5ou) ([aef781f](https://github.com/ghchinoy/beads-run/commit/aef781f4de8ca66afa85e040e65f9b220c9998b8))
* **ui,docs:** upgrade luminous-lit to v0.17.3 and update documentation ([ec50753](https://github.com/ghchinoy/beads-run/commit/ec5075312bdf264342a0b3e4f433e78b5a7cbdc4))
* **ui:** add graph, board, and timeline views ([11eba61](https://github.com/ghchinoy/beads-run/commit/11eba61162f0f3d658230952258acc34ddf13e5f))
* **ui:** add per-repo GitHub token management, recent repo cleanup, and AGENTS.md docs ([ce4635e](https://github.com/ghchinoy/beads-run/commit/ce4635efd5b7a3c38c5b2b676c3ca1736ea3fbe5))
* **ui:** add task ID search and assignee filter to Board view (beads-run-viz.9, beads-run-viz.10) ([50ae0d5](https://github.com/ghchinoy/beads-run/commit/50ae0d55cd4f5a091f74b7acb9ff30a9d0c2acfb))
* **ui:** migrate from @ghchinoy/luminous-lit to @ghchinoy/lustrous-lit v0.2.0 ([f2dc12f](https://github.com/ghchinoy/beads-run/commit/f2dc12fe11750a642f89d7e4c9315f1b89dae65a))
* **ui:** migrate from Web Awesome to Luminous design system ([fed4d83](https://github.com/ghchinoy/beads-run/commit/fed4d83d5f98b2d100238c898719ec6e43d69d3f))
* use sl-badge chips for priority and status display ([9493dea](https://github.com/ghchinoy/beads-run/commit/9493dea0181748dc446dde768fc98a3f266d94b1))


### Bug Fixes

* apply webawesome theme classes to html and update css variables ([2901942](https://github.com/ghchinoy/beads-run/commit/29019423457626541b42aada2308c6842cf5496b))
* build and copy UI static files into Docker container ([8d830d0](https://github.com/ghchinoy/beads-run/commit/8d830d0c43b37187046b31afafbb8a7f321d8d51))
* build tree hierarchy client-side and guard tree item selection ([40b58a2](https://github.com/ghchinoy/beads-run/commit/40b58a2e67b38d3d16bf60587dfdf1ec0bfd1b8d))
* change vite.svg to favicon.svg ([195285f](https://github.com/ghchinoy/beads-run/commit/195285fe56bbd524403f8da33a762b3efd2e9275))
* compile bd with CGO enabled for embedded dolt ([0529881](https://github.com/ghchinoy/beads-run/commit/0529881ab5abb8c2e851063bfd0869d8528bde6f))
* copy go.sum in Dockerfile to fix build failures ([1e96a64](https://github.com/ghchinoy/beads-run/commit/1e96a64045593d26d91dc192cd1e77fb19b8efa5))
* remove shoelace CDN autoloader to prevent double registration ([72f26b7](https://github.com/ghchinoy/beads-run/commit/72f26b753ff45b204a1a5744b8e8f9842a4924a8))
* replace card-text icon with file-lines ([6e28309](https://github.com/ghchinoy/beads-run/commit/6e28309c44ecffe15ce90463cd6a2a623953cfff))
* restore wa-change events and ensure UI fetch works correctly ([d9f62e5](https://github.com/ghchinoy/beads-run/commit/d9f62e51d3aec6597afd920d093466de34a6d4cb))
* safely retrieve value attribute from sl-tree-item selection ([b1d3418](https://github.com/ghchinoy/beads-run/commit/b1d341866607cd65bf176ddf9577405d32290990))
* unwrap JSON envelope in handleSelect to correctly render issue details ([7de1f58](https://github.com/ghchinoy/beads-run/commit/7de1f583d4762711fce20a4d3d64fa64a55aaa17))
* update event listeners for wa-select and wa-switch to use standard change events ([3e1bc79](https://github.com/ghchinoy/beads-run/commit/3e1bc79573bf9223eda3abff75cfa3511681315b))
* update icon names to match FontAwesome Free dictionary ([6c6a93a](https://github.com/ghchinoy/beads-run/commit/6c6a93a18fa4b78d7c62299667e4539c571b7107))
* update webawesome CDN autoloader filename ([9b4c111](https://github.com/ghchinoy/beads-run/commit/9b4c1112c40645e06ce94863fd6a55e3669004e1))
* update workspace path checks and add native validation scripts ([9687669](https://github.com/ghchinoy/beads-run/commit/9687669b9ce28b1d8bd6bd13545c38ca251c1e4c))
* use JSON envelope for bd API responses to fix frontend parsing errors ([8388e1a](https://github.com/ghchinoy/beads-run/commit/8388e1a1791d2faeb15cae2cba6bd0ded6b0e7bd))


### Miscellaneous Chores

* release 0.1.0 ([9226988](https://github.com/ghchinoy/beads-run/commit/922698830c3a2ffc5944234906570b7576917df0))
