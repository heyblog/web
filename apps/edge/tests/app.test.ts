import assert from 'node:assert/strict';
import { test, type TestContext } from 'node:test';

import { createApp } from '../src/app.ts';
import { edgeAuth } from '../src/auth.ts';
import { edgeKeys } from '../src/edge-keys.ts';
import type { TrustedPublicKey } from '../src/jwks.ts';
import { requestBinding } from '../src/jwt.ts';
import type { Adapter, EdgeRequest } from '../src/protocol.ts';

import { edgeURL, endpoint, setup } from './fixtures.ts';

const request: EdgeRequest = {
  url: 'https://edge.example.test/blog',
  method: 'GET',
  platform: 'CF',
  headers: {},
  maxBytes: 512,
  timeoutMs: 1000,
  resolvedIP: '1.1.1.1',
};

function adapter(): Adapter {
  return {
    platform: 'CF',
    auth: edgeAuth()(edgeURL),
    resolve: async () => ({ ip: '1.1.1.1' }),
    node: {},
    fetch: async () => new Response('ok'),
  };
}

const api = 'https://api.example.test/api/edge/';
const nonce = 'n'.repeat(43);
function mockAPI(t: TestContext, key: TrustedPublicKey) {
  const seen = new Set<string>();
  const posts: { url: string; body: unknown }[] = [];
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    if (url === edgeURL) return Response.json({ keys: [key] }, { headers: { ETag: '"v1"' } });
    assert.equal(init.method, 'POST');
    assert.equal(init.redirect, 'manual');
    assert.equal(init.credentials, 'omit');
    assert.equal(init.cache, 'no-store');
    assert.equal(new Headers(init.headers).get('Authorization'), null);
    assert.equal(new Headers(init.headers).get('Content-Type'), 'application/json');
    assert.ok(init.signal);
    assert.equal(typeof init.body, 'string');
    const body = String(init.body);
    posts.push({ url, body: JSON.parse(body) as unknown });
    if (url === api + 'challenge') return Response.json({ challenge: nonce });
    assert.equal(url, api + 'consume');
    if (seen.has(body)) return new Response(null, { status: 409 });
    seen.add(body);
    return new Response(null, { status: 204 });
  });
  return posts;
}

