import { createApp } from './app.ts';
import { edgeAuth } from './auth.ts';

const authFor = edgeAuth();

type Env = { readonly EDGE_JWKS_URL?: unknown };
type RequestMetadata = Request & {
  readonly cf?: { readonly colo?: string; readonly country?: string };
};
// Cloudflare requires a default module-worker export. No private network bindings are used.
export default {
  fetch(request: RequestMetadata, env: Env): Promise<Response> | Response {
    return createApp({
      platform: 'CF',
      auth: authFor(env.EDGE_JWKS_URL),
      node: { colo: request.cf?.colo ?? '' },
      // Native fetch is required for platform egress policy and manual redirect semantics.
      fetch: (target, init) => fetch(target.url, { ...init, cache: 'no-store' }),
    }).fetch(request);
  },
};
