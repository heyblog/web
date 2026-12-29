import assert from 'node:assert/strict';
import { test } from 'node:test';

import { edgeAuth } from '../src/auth.ts';
import { edgeKeys } from '../src/edge-keys.ts';
import { checkEdgeJWKS, createKeyProvider } from '../src/jwks.ts';
import { verifyJWT } from '../src/jwt.ts';

import { edgeURL, endpoint, proofURL, setup } from './fixtures.ts';

test('a longer JWKS preflight deadline leaves runtime checks at three seconds', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const options = {
    ...edgeKeys,
    send: async () => {
      await new Promise<void>((resolve) => setTimeout(resolve, 4000));
      return Response.json({ keys: [] });
    },
  };
  const runtime = checkEdgeJWKS(edgeURL, options);
  const preflight = checkEdgeJWKS(edgeURL, options, 10_000);
  t.mock.timers.tick(3000);
  await assert.rejects(runtime, /timeout/u);
  t.mock.timers.tick(1000);
  assert.equal(await preflight, 0);
});

test('each instance caches keys, conditionally revalidates, and refreshes once for a missing kid', async (t) => {
  const { key } = await setup();
  const rotated = (await setup()).key;
  t.mock.timers.enable({ apis: ['Date'], now: Date.now() });
  const requests: [string, string | null][] = [];
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    requests.push([url, new Headers(init.headers).get('If-None-Match')]);
    if (requests.length === 2) return new Response(null, { status: 304 });
    return Response.json(
      { keys: requests.length === 1 ? [key] : [key, rotated] },
      { headers: { ETag: '"v1"' } },
    );
  });
  const instance = edgeAuth();
  const lookup = instance(edgeURL)?.lookup;
  assert.ok(lookup);
  const [first, concurrent] = await Promise.all([lookup(key.kid, false), lookup(key.kid, false)]);
  assert.ok('key' in first && 'key' in concurrent);
  assert.equal(first.key, concurrent.key);
  assert.equal(instance(edgeURL)?.lookup, lookup);
  t.mock.timers.tick(299999);
  const hit = await lookup(key.kid, false);
  assert.ok('key' in hit && hit.jwks.cache === 'hit');
  assert.deepEqual(requests, [[edgeURL, null]]);
  t.mock.timers.tick(1);
  const renewed = await lookup(key.kid, false);
  assert.ok('key' in renewed && renewed.jwks.cache === 'revalidated');
  assert.ok('key' in (await lookup(rotated.kid, false)));
  assert.deepEqual(await lookup(crypto.randomUUID(), false), { error: 'unknown_kid' });
  assert.deepEqual(requests, [
    [edgeURL, null],
    [edgeURL, '"v1"'],
    [edgeURL, '"v1"'],
    [edgeURL, '"v1"'],
  ]);
  assert.equal(instance(proofURL), undefined);
  assert.notEqual(instance(edgeURL)?.lookup, lookup);
  assert.notEqual(edgeAuth()(edgeURL)?.lookup, lookup);
});

for (const delay of [0, 2999]) {
  test(`a second instance can pair while a pre-publication miss takes ${delay} ms`, async (t) => {
    const old = await setup();
    const next = await setup();
    t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: Date.now() });
    const a = edgeAuth()(edgeURL);
    const b = edgeAuth()(edgeURL);
    assert.ok(a && b);
    let reads = 0;
    t.mock.method(globalThis, 'fetch', async () => {
      reads++;
      if (reads === 1) {
        if (delay) await new Promise<void>((resolve) => setTimeout(resolve, delay));
        return Response.json({ keys: [old.key] });
      }
      return Response.json({ keys: [old.key, next.key] });
    });
    const miss = a.lookup(crypto.randomUUID(), false);
    if (!delay) assert.deepEqual(await miss, { error: 'unknown_kid' });
    const expected = {
      aud: endpoint,
      platform: 'CF',
      signal: new AbortController().signal,
    } as const;
    const binding = 'a'.repeat(43);
    const pair = await next.token({ purpose: 'pair', binding });
    assert.ok(await verifyJWT(pair, b.lookup, { ...expected, purpose: 'pair' }));

    if (delay) {
      t.mock.timers.tick(delay);
      assert.deepEqual(await miss, { error: 'unknown_kid' });
    }
    assert.deepEqual(await a.lookup(next.key.kid, false), { error: 'unknown_kid' });
    const execute = { ...expected, purpose: 'execute' } as const;
    assert.ok(await verifyJWT(await old.token({ purpose: 'execute', binding }), a.lookup, execute));
    assert.equal(reads, 2);

    t.mock.timers.tick(5000 - delay);
    const token = await next.token({ purpose: 'execute', binding });
    assert.ok(await verifyJWT(token, a.lookup, execute));
    assert.equal(reads, 3);
  });
}

