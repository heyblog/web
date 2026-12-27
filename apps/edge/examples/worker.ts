// Bind NORMAL and MONITOR to the site's usual and restricted public handlers.
// REPLAY is a private service binding to the site's shared atomic Redis adapter.
import { createProofVerifier } from '../src/proof.ts';

import { intercept, redis } from './site.ts';

interface Service {
  fetch(request: Request): Promise<Response>;
}
type Env = { NORMAL: Service; MONITOR: Service; REPLAY: Service; PROOF_JWKS_URL: string };
const instances = new WeakMap<Env, ReturnType<typeof intercept>>();
function handler(env: Env) {
  const consume = redis(async (args) => {
    const response = await env.REPLAY.fetch(
      new Request('https://replay.internal/command', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(args),
        signal: AbortSignal.timeout(1000),
      }),
    );
    if (!response.ok) throw new Error('Replay store unavailable');
    return (await response.json()) as unknown;
  }, 'blog');
  return intercept(
    createProofVerifier(env.PROOF_JWKS_URL, consume),
    { origin: 'https://example.test', platform: 'CF', purpose: 'monitor' },
    (req) => env.NORMAL.fetch(req),
    (req) => env.MONITOR.fetch(req),
  );
}

export default {
  fetch(request: Request, env: Env) {
    if (new URL(request.url).pathname !== '/') return env.NORMAL.fetch(request);
    let handle = instances.get(env);
    if (!handle) {
      try {
        handle = handler(env);
      } catch {
        return env.NORMAL.fetch(request);
      }
      instances.set(env, handle);
    }
    return handle(request);
  },
};
