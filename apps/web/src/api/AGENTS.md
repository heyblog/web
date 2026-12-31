# Web API layer

- Own transport, serialization, validation and DTOs. Accept mapped inputs only. Keep drafts,
  UI state, labels, presentation dates, canonical paths and integrations out of this layer.
  Share site-card DTOs under `sites/` and keep homepage additions under `home/`.
- Use `transport/client.server.ts` for typed server reads. Keep `transport/endpoint.server.ts`
  GET-only with per-route policy, audience/CORS checks, deadlines, cancellation, request IDs,
  explicit response headers and cache controls. Only the global graph uses
  `transport/encoded.server.ts` for cancellable streaming. Preserve bytes, Content-Encoding and Vary.
- For Web-only GETs enforce Fetch Metadata. When entirely absent, require JSON Accept,
  same-origin Referer and no conflicting Origin. Reject navigation, cross-origin requests
  and missing evidence. Forward a single validated trusted X-Real-IP in both address headers.
  Never extend browser-supplied forwarding chains.
- Auth forwarding selects the service credential by browser audience and the upstream
  origin by route. Preserve Cookie, Set-Cookie and manual redirects. Map Auth session
  and OAuth cookies to a separate browser namespace, including refresh and deletion. Callers validate
  local destinations. Never relay arbitrary Location or transport headers. Browser adapters
  preserve methods, query order, body, signal, timeout, error codes and request counts.
  Never automatically retry mutations.
- Managed-user adapters preserve pagination, details and `updated_at` revisions. Keep bounded
  JSON lifecycle proxies separate from form-encoded authorization POSTs negotiating JSON.
  Save roles and permissions with distinct upstream PATCH requests.
- Validate key-management payloads before forwarding. Reject malformed success responses.
  Preserve partial history semantics and no-store. Never cache, persist or log presented keys.
- Keep anonymous submission GET/POST forwarding bounded and same-origin. Preserve query,
  Web token, trusted address, status, body, cancellation and no-store. Use authenticated
  forwarding for review. Restrict lookup credentials to their intended flow.
- Fetch icons only from the authenticated cache endpoint without browser credentials.
  Validate bounded PNGs and profile hash against ETag. Distinguish missing from unavailable.
- Check affected transport and feature tests under `apps/web/tests/`, especially
  `endpoint.server.test.ts`, `client-ip.server.test.ts` and `auth.server.test.ts`.
