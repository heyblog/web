import { Hono } from 'hono';
import { bodyLimit } from 'hono/body-limit';

import { executeChain } from './chain.ts';
import { Deadline } from './deadline.ts';
import { resolveTarget } from './dns.ts';
import { canonicalAudience, KeysUnavailable, requestBinding, verifyJWT } from './jwt.ts';
import { type Adapter, requestSchema } from './protocol.ts';

function bearer(request: Request): string | null {
  const value = request.headers.get('Authorization');
  if (!value || !value.startsWith('Bearer ') || value.length > 9000) return null;
  const token = value.slice(7);
  return token && !/\s/u.test(token) ? token : null;
}

async function authorization(request: Request, adapter: Adapter, purpose: 'execute' | 'pair') {
  const started = Date.now();
  const aud = canonicalAudience(request.url);
  const token = bearer(request);
  const auth = adapter.auth;
  if (!aud || !token) return null;
  if (!auth) throw new KeysUnavailable();
  const claims = await verifyJWT(token, auth.lookup, {
    aud,
    platform: adapter.platform,
    purpose,
    signal: request.signal,
  });
  if (!claims) return null;
  const consume = async (setContinuation?: (key: string) => void, signal = request.signal) => {
    if (claims.exp <= Date.now() / 1000) return 401;
    const status = await auth.consume(token, signal, setContinuation);
    return status === 204 && claims.exp <= Date.now() / 1000 ? 401 : status;
  };
  return { ...claims, started, consume };
}
function rejection(status: 401 | 429 | 503) {
  return new Response(
    JSON.stringify({
      error: status === 401 ? 'unauthorized' : status === 429 ? 'rate_limited' : 'unavailable',
    }),
    {
      status,
      headers: {
        'Content-Type': 'application/json',
        'Cache-Control': 'no-store',
        ...(status === 503 && { 'X-HeyBlog-Execution': 'preflight' }),
      },
    },
  );
}
type Auth = { Variables: { claims: NonNullable<Awaited<ReturnType<typeof authorization>>> } };
export function createApp(adapter: Adapter) {
  const app = new Hono<Auth>();
  app.use('*', async (c, next) => {
    c.header('Cache-Control', 'no-store');
    await next();
  });
  app.post('/v1/pair/challenge', async (c) => {
    const aud = canonicalAudience(c.req.url);
    const challenge =
      aud && (await adapter.auth?.challenge(adapter.platform, aud, c.req.raw.signal));
    if (!challenge) return c.json({ error: 'unavailable' }, 503);
    if (adapter.auth && c.req.header('X-HeyBlog-Smoke') === '1') {
      const [keys, resolution] = await Promise.all([
        adapter.auth.diagnose(),
        (adapter.resolve ?? resolveTarget)('example.com', adapter.platform, c.req.raw.signal),
      ]);
      const dns = 'ip' in resolution ? 'ok' : (resolution.dnsStage ?? resolution.error);
      return c.json({ platform: adapter.platform, challenge, diagnostics: { ...keys, dns } });
    }
    return c.json({ platform: adapter.platform, challenge });
  });
  app.post('/v1/pair/verify', async (c) => {
    const contentLength = c.req.header('Content-Length');
    if (contentLength && contentLength !== '0') return c.json({ error: 'unauthorized' }, 401);
    const claims = await authorization(c.req.raw, adapter, 'pair');
    if (!claims) return rejection(401);
    const status = await claims.consume();
    if (status !== 204) return rejection(status);
    return c.json({
      platform: adapter.platform,
      challenge: claims.binding,
      kid: claims.kid,
      jwks: claims.jwks,
    });
  });
  // Go's JSON encoder can expand each configured header byte into six bytes.
  // Allow the validated task headers plus proofs while retaining a hard body cap.
  app.post(
    '/v1/execute',
    async (c, next) => {
      const claims = await authorization(c.req.raw, adapter, 'execute');
      if (!claims) return c.json({ error: 'unauthorized' }, 401);
      c.set('claims', claims);
      await next();
    },
    bodyLimit({
      maxSize: 256 * 1024,
      onError: (c) => c.json({ error: 'request_too_large' }, 413),
    }),
    async (c) => {
      let input: unknown;
      try {
        input = await c.req.json<unknown>();
      } catch (error) {
        if (error instanceof SyntaxError) return c.json({ error: 'invalid_request' }, 400);
        throw error;
      }
      const parsed = requestSchema.safeParse(input);
      if (!parsed.success) return c.json({ error: 'invalid_request' }, 400);
      const claims = c.get('claims');
      if (
        claims.platform !== parsed.data.platform ||
        claims.binding !== (await requestBinding(parsed.data))
      )
        return c.json({ error: 'unauthorized' }, 401);
      let continuation = '';
      const remaining = parsed.data.timeoutMs - Math.max(0, Date.now() - claims.started);
      if (remaining <= 0) return rejection(503);
      const budget = new Deadline();
      const status = await budget
        .run(remaining, c.req.raw.signal, () =>
          claims.consume((key) => {
            continuation = key;
          }, budget.signal ?? c.req.raw.signal),
        )
        .catch(() => 503 as const);
      if (status !== 204) return rejection(status);
      const authMs = Math.max(0, Date.now() - claims.started);
      parsed.data.timeoutMs -= authMs;
      if (parsed.data.timeoutMs <= 0 || c.req.raw.signal?.aborted) return rejection(503);
      return c.json(
        await executeChain(
          parsed.data,
          adapter,
          claims.aud,
          continuation,
          c.req.raw.signal,
          authMs,
        ),
      );
    },
  );
  app.onError((error) =>
    error instanceof KeysUnavailable
      ? rejection(503)
      : new Response(JSON.stringify({ error: 'platform' }), {
          status: 500,
          headers: { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' },
        }),
  );
  return app;
}
