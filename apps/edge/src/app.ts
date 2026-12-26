import { Hono } from 'hono';
import { bodyLimit } from 'hono/body-limit';

import { execute } from './execute.ts';
import {
  canonicalAudience,
  challengeValid,
  randomChallenge,
  requestBinding,
  verifyJWT,
} from './jwt.ts';
import { type Adapter, requestSchema } from './protocol.ts';

function bearer(request: Request): string | null {
  const value = request.headers.get('Authorization');
  if (!value || !value.startsWith('Bearer ') || value.length > 9000) return null;
  const token = value.slice(7);
  return token && !/\s/u.test(token) ? token : null;
}

async function authorization(request: Request, adapter: Adapter, purpose: 'execute' | 'pair') {
  const aud = canonicalAudience(request.url);
  const token = bearer(request);
  if (!aud || !token || !adapter.trustedPublicKeys) return null;
  return verifyJWT(token, adapter.trustedPublicKeys, { aud, platform: adapter.platform, purpose });
}
export function createApp(adapter: Adapter): Hono {
  const app = new Hono();
  app.use('*', async (c, next) => {
    c.header('Cache-Control', 'no-store');
    await next();
  });
  app.post('/v1/pair/challenge', (c) =>
    c.json({ platform: adapter.platform, challenge: randomChallenge() }),
  );
  app.post('/v1/pair/verify', async (c) => {
    const contentLength = c.req.header('Content-Length');
    if (contentLength && contentLength !== '0') return c.json({ error: 'unauthorized' }, 401);
    const claims = await authorization(c.req.raw, adapter, 'pair');
    if (!claims || !challengeValid(claims.binding)) return c.json({ error: 'unauthorized' }, 401);
    return c.json({ platform: adapter.platform, challenge: claims.binding, kid: claims.kid });
  });
  // Go's JSON encoder can expand each configured header byte into six bytes.
  // Allow the validated task headers plus proofs while retaining a hard body cap.
  app.post(
    '/v1/execute',
    async (c, next) => {
      if (!(await authorization(c.req.raw, adapter, 'execute')))
        return c.json({ error: 'unauthorized' }, 401);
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
      const claims = await authorization(c.req.raw, adapter, 'execute');
      if (
        !claims ||
        claims.platform !== parsed.data.platform ||
        claims.binding !== (await requestBinding(parsed.data))
      )
        return c.json({ error: 'unauthorized' }, 401);
      return c.json(await execute(parsed.data, adapter));
    },
  );
  app.onError(
    () =>
      new Response(JSON.stringify({ error: 'platform' }), {
        status: 500,
        headers: { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' },
      }),
  );
  return app;
}
