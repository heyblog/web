import assert from 'node:assert/strict';
import { test } from 'node:test';

import { createApp } from '../src/app.ts';
import { edgeAuth } from '../src/auth.ts';
import { requestBinding } from '../src/jwt.ts';
import { type ChainRequest, type Platform, requestSchema } from '../src/protocol.ts';

import { edgeURL, endpoint, setup } from './fixtures.ts';

const source = 'https://first.example.test/';
const dest = 'https://second.example.test/article';
async function exercise(platform: Platform, mode = 'ok', start = source, target = dest) {
  const { key, token } = await setup();
  const attempt = crypto.randomUUID();
  const continuation = crypto.randomUUID();
  const input: ChainRequest = {
    platform,
    method: 'GET',
    url: start,
    maxBytes: 2,
    timeoutMs: 2000,
    maxRedirects: mode === 'limit' ? 0 : 10,
    sameOrigin: mode === 'same-origin',
    headers: { 'X-HeyBlog-Proof': 'first-proof', 'User-Agent': 'first-agent' },
  };
  assert.equal(requestSchema.safeParse({ ...input, maxRedirects: 11 }).success, false);
  const signed = await token({
    platform,
    purpose: 'execute',
    binding: await requestBinding(input),
  });
  const events: string[] = [];
  const auth = edgeAuth(async (url, init) => {
    if (url === edgeURL) return Response.json({ keys: [key] });
    if (url === 'https://api.example.test/api/edge/consume') {
      events.push('consume');
      return new Response(null, {
        status: mode === 'revoked' && events.length > 1 ? 401 : 204,
        headers: { 'X-HeyBlog-Continuation': continuation },
      });
    }
    assert.equal(url, 'https://api.example.test/api/edge/advance');
    const data = JSON.parse(String(init.body)) as Record<string, unknown>;
    assert.equal(data['continuation'], continuation);
    assert.equal(data['url'], start);
    assert.equal(data['location'], target);
    assert.equal(data['status'], 301);
    for (const field of ['authMs', 'dnsMs', 'fetchMs']) assert.equal(typeof data[field], 'number');
    events.push('advance');
    const headers = { 'X-HeyBlog-Proof': 'next-proof', 'User-Agent': 'next-agent' };
    const binding = await requestBinding({ method: 'GET', url: target, headers });
    const grant = await token({ platform, purpose: 'execute', binding });
    return Response.json({
      attempt,
      url: target,
      headers,
      token: mode === 'mismatch' ? signed : grant,
    });
  })(edgeURL);
  const app = createApp({
    auth,
    platform,
    node: {},
    async resolve(host) {
      events.push(host);
      if (host === 'second.example.test' && mode === 'private') return { error: 'dns_nonpublic' };
      return { ip: host === 'first.example.test' ? '1.1.1.1' : '8.8.8.8' };
    },
    async fetch(request, init) {
      const first = request.url === start;
      events.push(request.url);
      assert.equal(init.redirect, 'manual');
      assert.equal(
        request.resolvedIP,
        new URL(request.url).hostname === 'first.example.test' ? '1.1.1.1' : '8.8.8.8',
      );
      const headers = new Headers(init.headers);
      assert.equal(headers.get('Authorization'), null);
      assert.equal(headers.get('X-HeyBlog-Proof'), first ? 'first-proof' : 'next-proof');
      assert.equal(headers.get('User-Agent'), first ? 'first-agent' : 'next-agent');
      return first
        ? new Response('discard redirect body', { status: 301, headers: { Location: target } })
        : new Response('OK');
    },
  });
  const res = await app.request(endpoint, {
    method: 'POST',
    headers: { Authorization: 'Bearer ' + signed },
    body: JSON.stringify(input),
  });
  assert.equal(res.status, 200);
  const raw = await res.text();
  for (const secret of [continuation, signed, 'next-proof', 'first-proof'])
    assert.ok(!raw.includes(secret));
  const result = JSON.parse(raw) as {
    attempt: string;
    status: number;
    finalUrl: string;
    hops: { status: number; stage: string }[];
    error?: string;
  };
  return { result, attempt, events };
}
for (const platform of ['CF', 'EO'] as const) {
  test(platform + ' still authorizes, resolves and fetches a trailing slash hop', async () => {
    const start = source + 'blog';
    const { result, events } = await exercise(platform, 'same-origin', start, start + '/');
    assert.deepEqual(events, [
      'consume',
      'first.example.test',
      start,
      'advance',
      'consume',
      'first.example.test',
      start + '/',
    ]);
    assert.deepEqual(
      result.hops.map((hop) => hop.status),
      [301, 200],
    );
    assert.equal(result.finalUrl, start + '/');
  });
  test(platform + ' resolves each hop after consumption and sends fresh credentials', async () => {
    const { result, attempt, events } = await exercise(platform);
    assert.deepEqual(events, [
      'consume',
      'first.example.test',
      source,
      'advance',
      'consume',
      'second.example.test',
      dest,
    ]);
    assert.equal(result.attempt, attempt);
    assert.equal(result.finalUrl, dest);
    assert.deepEqual(
      result.hops.map((h) => h.status),
      [301, 200],
    );
    assert.equal(result.status, 200);
    assert.deepEqual(
      result.hops.map((hop) => hop.stage),
      ['response', 'response'],
    );
  });
}
test('blocked, unsigned and private redirects never reach the next target', async () => {
  const firstHop = ['consume', 'first.example.test', source];
  const advance = [...firstHop, 'advance'];
  const consumeNext = [...advance, 'consume'];
  for (const [mode, error, expected] of [
    ['limit', 'incomplete_redirect', firstHop],
    ['same-origin', 'redirect', firstHop],
    ['mismatch', 'platform', advance],
    ['revoked', 'platform', consumeNext],
    ['private', 'dns_nonpublic', [...consumeNext, 'second.example.test']],
  ] as const) {
    const { result, events } = await exercise('CF', mode);
    assert.equal(result.error, error, mode);
    if (error === 'platform') assert.equal(result.hops.at(-1)?.stage, 'redirect_auth');
    if (error === 'dns_nonpublic') assert.equal(result.hops.at(-1)?.stage, 'dns');
    assert.deepEqual(events, expected, mode);
  }
});
