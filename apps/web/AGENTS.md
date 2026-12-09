# Web Module Guidance

All file references are repository-root-relative. This file refines `AGENTS.md` for `apps/web`.

## Sources and Ownership

- Dependencies and compiler configuration: `apps/web/package.json`, `apps/web/svelte.config.ts`,
  `apps/web/astro.config.ts`, and `apps/web/tsconfig.json`.
- Commands: `apps/web/mise.toml`; release version: root `mise.toml#vars.project_version`.
- Site metadata: `apps/web/src/site.config.ts`; content schemas: `apps/web/src/content.config.ts`.
- SEO policy is shared in `src/shared/indexing.ts`; runtime sitemap composition/cache belongs to
  `src/application/seo`, API sitemap DTOs/reads to `src/api/sitemap`, and Astro content reads remain
  in integrations. Sitemap uses only public data, 60-second snapshots, bounded cursor reads and
  complete XML responses; no incoming credentials enter its cache. `robots.txt` and `llms.txt`
  are build outputs from `src/shared/crawlers.ts`. Content update times are optional source dates;
  never substitute build/file timestamps or edit the generated content snapshot.
- Announcement transport is owned by `src/api/announcements`; editor state, inline-markup
  projection, draft field validation, banner dismissal and carousel playback by `src/application/announcements`. `marked` parses only
  inline source into escaped Svelte nodes; never render announcement source as raw HTML or MDX.
  `scripts/sync-web-content.mjs` owns the generated `apps/web/contents` snapshot. Offline checks
  consume that snapshot rather than refresh it.
- Own routing, rendering, browser state, presentation, and the same-origin HTTP boundary. Domain
  rules, authoritative authorization, database schemas, and connection pools belong to `apps/api`.
  Communicate with that application only over HTTP, using DTOs rather than persistence models.
- Runtime environment reads belong to `apps/web/src/config.server.ts`, including private upstream
  origin, shared Web token, and optional GitHub token. Dev, preview and the standalone entry
  validate these together before listening. Report variable names and requirements without their
  values. Build and sync run without runtime credentials. Browser code must not import this module.
- Build provenance belongs to `apps/web/src/integrations/build/build-metadata.ts` and
  `apps/web/Dockerfile`. Build-time inputs are not runtime environment configuration. Preserve
  repository-root discovery and the dist-only Node standalone deployment.
- Production runs the adapter's standard `node dist/server/entry.mjs` entry. Production backup file
  bytes upload directly to COS; API development mode also supports same-origin 4 MiB part uploads.
  Web streams those bounded parts, JSON controls and exports without buffering whole files.
- Development loads `qrcode` through Node's CommonJS interop; production keeps it bundled for
  dist-only deployment. Do not enable SSR dependency prebundling: Vite version queries can split
  Astro's development environment registry. `apps/web/tests/dev-server.test.ts` covers fresh dev
  rendering of prerendered/SSR headers and decodable QR images.

## Directory Boundaries

| Directory | Responsibility |
| --- | --- |
| `apps/web/src/pages` | Astro routes, route-specific HTTP policy, and thin composition |
| `apps/web/src/layouts`, `apps/web/src/components` | Page shells and presentation components |
| `apps/web/src/api` | HTTP transport, protocol parsing, request serialization, and API DTOs |
| `apps/web/src/application` | Page flows, form/state transitions, display projections, and Web guards |
| `apps/web/src/integrations` | External GitHub access, Astro content reads, and build integration |
| `apps/web/src/shared` | Genuinely cross-feature helpers, not a second API or integration layer |
| `apps/web/src/styles` | Theme registration and global element defaults |

Application may call API and integrations; neither layer imports application. These are ownership
partitions within Web, not independent workspace modules. Only these three layers have local
guidance: `apps/web/src/api/AGENTS.md`, `apps/web/src/application/AGENTS.md`, and
`apps/web/src/integrations/AGENTS.md`. Read the relevant layer guidance when editing or changing
its callers; feature directories use source contracts and focused tests rather than more AGENTS
files. Use `.server.ts` and `.browser.ts` for runtime-specific modules; shared
modules must not implicitly depend on either runtime. Browser imports must not reach Node modules,
private configuration, or server assets. `apps/web/tests/architecture.test.ts` checks the TypeScript
layer and browser-module boundaries.