test('stale keys are bounded, never accepted for pairing, and removed by an empty JWKS', async (t) => {
  const { key } = await setup();
  t.mock.timers.enable({ apis: ['Date'], now: Date.now() });
  const lookup = createKeyProvider(edgeURL, 'edge', edgeKeys);
  let status = 503;
  let keys = [key];
  t.mock.method(globalThis, 'fetch', async () => Response.json({ keys }, { status }));
  assert.deepEqual(await lookup(key.kid, false), { error: 'unavailable' });
  t.mock.timers.tick(1000);
  status = 200;
  assert.ok('key' in (await lookup(key.kid, false)));
  status = 503;
  t.mock.timers.tick(359999);
  const stale = await lookup(key.kid, false);
  assert.ok('key' in stale && stale.jwks.cache === 'stale');
  assert.deepEqual(await lookup(key.kid, true), { error: 'unavailable' });
  t.mock.timers.tick(1);
  assert.deepEqual(await lookup(key.kid, false), { error: 'unavailable' });
  t.mock.timers.tick(1000);
  status = 200;
  assert.ok('key' in (await lookup(key.kid, false)));
  keys = [];
  assert.deepEqual(await lookup(key.kid, true), { error: 'unknown_kid' });
  status = 503;
  assert.deepEqual(await lookup(key.kid, false), { error: 'unknown_kid' });
});

test('reject untrusted sources and malformed or oversized sets', async (t) => {
  const { key } = await setup();
  const instance = edgeAuth();
  for (const value of [
    undefined,
    proofURL,
    edgeURL.replace('https', 'http'),
    edgeURL + '?',
    edgeURL + '#',
    edgeURL.replace('api.', 'user@api.'),
  ]) {
    assert.equal(instance(value), undefined);
  }
  assert.throws(() => createKeyProvider(edgeURL, 'proof', edgeKeys));
  let keys: unknown[] = [];
  t.mock.method(globalThis, 'fetch', async () => Response.json({ keys }));
  const lookup = createKeyProvider(edgeURL, 'edge', edgeKeys);
  for (keys of [
    [key, key],
    [{ ...key, d: 'private' }],
    [{ ...key, alg: 'RS256' }],
    [{ ...key, y: 'x'.repeat(43) }],
    [' '.repeat(65536)],
  ]) {
    assert.deepEqual(await lookup(key.kid, true), { error: 'unavailable' });
  }
});

test('JWKS failures report only the failing stage and never publish a partial set', async (t) => {
  const { key } = await setup();
  const next = (await setup()).key;
  const logs: string[] = [];
  t.mock.method(console, 'warn', (line: string) => logs.push(line));
  const zero = 'A'.repeat(43);
  const cases = [
    [{ ...next, alg: 'RS256' }, 'invalid_response'],
    [{ ...next, x: next.x.slice(1) }, 'invalid_key'],
    [{ ...next, y: '*'.repeat(43) }, 'invalid_key'],
    [{ ...next, x: zero, y: zero }, 'key_import_failed'],
  ] as const;
  for (const [invalid, reason] of cases) {
    const lookup = createKeyProvider(edgeURL, 'edge', {
      ...edgeKeys,
      send: async () => Response.json({ keys: [key, invalid] }),
    });
    assert.deepEqual(await lookup(key.kid, true), { error: 'unavailable' });
    assert.deepEqual(await lookup(key.kid, false), { error: 'unavailable' });
    assert.deepEqual(logs.splice(0), [
      JSON.stringify({ event: 'edge_auth_failure', operation: 'jwks', reason }),
    ]);
  }
});

test('six keys fit, a seventh is rejected and a forced lookup bypasses miss suppression', async (t) => {
  const { key } = await setup();
  const keys = [key, ...Array.from({ length: 5 }, () => ({ ...key, kid: crypto.randomUUID() }))];
  t.mock.timers.enable({ apis: ['Date'], now: Date.now() });
  let requests = 0;
  t.mock.method(globalThis, 'fetch', async () => {
    requests++;
    return Response.json({ keys });
  });
  const lookup = createKeyProvider(edgeURL, 'edge', edgeKeys);
  assert.ok('key' in (await lookup(key.kid, false)));
  for (let i = 0; i < 20; i++)
    assert.deepEqual(await lookup(crypto.randomUUID(), false), { error: 'unknown_kid' });
  assert.equal(requests, 2);
  keys.push({ ...key, kid: crypto.randomUUID() });
  assert.deepEqual(await lookup(key.kid, true), { error: 'unavailable' });
  assert.equal(requests, 3);
  t.mock.timers.tick(1000);
  assert.deepEqual(await lookup(crypto.randomUUID(), false), { error: 'unavailable' });
  assert.equal(requests, 4);
});

test('cold failures are coalesced and a cancelled waiter cannot abort another request', async (t) => {
  const { key } = await setup();
  const lookup = createKeyProvider(edgeURL, 'edge', edgeKeys);
  const cancel = new AbortController();
  let requests = 0;
  t.mock.method(globalThis, 'fetch', async (_url: string, init: RequestInit) => {
    requests++;
    await Promise.resolve();
    assert.equal(init.signal?.aborted, false);
    return requests === 1 ? new Response(null, { status: 503 }) : Response.json({ keys: [key] });
  });
  const results = await Promise.all(Array.from({ length: 20 }, () => lookup(key.kid, false)));
  assert.ok(results.every((r) => 'error' in r && r.error === 'unavailable'));
  assert.deepEqual(await lookup(key.kid, false), { error: 'unavailable' });
  assert.equal(requests, 1);
  const cancelled = lookup(key.kid, true, cancel.signal);
  const waiting = lookup(key.kid, true);
  cancel.abort();
  assert.deepEqual(await cancelled, { error: 'unavailable' });
  assert.ok('key' in (await waiting));
  assert.equal(requests, 2);
});
