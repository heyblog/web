# Web application layer

- Own flows, view models, guards, local redirects and editable state. Use API adapters for
  HTTP and integrations for external sources. Keep mutable SSR state request-local.
  Preserve form sequencing, error mappings and URL behavior.
- Keep management UI scope checks, read-only restrictions and mutually exclusive drafts.
  Save roles and permissions separately and replace the complete user baseline after save.
  Preserve server pagination, filters and the distinction between UI guards and API authority.
- Directory URL state and default sorting belong here. Keep query serialization in API,
  collection reads in integrations, and presentation dates, paths, grouping and selection here.
- Preserve native POST fallback and separate field errors from uncertain mutation outcomes.
  Use `apps/web/src/shared/text-length.ts` for byte and Unicode measurements. Keep dirty/busy
  leave guards active for new tabs, downloads and local anchors. Prompt once on actual departure.
- Preserve key issuance and rotation rules, busy/refresh guards and discard confirmation.
  Secrets live only in result memory, survive failed refresh and clear on departure.
  Partial responses must never replace complete history. See `api-keys/api-keys.controller.svelte.ts`.
- Keep submission draft identities, action-specific DTO mapping, step validation, cancellation,
  snapshot selection and requested/drift/correction/conflict views. Scope credentials to the flow.
- Random preview is Web-only without countdown or navigation. Preserve exact classification
  names, normal SSR links, timer cancellation, recovery and concurrent option/selection
  fallbacks. Use public origins, no-store on selection and `/site/go`, no prefetch or indexing,
  and a query-preserving permanent legacy redirect.
- OG generation keeps fonts and rendering server-only with hashing separate. Preserve canonical
  redirects and QR destinations, icon fallback and no-store for redirects, errors and transient
  icon failures. Include icon hash and QR destination in cache identity. Bump the template
  version in `site-og/site-og.metadata.server.ts` for rendering, font or layout changes.
- Verify transitions in the affected model, controller or browser tests under `apps/web/tests/`.