## Rendering and Same-Origin Safety

- Browser/API endpoints live under `/api/web/{public,auth,submissions,account,management}`;
  HTML page URLs remain separate. Browser OAuth callbacks share `/auth/{provider}/callback`,
  served by one dynamic page that accepts only GitHub and BlogsClub. The page forwards to the
  private API's `/api/web/auth/{provider}/callback` endpoints; no legacy callback aliases remain.
  `application/auth` owns the common popup lifecycle; `api/auth` validates provider results.
  Popups open `/auth/popup` and wait for its same-origin, source- and attempt-bound ready message
  before provider navigation. Startup readiness and authorization requests each have a ten-second
  deadline; the complete attempt has a ten-minute deadline. Keep explicit redirect recovery and
  scoped completion channels across COOP detachment. Unexpected popup failures use safe UI codes.
  Auth forwarding preserves request IDs; OAuth diagnostics contain only provider, phase, status
  and timing, never query strings or credentials.
  Popups receive only completed results after server-side exchange. Explicit redirect links recover
  blocked popups. Session DTOs expose `oauth_providers` rather than provider-specific flags.
  Each adapter retains its business-specific method/path allowlist; no unrestricted proxy.

- Database backup transport lives in `src/api/database-backup`; file selection, confirmation and
  safe messages in `src/application/database-backup`. `/management/database-backup` is SYS_ADMIN-only.
  Purpose-built native HTTP(S) forwarding streams exports and bounded JSON controls, preserving
  Cookie/Web-token authorization, same-origin metadata, private no-store, cancellation and refresh
  cookies. Browser files upload in 4 MiB parts to an API-owned private COS session, or through the
  same-origin binary PUT part route when the API selects development-only direct transport;
  SHA-256 manifests bind refresh/resume to the same file. Only the backup page adds the exact
  validated COS origin to its CSP via Astro's runtime CSP API in COS mode. A transport or origin
  change requires page reload before uploading. No COS configuration or signing
  secret belongs to Web. Preparation, inspection and restoration reuse the API's staged file.
  Backup protocol version 1 accepts main schemas 3–9 and exports schema 10.
  Preserve version-specific dataset inventories when decoding inspection and restore results.
  Inspection stays synchronous. Restore remains an API-owned task; never retry automatically.
  Resolve uncertain acceptance through a task associated with the same upload ID. Navigation
  stops polling without cancelling accepted work. Cleanup status remains independent of restore
  outcome; retain safe diagnostics and do not expose COS signed URLs in messages or logs.
- `src/api/deployment-status` owns the private deployment-status DTO and parsing boundary. The
  management PostgreSQL card reports direct connection health and the optional operator-verified
  off-host backup timestamp; it must not infer health from migration access or present an
  application export as a verified operational backup.

- Site homepage navigation uses `application/site-outbound` and `/site/out/{shortId}`; external
  resources and management snapshots use the same link attributes without click tracking. Links
  isolate the opener, disclose only the origin and add the canonical public hostname as UTM source,
  including development. `api/site-metrics` owns bounded same-origin impression POSTs and private
  outbound resolution. PublicLayout observes qualified displays with document-local deduplication;
  no persistent browser identity is used. Random manual navigation stops the automatic timer.

- Tags have one name, unique after trimming and case folding, with no semantic synonym merging.
  Selections carry tag IDs and names; directory level1/level2/tertiary/warning URL values are
  complete names (up to 120 characters), matched and deduplicated case-insensitively.
  Tag management retains manual merge and classification path management through the authenticated
  taxonomy boundary. Mutations require matching Origin and same-origin fetch metadata.
  User-facing failures map stable codes through application/taxonomy, never raw diagnostics.

- Astro owns filesystem routing, SSR, prerendering, middleware, and island placement. Keep server
  output and the Node standalone adapter coherent with build and deployment tasks.
