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
- `src/execute.ts` performs one uncached fetch with manual redirects. Go revalidates and signs
  each hop and owns retries and fallback. Enforce deadlines through body consumption and bound
  decompressed streams. Release readers and timers on every exit. Preserve empty HEAD/304,
  permitted validators, Location and distinct typed errors. Never leak upstream bodies,
  raw exceptions or credentials in failures. Leave parsing and health decisions to callers.

## Adapters and deployment

- Cloudflare uses a module worker, `global_fetch_strictly_public` and no-store Fetch.
  Disallow private bindings. Only `cf.colo` identifies the serving node, without DNS pinning.
- EdgeOne uses a fetch event and IIFE bundle. Preserve `resolveOverride`, native timeout
  and the shared abort deadline. Reject normalized ingress hosts before fetch. Keep the
  original URL and Host for TLS and HTTP identity. Leave node metadata empty. Client
  geography and signed platform claims do not prove placement.
- Use native runtime bindings and encrypted environment values. Keep Node APIs out of bundles,
  private keys in the API and secrets out of artifacts and responses. Validate all deployment
  inputs before provider calls. Log invalid bindings safely and keep public auth failures generic.
- `:test` exercises the Hono boundary and adapters. `:verify` checks, tests and builds both
  bundles locally. Cover rejection before fetch, identity, limits and error classification.
  Protocol changes require Go checks and root verification.
- Deployment needs explicit authorization. Follow `README.md` for platform acceptance and
  report unchecked behavior. Local tests cannot prove provider isolation, placement or native
  timeouts. Do not enable schedules during deployment.
