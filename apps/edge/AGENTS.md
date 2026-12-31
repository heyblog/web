# Edge executor

Paths are relative to `apps/edge` except repository `packages/`.

## Request boundaries

- `src/app.ts` authenticates `POST /v1/execute` before input processing. Keep no-store,
  bounded JSON and pre-fetch 413 rejection. The envelope must accommodate Go JSON escaping,
  proof and UA overhead and RSS validators independently of the response limit.
- Parse through `src/protocol.ts`. Coordinate changes with `packages/go/edgerequest`.
  Preserve GET/HEAD only, platform matching, deadlines, byte caps, base64 bodies, selected
  headers and node metadata. Keep executor failures separate from target HTTP status.
- The service bearer authenticates callers. The proof attests authorization for the target.
  Construct outbound headers only from validated data. Never forward inbound credentials
  or cookies. Preserve reserved header exclusions and only the allowed proof exception.
- Keep `latin1` headers byte-preserving in both directions, including opaque ETags.
  Direct text input defaults to UTF-8. Avoid double encoding or raw UTF-16 Fetch headers.
- In `src/target.ts` validate protocol, public destinations and ports. Preserve serialized URL
  equality with the signed request through Fetch normalization. Coordinate any normalization
  with Go before signing. DNS checks alone cannot guarantee provider egress isolation.
- `src/execute.ts` performs one uncached fetch with manual redirects. Edge resolves and checks public
  addresses, follows redirects manually and requests fresh API authorization per hop.
  Callers own retries and fallback. Enforce deadlines through body consumption and bound
  decompressed streams. Release readers and timers on every exit. Preserve empty HEAD/304,
  permitted validators, Location and distinct typed errors. Never leak upstream bodies,
  raw exceptions or credentials in failures. Leave parsing and health decisions to callers.

## Local development

- Keep the loopback HTTPS gateway, independent executor caches and demo fixtures in
  `dev/` outside cloud bundles. Route proof JWKS to 127.0.0.1:10201 and Edge
  requests to 127.0.0.1:10206 through the local HTTPS gateway (default port 8443). Limit routes to JWKS, challenge, consumption and redirect authorization.
  Mock mode must not dial targets. Live mode pins each authorized public IP and retains
  the original Host and TLS identity. Test outbound behavior with isolated listeners.

## Adapters and deployment

- Pin `EDGE_JWKS_URL` to the Edge JWKS path. Keep each adapter's cache local to its
  runtime instance. Support six keys and coalesce misses. Pairing requires a live refresh. Site verifiers use the separate
  proof JWKS path. Never select key sources from request or token fields.
- Obtain pairing challenges and consume authenticated tokens only on the configured
  API origin. Require a successful shared replay check after binding validation and
  before pairing or dispatch. Never retry uncertain consumption. Distinguish invalid tokens,
  rate limits and unavailable services. Include authorization in the execution deadline.
- Cloudflare uses a module worker, `global_fetch_strictly_public` and no-store Fetch.
  Disallow private bindings. Only `cf.colo` identifies the serving node, without DNS pinning.
- EdgeOne Makers uses an ESM `onRequest` handler in `edge-functions/v1/[[default]].js`
  and reads `context.env`. Preserve `resolveOverride`, native timeout
  and the shared abort deadline. Reject normalized ingress hosts before fetch. Keep the
  original URL and Host for TLS and HTTP identity. Leave node metadata empty. Client
  geography and signed platform claims do not prove placement.
- Use `src/edge-keys.ts` for P-256 checks in both executors, local development, preflight
  and diagnostics. Keep site Proof verification on Web Crypto. Preserve Go's
  compact ES256 signatures and fail closed without retrying a second verifier.
- Use a Cloudflare secret and a Makers Production variable for the public Edge JWKS URL.
  Fetch authentication endpoints with manual redirects and reject redirects without following.
  Keep deployment credentials local. Keep Node APIs out of bundles,
  private keys in the API and secrets out of artifacts and responses. Validate all deployment
  inputs before provider calls. Log invalid bindings safely and keep public auth failures generic.
- `:test` exercises the Hono boundary and adapters. `:verify` checks, tests and builds both
  bundles locally. Cover rejection before fetch, identity, limits and error classification.
  Keep site examples under `examples/` separate from both provider bundles. Exercise
  the shared Proof vectors in the Go and TypeScript suites. Protocol changes require
  Go checks and root verification.
- Keep deployment inputs in the root `.env.edge` or the deployment process. `:deploy:check:cf`
  and `:deploy:check:eo` must run the same preflight as deployment, with only an anonymous
  Edge JWKS GET over the network. Limit retries to transient failures of that GET.
  Never retry provider writes or token consumption. Keep `:verify` offline and test
  provider requests with stubs.
- Use the Makers SDK with a China API token for mainland Upload projects. Create only
  when no project ID is supplied. Verify existing projects by ID, name, provider and area.
  Upload only the built function and a static index. Preserve unrelated variables and require Production success.
  Keep `:deploy:smoke` separate from preflight and never print a challenge or signed URL.
  Run diagnostics on both platforms only on explicit smoke challenges. Keep test vectors and fresh JWKS
  checks isolated from authorization and its cache. Check DNS via the same resolver on the fixed
  example.com host during smoke only. Never accept a caller-provided diagnostic host. Report only known statuses and counts.
- Deployment needs explicit authorization. Follow `README.md` for platform acceptance and
  report unchecked behavior. Local tests cannot prove provider isolation, placement or native
  timeouts. Do not enable schedules during deployment.