- Preserve explicit client prebundling of Tabler icons, `marked`, and graph Worker imports
  (`d3-force-3d`, `graphology`, `graphology-shortest-path/unweighted.js`). Worker imports are not
  covered by the initial page scan; late optimization can invalidate Astro's dev toolbar module.
  `apps/web/tests/dev-server.test.ts` verifies runtime scripts after those imports load.
- Svelte may render without hydration. Add a client directive only when browser state or
  interaction needs it; preserve SSR-only composition and stable island fallbacks.
- Decide SSR, prerendering, and caching per route. Personalized server islands retain
  `private, no-store`; preserve existing public-read cache policy rather than applying one policy
  to every route.
- Browser backend calls enter through purpose-built same-origin routes. Do not expose the internal
  API origin or secrets through `PUBLIC_*` values or add an unrestricted proxy.
- Friend-link graphs use `/api/web/public/site-graph` and `/api/web/public/site-graph/{identifier}`. Graph DTOs belong to
  `src/api/sites`; selection, layout Worker, pathfinding, and renderer lifecycle belong to
  `src/application/site-graph`. Three.js renders the global graph; d3-force-3d and graphology
  run layout and shortest paths in the Worker. Details lazy-load the one-hop SVG graph.
  Dispose Workers and GPU resources when leaving; graph data must not enter persistent storage.
  Graph query and layout Workers are independent. Global visibility filters leave the complete
  search/path topology intact; isolates use a separate stable layout. The fullscreen workspace
  preserves its canvas and view state across separate webpage and native fullscreen modes. Native
  fullscreen failures keep the current mode and offer webpage fullscreen. SVG and WebGL share
  pointer gestures, anchored zoom and CSS-pixel pan. Relative zoom ranges from 0.25 to 1024. Both renderers share
  viewport-aware name/domain labels, density hysteresis, and collision placement. Inline
  touch interaction defaults to page scrolling and has an explicit graph-operation mode.
- Authentication transport lives in `apps/web/src/api/auth`; session checks, safe local `next`
  paths, and page redirects live in `apps/web/src/application/auth`. Web guards improve experience;
  the Go API remains the authorization authority.
- `/dashboard` owns the user workbench, with separate sites, claims, submissions, profile, and security
  routes. `apps/web/src/api/site-management` owns account/claim DTOs and the bounded, authenticated
  route whitelist for `/api/web/account` and `/api/web/management`; never widen it to arbitrary paths.
- BlogsClub quick claims require an explicit fresh authorization, bind the current account if needed,
  and resume the pending claim. They expose no challenge or proof regeneration.
- Site claims use authenticated context and detail reads, explicit proof regeneration and bounded
  verification checks. Keep proof values only in the current page; refreshing can resume checking or
  explicitly regenerate. Dashboard owns applicant flows; management owns manual review and versioned
  ownership revocation. The public profile claim link contains only the site identifier. Verified
  address proofs are read server-side before prefilling only the account editor's homepage address.
- Site access scope and health are read-only monitoring conclusions and may be null.
  Public cards use CN/GL/ALL and OK/WARN/DOWN; profile pages show the last monitoring time.
  Public, account, and review submission drafts never write monitoring conclusions.
- `src/api/task-center` owns parsed schedule, request configuration, paginated run/history,
  worker, statistics, proof and key DTOs and narrow
  same-origin proxies. `src/application/task-center` owns form state and safe messages;
  `components/management/task-center` owns presentation. `/management/tasks` requires
  `task.manage`; `/management/request-signing` requires SYS_ADMIN. `/request-signing` is the
  public proof checker and public-key listing. Never retry task or key mutations automatically,
  expose worker lease credentials, or include private signing/encryption keys in Web responses.
  Mutations carry idempotency keys; editing carries revision. Preserve accepted operations when
  subsequent reads fail. Active views poll every three seconds, hidden views pause, and
  terminal run details stop frequent refresh. HTTP claim checks use the applicant-only task route.
- Preserve accepted HTTP methods, URLs, statuses, Cookie/Set-Cookie handling, cancellation,
  timeouts, redirects, request counts, and failure mappings. Consult the API layer rules and
  route's focused tests before changing forwarding behavior.

## Styling and Skill Routing

