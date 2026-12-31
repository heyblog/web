# Web

Paths are relative to `apps/web` except repository `skills/`, `packages/` and `scripts/`.

## Ownership and runtime

- Astro owns routes, middleware, SSR, prerendering and island placement. Keep pages thin,
  components presentational and hydration limited to browser interaction. Preserve stable
  server fallbacks, public cache policy per route and `private, no-store` for personal data.
- Read the relevant layer's `AGENTS.md` for changes to that layer or its callers.
  `src/application` owns page flows, guards and view state. It may call `src/api` for HTTP
  and DTOs and `src/integrations` for external sources and build adapters. Neither imports
  application. Reserve `src/shared` for genuinely shared helpers.
- Use `.server.ts` and `.browser.ts` for runtime-specific code. Browser imports must never
  reach private configuration, Node modules or server assets. See `tests/architecture.test.ts`.
- `src/config.server.ts` owns runtime bindings. Validate together before dev, preview and
  standalone startup. Report names and requirements without values. Build and sync run
  without runtime credentials. Preserve the Node adapter's dist-only deployment.
  One Node process serves Auth on 10001 and Web on 10101. Keep listener and Host checks
  before SSR and static files. Use the same routing in dev, preview and production.
  Keep Auth and Web service credentials and host-only session cookies distinct. SSO
  between the two fixed origins uses per-attempt state and a verifier in an HttpOnly
  cookie. Never send the verifier or the return path to the other origin in the grant.
- Preserve client prebundling for icons, inline markup and graph Worker imports. Avoid SSR
  prebundling that splits Astro's dev registry. Keep QR CommonJS interop in development
  and bundle it for production. Check `astro.config.ts` and `tests/dev-server.test.ts`.
- Astro loads the repository's root `contents/` directory. Verify the committed member
  snapshot against `members.ref` offline and validate editor references against the roster.
  Preserve source dates, shared indexing policy and generated crawler files. Sitemaps use
  bounded public reads, complete XML snapshots and no incoming credentials.

## Trust boundaries and sensitive flows

- The Go API owns domain rules and authorization. Web uses HTTP only. Browser clients call
  narrowly allowlisted same-origin routes. Keep the upstream origin and Web token private.
  Preserve request counts, cookies, cancellation, deadlines, redirects and failure mappings.
- Reuse the middleware session on protected pages. Require profile confirmation before
  business actions and preserve the separate one-time username change. Bind email proofs
  to the displayed request and previously linked providers. Email-scoped site proofs
  cannot change addresses or open site editing.
- Accept only supported OAuth providers at `/auth/{provider}/callback`. Complete exchange
  server-side. Login completes on Auth. Forward only Web-prefixed state to the same
  callback path on Web for binding, email changes and claims. Bind popup readiness to origin, source and attempt before navigation.
  Preserve separate startup, authorization and total deadlines, scoped completion across
  opener detachment and explicit redirect recovery. Use safe errors and request IDs.
  Never log callback queries, codes or credentials.
- Keep applicant claims separate from management review and versioned revocation. Public
  links contain only the site ID. Proofs stay in page memory and regenerate only on request.
  Prefill addresses only from server-verified proofs. BlogsClub claims need fresh authorization,
  may resume after binding and never expose a challenge.
- Backup operations require SYS_ADMIN. Stream bounded controls, export and development-only
  direct parts. Upload private COS parts only to the validated origin with page-scoped CSP.
  Reload on transport or origin changes. Never expose signing material or log signed URLs.
  Bind resume to the same file manifest. Follow `src/api/database-backup/database-backup.types.ts`
  for all accepted schemas, including the current export, and their distinct dataset inventories.
  Inspect the staged file synchronously. Show the target inventory and per-administrator conflicts.
  Require an eligible source identity and typed 确认覆盖 before overwrite. Resolve uncertain restores
  by upload ID, never retry automatically. Leaving stops polling without cancelling accepted work.
  Show cleanup separately. Offer task initialization only after success with its own confirmation.
- Deployment health uses a direct connection check. Only an operator-verified off-host backup
  counts as an operational backup. Keep task management (`task.manage`), key administration
  (SYS_ADMIN) and public proof checks distinct. Preserve idempotency keys and revisions,
  and accepted results across refresh failures. Pause polling while hidden and stop frequent
  refresh of terminal run details. Keep HTTP claim checks applicant-only. Never expose
  worker leases or private keys.

## Rendering and data integrity

- Parse announcement markup as escaped inline nodes. Never render source HTML or MDX.
  Preserve drafts, field validation, dismissal and playback state.
- Preserve tracked homepage navigation separately from untracked resource links. Isolate
  openers, disclose only origin and use the canonical public hostname for attribution.
  Deduplicate qualified impressions per document without persistent identity. Use the
  non-counting metadata endpoint for OG images.
- Keep tag IDs and complete display names. Match and deduplicate names case-insensitively
  without merging synonyms. Taxonomy mutations require matching Origin and same-origin
  metadata. Preserve manual merges and classification path management.
- Health and access scope are nullable read-only results. Never write them through content
  or annotation forms. Enforce separate annotation access, one draft across modes and
  per-mode progress. Basic and friend annotation require BLOG status. Restoring archived links
  requires explicit editing and saving; use the API’s current eligible targets and retain the
  original reference for review.
- Keep graph transport separate from layout, query and rendering. Filters must preserve
  complete search/path topology. Retain stable isolate placement, shared zoom and label
  behavior, scroll-first touch handling, canvas state across fullscreen modes and recovery
  after native fullscreen failure. Release Workers and GPU resources. Never persist graph data.

## Design and skills

- Use `skills/aria-design-system` for UI, styling, layout, accessibility and motion. Skip
  it for logic-only, API and content-data work. Use `skills/astro-project` for Astro routes,
  rendering, islands, content and integrations, and `skills/svelte-project` for Svelte
  components, modules, reactivity, context and hydration.
- Use `transitions-dev` to add or select motion and `transitions-polish` to tune it, in
  that order when both apply. Generic styling alone triggers neither. Use
  `animation-vocabulary` for naming effects. Explicit implementation requests authorize
  scoped edits without another skill confirmation. Keep review, reveal and audit requests
  read-only. Do not expand a targeted request into a repository-wide rewrite.
- Aria governs tokens, accessibility and reduced motion. Adapt patterns to existing state
  and Tailwind v4 utilities. Never copy `_root.css`, introduce parallel tokens, use `@apply`
  or add snippet-only selectors. Preserve `prefers-reduced-motion`. Prefer canonical utilities
  and custom-property shorthand. Use `Class` or `Classes` suffixes for reusable class strings.
  ESLint owns class order, Prettier layout. Compose framework tooling over `packages/node/configs`.
- Preserve global native-dialog scroll locking, stable card identity, on-demand mounting
  and animation/resize cleanup. Avoid competing body overflow writes.
- Use `brandkit` and `imagegen-frontend-web` only for explicit branding or design reference
  requests. Use `playwright-cli` or another available browser tool only when requested or
  lower-level checks cannot establish correctness. Never implicitly install dependencies.

## Verification

- Follow the root matrix. `:test` runs Node tests serially because dev tests share Astro
  state. `:check` covers formatting, lint and Astro/TypeScript. `:verify` runs tests,
  checks and build.
- Preserve markup, classes, events, hydration, content, assets and motion during structural
  changes. Check affected rendering, caching, forwarding and browser import boundaries.
  Compare browser states where focused tests cannot establish equivalence.