test('pair challenge is public and verify returns the signing key id', async (t) => {
  const { key, token } = await setup();
  const posts = mockAPI(t, key);
  t.mock.timers.enable({ apis: ['Date'], now: Date.now() });
  const app = createApp(adapter());
  const challengeResponse = await app.request('https://edge.example.test/v1/pair/challenge', {
    method: 'POST',
  });
  assert.equal(challengeResponse.status, 200);
  const challenge = (await challengeResponse.json()) as { challenge: string };
  assert.equal(challenge.challenge, nonce);
  const signed = await token({ purpose: 'pair', binding: challenge.challenge });
  const response = await app.request('https://edge.example.test/v1/pair/verify', {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${signed}`,
    },
  });
  assert.deepEqual(await response.json(), {
    platform: 'CF',
    challenge: challenge.challenge,
    kid: key.kid,
    jwks: { etag: '"v1"', refreshed_at: new Date().toISOString(), cache: 'refreshed' },
  });
  assert.deepEqual(posts, [
    { url: api + 'challenge', body: { platform: 'CF', aud: endpoint } },
    { url: api + 'consume', body: { token: signed } },
  ]);
  const replay = await createApp(adapter()).request('https://edge.example.test/v1/pair/verify', {
    method: 'POST',
    headers: { Authorization: 'Bearer ' + signed },
  });
  assert.equal(replay.status, 401);
});

test('pairing distinguishes key and signature failures without disclosing details or consuming', async (t) => {
  const { key, token } = await setup();
  const other = await setup();
  const posts = mockAPI(t, key);
  const logs: string[] = [];
  t.mock.method(console, 'warn', (line: string) => logs.push(line));
  const claims = { purpose: 'pair', binding: nonce };
  async function rejected(jwt: string, reason: string) {
    const response = await createApp(adapter()).request(new URL('pair/verify', endpoint), {
      method: 'POST',
      headers: { Authorization: `Bearer ${jwt}` },
    });
    assert.equal(response.status, 401);
    assert.deepEqual(await response.json(), { error: 'unauthorized' });
    assert.deepEqual(logs.splice(0), [
      JSON.stringify({ event: 'edge_auth_failure', operation: 'pair', reason }),
    ]);
    assert.deepEqual(posts, []);
  }
  await rejected(await other.token(claims), 'unknown_kid');
  await rejected(await other.token(claims, { kid: key.kid }), 'invalid_signature');
  t.mock.method(edgeKeys, 'importPoint', () => () => {
    throw new TypeError('private runtime details');
  });
  await rejected(await token(claims), 'verify_failed');
});

test('execute verifies authorization before parsing and binds the target request', async (t) => {
  const { key, token } = await setup();
  const posts = mockAPI(t, key);
  let calls = 0;
  const app = createApp({
    ...adapter(),
    fetch: async () => {
      calls++;
      return new Response('ok');
    },
  });
  const unauthenticated = await app.request('https://edge.example.test/v1/execute', {
    method: 'POST',
    body: '{',
  });
  assert.equal(unauthenticated.status, 401);
  assert.equal(calls, 0);
  const proof = 'signed-proof';
  const input = { ...request, headers: { 'X-HeyBlog-Proof': proof } };
  const binding = await requestBinding(input);
  assert.ok(binding);
  const signed = await token({ purpose: 'execute', binding });
  const response = await app.request('https://edge.example.test/v1/execute', {
    method: 'POST',
    headers: { Authorization: `Bearer ${signed}`, 'Content-Type': 'application/json' },
    body: JSON.stringify(input),
  });
  assert.equal(response.status, 200);
  assert.equal(calls, 1);
  const mismatch = await app.request('https://edge.example.test/v1/execute', {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${await token({ purpose: 'execute', binding: 'x'.repeat(43) })}`,
      'Content-Type': 'application/json',
    },
    body: JSON.stringify(input),
  });
  assert.equal(mismatch.status, 401);
  assert.deepEqual(posts, [{ url: api + 'consume', body: { token: signed } }]);
  const replay = await createApp(adapter()).request(endpoint, {
    method: 'POST',
    headers: { Authorization: 'Bearer ' + signed },
    body: JSON.stringify(input),
  });
  assert.equal(replay.status, 401);
  assert.equal(posts.length, 2);
  assert.equal(calls, 1);
});

test('shared challenge and replay errors fail closed without retry or dispatch', async (t) => {
  const { key, token } = await setup();
  let calls = 0;
  let sent = 0;
  const app = createApp({
    ...adapter(),
    fetch: async () => {
      sent++;
      return new Response('unexpected');
    },
  });
  t.mock.method(globalThis, 'fetch', async (url: string) => {
    if (url === edgeURL) return Response.json({ keys: [key] });
    calls++;
    if (url === api + 'challenge') return Response.json({ challenge: 'invalid' });
    if (calls === 4) return new Response(null, { status: 429 });
    if (calls === 2) return new Response(null, { status: 200 });
    throw new Error('connection lost');
  });
  const challenge = await app.request('https://edge.example.test/v1/pair/challenge', {
    method: 'POST',
  });
  assert.equal(challenge.status, 503);
  for (const status of [503, 503, 429]) {
    const signed = await token({ purpose: 'execute', binding: await requestBinding(request) });
    const response = await app.request(endpoint, {
      method: 'POST',
      headers: { Authorization: 'Bearer ' + signed },
      body: JSON.stringify(request),
    });
    assert.equal(response.status, status);
    assert.deepEqual(await response.json(), {
      error: status === 429 ? 'rate_limited' : 'unavailable',
    });
  }
  assert.equal(calls, 4);
  assert.equal(sent, 0);
});