- Use existing Tailwind CSS v4 utilities and Aria tokens. Do not use `@apply` or add semantic
  component selectors solely to reference a third-party snippet. Prefer canonical utilities and
  custom-property shorthand; use arbitrary values only when needed.
- Native modal dialogs share the global `html:has(dialog:modal)` scroll lock. Do not mix this
  with component-owned body overflow writes. Directory results retain cards by site identity;
  expanded card dialogs mount on demand and cancel animation/resize work on destruction.
- Reusable class strings use a `Class` or `Classes` suffix. ESLint owns Tailwind correctness and
  class order; Prettier owns layout. Web composes Astro/Svelte tooling and Stylelint over the
  framework-neutral `packages/node/configs` exports.
- UI, styling, layout, accessibility, and motion work must use `aria-design-system` from
  `skills/aria-design-system`. Logic-only, API, and pure content-data changes do not activate it.
- Use `astro-project` from `skills/astro-project` for Astro routing, SSR, prerendering, islands,
  content, and integration work. Use `svelte-project` from `skills/svelte-project` for Svelte
  components/modules, runes, reactivity, context, or hydration behavior.
- `transitions-dev` activates on explicit invocation or clear requests to add/select animation.
  `transitions-polish` activates on explicit invocation or clear tuning of existing animation.
  Significant animation intent includes motion, transition, entrance/exit, expansion/collapse,
  easing, spring, stagger, loader animation, animation performance, or reduced-motion behavior.
  Use dev then polish when both creation and tuning are requested. Generic UI polish, CSS edits,
  or hover styling alone do not activate either.
- Every animation task also loads Aria. Aria has final priority for tokens, accessibility, visual
  rules, and reduced motion. Transition skills supply patterns only: do not copy `_root.css`,
  create parallel global tokens, or introduce snippet-only selectors. Map patterns to existing
  state, Aria tokens, and Tailwind; preserve or add `prefers-reduced-motion` handling.
- Use `brandkit` or `imagegen-frontend-web` only on explicit requests for branding or design
  reference images. Use `playwright-cli` only for requested browser automation or when lower-level
  verification cannot establish correctness. Do not implicitly install tools or MCP dependencies.

## Validation

Run from the repository root using `apps/web/mise.toml`:

- `mise run //apps/web:test`: focused Node tests for transport and critical browser/server logic.
  Test files run serially because development-server tests share Astro's root `.astro` directory.
- `mise run //apps/web:check`: formatting, ESLint/Stylelint, and Astro/TypeScript checks.
- `mise run //apps/web:verify`: tests, checks, and build.
- `mise run //apps/web:dev` or `mise run //apps/web:preview`: task-managed development or build
  preview when needed.
- `mise run //apps/web:prepare`: explicit generated-content refresh, not part of offline validation.

Use existing test tooling. For structure-only changes preserve templates, classes, events,
hydration directives, text, assets, and motion; compare affected browser states when tests alone
cannot prove equivalence. Check the route's rendering/cache choice, same-origin forwarding,
browser import graph, and relevant feature tests before completion.

OG image generation reads `/api/web/public/sites/id/{identifier}/metadata` so image requests do not increment public display metrics.

Protected dashboard, management and annotation pages reuse the session resolved by middleware.
`/annotation` owns the annotation list, editor and history, with independent workspace access
through `site_annotation.manage` for administrators or the system administrator role. The editor
keeps one draft across quick, friends, and basic modes and displays the latest monitoring access
scope as read-only. The overview, directory, and random picker use per-mode progress. Non-blog
reference data is read-only; adding an archived outgoing link requires an explicit draft edit
and save.
OAuth accounts with pending confirmation enter `/complete-profile` before business operations.
Confirmation and subsequent one-time username changes use the dedicated `api/account-profile`
boundary; display names remain editable. Management user lists use server pagination and
per-account details.

Email changes start in `/dashboard/profile` and use the private, same-origin account profile API.
Proof mutations bind to the displayed request ID and OAuth accepts proof from a previously bound
provider. The operation reuses claim methods for each site required by the API. Those claims carry
the email change ID and cannot supply a site's new address or open the site editor.
