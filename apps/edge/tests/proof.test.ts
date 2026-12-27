import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

import { intercept, memory, redis } from '../examples/site.ts';
import worker from '../examples/worker.ts';
import { createProofVerifier, type ProofRequest } from '../src/proof.ts';

import { proofURL, setup } from './fixtures.ts';

const expected: ProofRequest = {
  method: 'GET',
  purpose: 'monitor',
  platform: 'CF',
  url: 'https://EXAMPLE.com:443/?a=b+c&x=%2F',
  nonce: 'challenge',
};

test('proofs must match the observed request, challenge and single-use ID', async (t) => {
  const { key, sign } = await setup();
  const now = Math.floor(Date.now() / 1000);
  const claims = {
    ...expected,
    url: 'https://example.com/?a=b+c&x=%2F',
    iat: now,
    exp: now + 60,
    jti: crypto.randomUUID(),
  };
  const token = await sign(claims, { typ: 'JWT' });
  const used = new Set<string>();
  t.mock.method(globalThis, 'fetch', async (url: string) => {
    assert.equal(url, proofURL);
    return Response.json({ keys: [key] });
  });
  const verify = createProofVerifier(proofURL, async (id, exp, nonce) => {
    assert.equal(exp, claims.exp);
    assert.equal(nonce, claims.nonce);
    if (used.has(id)) return false;
    used.add(id);
    return true;
  });
  for (const changes of [
    { method: 'HEAD' },
    { platform: 'EO' },
    { purpose: 'rss' },
    { url: 'https://example.com/' },
    { url: expected.url.replace('/?', '/%2e/?') },
    { nonce: 'wrong' },
  ] as const) {
    assert.deepEqual(await verify(token, { ...expected, ...changes }), {
      ok: false,
      error: 'mismatch',
    });
  }
  assert.deepEqual(await verify(token, expected), { ok: true, claims });
  assert.deepEqual(await verify(token, expected), { ok: false, error: 'replay' });
  assert.deepEqual(await verify(await sign(claims), expected), { ok: false, error: 'invalid' });
  assert.deepEqual(
    await verify(await sign({ ...claims, iat: now - 60, exp: now }, { typ: 'JWT' }), expected),
    { ok: false, error: 'expired' },
  );
  assert.deepEqual(
    await verify(await sign(claims, { typ: 'JWT', kid: crypto.randomUUID() }), expected),
    { ok: false, error: 'unknown_kid' },
  );
  const other = await setup();
  assert.deepEqual(await verify(await other.sign(claims, { typ: 'JWT', kid: key.kid }), expected), {
    ok: false,
    error: 'invalid',
  });
  const duringRotation = createProofVerifier(proofURL);
  t.mock.method(globalThis, 'fetch', async () => Response.json({ keys: [other.key, key] }));
  assert.deepEqual(await duringRotation(token, expected), { ok: true, claims });
});

test('Go and TypeScript accept the same site proof fixtures', async (t) => {
  const data = JSON.parse(
    readFileSync(
      new URL('../../../packages/go/edgerequest/proof/testdata/site.json', import.meta.url),
      'utf8',
    ),
  ) as {
    key: unknown;
    token: string[];
    now: number;
    cases: { name: string; after: number; want: string; request: ProofRequest }[];
  };
  t.mock.timers.enable({ apis: ['Date'], now: data.now * 1000 });
  let revoked = false;
  t.mock.method(globalThis, 'fetch', async () =>
    Response.json({ keys: revoked ? [] : [data.key] }),
  );
  const token = data.token.join('.');
  for (const c of data.cases) {
    t.mock.timers.setTime((data.now + c.after) * 1000);
    revoked = c.name === 'revoked';
    const verify = createProofVerifier(proofURL, async () => {
      if (c.name === 'offline') throw new Error('offline');
      return c.name !== 'replay';
    });
    const result = await verify(token, c.request);
    assert.equal(result.ok ? 'ok' : result.error, c.want, c.name);
  }
});

test('independent interceptors share atomic IDs and restore site policy on failure', async (t) => {
  const { key, sign } = await setup();
  const now = Math.floor(Date.now() / 1000);
  const claims = {
    ...expected,
    url: 'https://example.com/',
    jti: crypto.randomUUID(),
    iat: now,
    exp: now + 60,
  };
  const token = await sign(claims, { typ: 'JWT' });
  t.mock.method(globalThis, 'fetch', async () => Response.json({ keys: [key] }));
  const seen = new Set<string>();
  let offline = false;
  function instance() {
    const consume = redis(async (args) => {
      if (offline) throw new Error('offline');
      const id = 'heyblog:proof:{site}:' + claims.jti;
      assert.deepEqual(args, ['SET', id, '1', 'NX', 'EXAT', String(claims.exp)]);
      if (seen.has(id)) return null;
      seen.add(id);
      return 'OK';
    }, 'site');
    return intercept(
      createProofVerifier(proofURL, consume),
      { origin: 'https://example.com', platform: 'CF', purpose: 'monitor' },
      async () => new Response('ordinary'),
      async () => new Response('special'),
    );
  }
  const a = instance(),
    b = instance();
  const request = new Request(claims.url, { headers: { 'X-HeyBlog-Proof': token } });
  assert.equal(await (await a(new Request(claims.url))).text(), 'ordinary');
  assert.equal(
    await (await a(new Request(claims.url + 'other', { headers: request.headers }))).text(),
    'ordinary',
  );
  assert.equal(seen.size, 0);
  const results = await Promise.all([a(request), b(request)]);
  assert.deepEqual((await Promise.all(results.map(async (r) => r.text()))).sort(), [
    'ordinary',
    'special',
  ]);
  offline = true;
  assert.equal(await (await a(request)).text(), 'ordinary');
});

test('process memory fails closed at capacity, then expires old records', async (t) => {
  t.mock.timers.enable({ apis: ['Date'], now: 1000 });
  const consume = memory(1);
  assert.equal(await consume('first', 2), true);
  assert.equal(await consume('first', 2), false);
  await assert.rejects(consume('next', 3));
  t.mock.timers.tick(1000);
  assert.equal(await consume('next', 3), true);
});

test('Worker uses the shared replay service only after verifying the proof', async (t) => {
  const { key, sign } = await setup();
  t.mock.method(globalThis, 'fetch', async () => Response.json({ keys: [key] }));
  const now = Math.floor(Date.now() / 1000);
  const url = 'https://example.test/';
  const jti = crypto.randomUUID();
  const token = await sign(
    { purpose: 'monitor', method: 'GET', platform: 'CF', url, iat: now, exp: now + 60, jti },
    { typ: 'JWT' },
  );
  const request = new Request(url, { headers: { 'X-HeyBlog-Proof': token } });
  let calls = 0;
  const env = {
    PROOF_JWKS_URL: proofURL,
    NORMAL: { fetch: async () => new Response('ordinary') },
    MONITOR: { fetch: async () => new Response('monitor') },
    REPLAY: {
      fetch: async (req: Request) => {
        calls++;
        assert.deepEqual(await req.json(), [
          'SET',
          'heyblog:proof:{blog}:' + jti,
          '1',
          'NX',
          'EXAT',
          String(now + 60),
        ]);
        return calls === 1 ? Response.json('OK') : new Response(null, { status: 503 });
      },
    },
  };
  assert.equal(await (await worker.fetch(new Request(url), env)).text(), 'ordinary');
  assert.equal(calls, 0);
  assert.equal(await (await worker.fetch(request, env)).text(), 'monitor');
  assert.equal(await (await worker.fetch(request, { ...env })).text(), 'ordinary');
  assert.equal(calls, 2);
});