test('malformed keys and non-HTTPS audiences fail closed', async () => {
  const app = createApp({
    platform: 'CF',
    auth: edgeAuth()('bad'),
    node: {},
    fetch: async () => new Response('unexpected'),
  });
  const response = await app.request('http://edge.example.test/v1/execute', {
    method: 'POST',
    body: JSON.stringify(request),
  });
  assert.equal(response.status, 401);
});

test('execute rejects proof tokens, key injection, and service tokens with invalid claims', async (t) => {
  const { token, key } = await setup();
  t.mock.timers.enable({ apis: ['Date'], now: Date.now() });
  let calls = 0;
  t.mock.method(globalThis, 'fetch', async () => {
    calls++;
    return Response.json({ keys: [key] });
  });
  const app = createApp(adapter());
  const now = Math.floor(Date.now() / 1000);
  const base = { purpose: 'execute', binding: await requestBinding(request) };
  for (const [claims, header] of [
    [{}, { typ: 'JWT' }],
    [{}, { alg: 'none' }],
    [{}, { jku: edgeURL }],
    [{}, { kid: '' }],
    [{ platform: 'EO' }, {}],
    [{ aud: 'https://another.test/v1/execute' }, {}],
    [{ purpose: 'pair' }, {}],
    [{ iat: now - 30, exp: now }, {}],
    [{ exp: now + 61 }, {}],
    [{ iat: now + 10 }, {}],
    [{ jti: '' }, {}],
  ] as const) {
    const jwt = await token({ ...base, ...claims }, header);
    const response = await app.request(endpoint, {
      method: 'POST',
      headers: { Authorization: 'Bearer ' + jwt },
      body: JSON.stringify(request),
    });
    assert.equal(response.status, 401);
  }
  assert.equal(calls, 0);
});

test('unavailable keys and exhausted authorization budgets never dispatch', async (t) => {
  const { key, token } = await setup();
  t.mock.timers.enable({ apis: ['Date'], now: Date.now() });
  let unavailable = true;
  let sent = 0;
  t.mock.method(globalThis, 'fetch', async (url: string) => {
    if (unavailable) throw new Error('offline');
    if (url === edgeURL) return Response.json({ keys: [key] });
    t.mock.timers.tick(request.timeoutMs);
    return new Response(null, { status: 204 });
  });
  const app = createApp({
    ...adapter(),
    fetch: async () => {
      sent++;
      return new Response('unexpected');
    },
  });
  for (let i = 0; i < 2; i++) {
    const signed = await token({ purpose: 'execute', binding: await requestBinding(request) });
    const response = await app.request(endpoint, {
      method: 'POST',
      headers: { Authorization: 'Bearer ' + signed },
      body: JSON.stringify(request),
    });
    assert.equal(response.status, 503);
    assert.equal(response.headers.get('X-HeyBlog-Execution'), 'preflight');
    unavailable = false;
    t.mock.timers.tick(1000);
  }
  assert.equal(sent, 0);
});

test('redirects cannot supply keys, issue challenges or consume tokens', async (t) => {
  const { key } = await setup();
  const reports: string[] = [];
  t.mock.method(console, 'warn', (message: string) => reports.push(message));
  const auth = edgeAuth()(edgeURL);
  assert.ok(auth);
  let status = 0;
  const modes: unknown[] = [];
  t.mock.method(globalThis, 'fetch', async (_url: string, options: RequestInit) => {
    modes.push(options.redirect);
    return Response.json(
      { challenge: nonce, keys: [key] },
      { status, headers: { Location: 'https://other.example.test/private' } },
    );
  });
  for (status of [301, 302, 303, 307, 308]) {
    assert.equal(await auth.challenge('CF', endpoint), null);
    assert.deepEqual(await auth.lookup(key.kid, true), { error: 'unavailable' });
    assert.equal(await auth.consume('private-token'), 503);
  }
  assert.deepEqual(modes, Array(15).fill('manual'));
  assert.equal(reports.length, 15);
  for (const report of reports) {
    assert.match(report, /"reason":"redirect"/u);
    assert.doesNotMatch(report, /private|example|token/u);
  }
});
