import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { test } from 'node:test';

import { buildExecutor, makersRoute } from '../scripts/build.mjs';
import { diagnoseEdge } from '../src/diagnostics.ts';
import { edgeKeys } from '../src/edge-keys.ts';
import { requestBinding } from '../src/jwt.ts';

import { edgeURL, endpoint, setup } from './fixtures.ts';

for (const platform of ['CF', 'EO']) {
  const cf = platform === 'CF';
  test(`${platform} bundle verifies signed requests, rejects replays and preserves its transport`, async (t) => {
    const {
      outputFiles: [file],
    } = await buildExecutor(cf ? 'cloudflare' : 'edgeone', false);
    assert.ok(file.path.endsWith(cf ? '/dist/cloudflare.mjs' : '/dist/edgeone/' + makersRoute));
    assert.doesNotMatch(file.text, /MAKERS_API_TOKEN|@edgeone\/makers-sdk|node:crypto/u);
    const bundle = await import(
      'data:text/javascript;base64,' + Buffer.from(file.contents).toString('base64')
    );
    const { key, token } = await setup();
    const unavailable = () => {
      throw new TypeError('Native ECDSA unavailable');
    };
    const nativeImport = t.mock.method(crypto.subtle, 'importKey', unavailable);
    const nativeVerify = t.mock.method(crypto.subtle, 'verify', unavailable);
    const challenge = 'c'.repeat(43);
    const env = { EDGE_JWKS_URL: edgeURL };
    const headers = { 'User-Agent': 'test' };
    const target = {
      url: 'https://1.1.1.1/',
      headers,
      method: 'GET',
      platform,
      resolvedIP: '8.8.8.8',
      timeoutMs: 5000,
      maxBytes: 512,
    };
    const calls = [];
    let challengeStatus = 200;
    const doh = cf ? 'https://cloudflare-dns.com/dns-query' : 'https://doh.pub/dns-query';
    const consumed = new Set();
    t.mock.method(globalThis, 'fetch', async (url, init) => {
      calls.push({ url, init });
      if (url === doh) {
        const q = [...init.body];
        const v4 = q.at(-3) === 1;
        q[2] = 129;
        q[3] = 128;
        q[7] = v4 ? 1 : 0;
        if (v4) q.push(192, 12, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, 1, 1, 1, 1);
        return new Response(Uint8Array.from(q), {
          headers: { 'Content-Type': 'application/dns-message' },
        });
      }
      if (url === target.url)
        return new Response('ok', { status: 302, headers: { Location: '/next' } });
      if (url === edgeURL) return Response.json({ keys: [key] }, { headers: { ETag: '"v1"' } });
      if (url.endsWith('/challenge'))
        return Response.json({ challenge }, { status: challengeStatus });
      if (url.endsWith('/consume')) {
        if (consumed.has(init.body)) return new Response(null, { status: 409 });
        consumed.add(init.body);
        return new Response(null, { status: 204 });
      }
      throw new Error('Unexpected fetch');
    });
    function post(route, { jwt, body, headers = {}, binding = env } = {}) {
      const request = new Request(new URL(route, endpoint), {
        method: 'POST',
        headers: jwt ? { Authorization: 'Bearer ' + jwt } : headers,
        body: JSON.stringify(body),
      });
      if (cf) {
        Object.defineProperty(request, 'cf', { value: { colo: 'SIN' } });
        return bundle.default.fetch(request, binding);
      }
      Object.defineProperty(request, 'signal', { value: undefined });
      return bundle.onRequest({ request, env: binding });
    }
    const start = await post('pair/challenge');
    assert.deepEqual(await start.json(), { platform, challenge });
    const pair = { platform, purpose: 'pair', binding: challenge };
    const signed = await token(pair);
    const verify = (jwt) => post('pair/verify', { jwt });
    const verified = await verify(signed);
    assert.equal(verified.status, 200);
    assert.equal((await verified.json()).kid, key.kid);
    const execute = async (request) =>
      post('execute', {
        jwt: await token({
          platform,
          purpose: 'execute',
          binding: await requestBinding(request),
        }),
        body: request,
      });
    const result = await execute(target);
    assert.deepEqual(await result.json(), {
      status: 302,
      body: 'b2s=',
      node: cf ? { colo: 'SIN' } : {},
      headers: { location: '/next', 'content-type': 'text/plain;charset=UTF-8' },
    });
    assert.deepEqual(
      calls.map(({ url }) => new URL(url).pathname),
      [
        '/api/edge/challenge',
        new URL(edgeURL).pathname,
        '/api/edge/consume',
        '/api/edge/consume',
        '/',
      ],
    );
    for (const { url, init } of calls) {
      assert.equal(init.redirect, 'manual');
      if (cf) {
        assert.equal(init.eo, undefined);
        assert.equal(init.cache, 'no-store');
        continue;
      }
      const ms = init.eo.timeoutSetting.connectTimeout;
      assert.deepEqual(init.eo.timeoutSetting, {
        connectTimeout: ms,
        readTimeout: ms,
        writeTimeout: ms,
      });
      if (url === target.url) {
        assert.equal(init.eo.resolveOverride, '1.1.1.1');
        assert.ok(ms > 0 && ms <= 5000);
      } else {
        assert.equal(ms, 3000);
        assert.equal(init.eo.resolveOverride, undefined);
      }
    }
    const before = calls.length;
    const now = Math.floor(Date.now() / 1000);
    const expired = await token({ ...pair, exp: now - 1, iat: now - 30 });
    assert.equal((await verify(expired)).status, 401);
    assert.equal((await verify(await token({ ...pair, platform: cf ? 'EO' : 'CF' }))).status, 401);
    assert.equal(calls.length, before);
    const wrong = await setup();
    const rejected = await verify(await wrong.token(pair, { kid: key.kid }));
    assert.equal(rejected.status, 401);
    assert.equal(calls.at(-1).url, edgeURL);
    assert.equal(calls.filter(({ url }) => url.endsWith('/consume')).length, 2);
    assert.equal((await verify(signed)).status, 401);
    assert.equal(calls.at(-1).url, 'https://api.example.test/api/edge/consume');
    const probe = (value) => post('pair/challenge', { headers: { 'X-HeyBlog-Smoke': value } });
    const previous = calls.length;
    assert.deepEqual(await (await probe('0')).json(), { platform, challenge });
    challengeStatus = 429;
    assert.equal((await probe('1')).status, 503);
    assert.deepEqual(
      calls.slice(previous).map(({ url }) => url),
      Array(2).fill('https://api.example.test/api/edge/challenge'),
    );
    challengeStatus = 200;
    const smoke = await probe('1');
    assert.equal(smoke.headers.get('cache-control'), 'no-store');
    assert.deepEqual(await smoke.json(), {
      platform,
      challenge,
      diagnostics: { publicKey: 'ok', verify: 'ok', jwks: 'ok', keyCount: 1, dns: 'ok' },
    });
    assert.deepEqual(
      calls
        .slice(-4)
        .filter(({ url }) => url !== doh)
        .map(({ url }) => url),
      ['https://api.example.test/api/edge/challenge', edgeURL],
    );
    const questions = calls.filter(({ url }) => url === doh);
    assert.deepEqual(
      questions.map(({ init }) => init.body.at(-3)),
      [1, 28],
    );
    const jwks = calls.findLast(({ url }) => url === edgeURL);
    assert.equal(jwks.init.headers.has('If-None-Match'), false);
    assert.equal(Boolean(jwks.init.eo), !cf);
    assert.equal(nativeImport.mock.callCount(), 0);
    assert.equal(nativeVerify.mock.callCount(), 0);
    if (!cf) {
      const loop = await execute({ ...target, url: 'https://edge.example.test./' });
      assert.equal((await loop.json()).error, 'unsafe_target');
      assert.equal(calls.at(-1).url, 'https://api.example.test/api/edge/consume');
    }
    const invalid = await post('pair/challenge', { binding: {} });
    assert.equal(invalid.status, 503);
  });

  test(`${platform} smoke reports only validated diagnostics`, () => {
    const simulate = `
    const status = [404, 401, 401];
    const scenario = process.env.SCENARIO;
    const diagnostics = { publicKey: 'ok', verify: 'ok', jwks: 'ok', keyCount: 2, dns: scenario === 'dns' ? 'read' : 'ok' };
    if (scenario === 'failed') diagnostics.verify = 'invalid_signature';
    if (scenario === 'unsafe') diagnostics.jwks = 'private/value';
    globalThis.fetch = async (url, init) => {
      if (init.redirect !== 'manual' || init.credentials !== 'omit') throw new Error();
      const expected = !status.length ? '1' : null;
      if (new Headers(init.headers).get('X-HeyBlog-Smoke') !== expected) throw new Error();
      if (status.length) return new Response(null, { status: status.shift() });
      return Response.json({
        platform: scenario === 'wrong' ? '${cf ? 'EO' : 'CF'}' : '${platform}',
        challenge: scenario === 'invalid' ? 'private/value' : 'x'.repeat(43),
        diagnostics: scenario === 'missing' ? undefined : diagnostics,
      }, {status: scenario === 'redirect' ? 307 : 200});
    };
    await import('./scripts/smoke.mjs');
  `;
    for (const scenario of [
      'success',
      'wrong',
      'redirect',
      'invalid',
      'missing',
      'unsafe',
      'failed',
      'dns',
    ]) {
      const result = spawnSync(
        process.execPath,
        ['--input-type=module', '--eval', simulate, 'smoke', platform, endpoint],
        {
          cwd: new URL('../', import.meta.url),
          env: { SCENARIO: scenario },
          encoding: 'utf8',
        },
      );
      assert.equal(result.status, scenario === 'success' ? 0 : 1, result.stderr);
      assert.doesNotMatch(result.stdout + result.stderr, /private\/value|x{43}/u);
      if (scenario === 'dns') {
        assert.match(result.stdout, /DNS .*read/u);
        assert.match(result.stderr, /DNS check failed/u);
      } else if (scenario === 'success' || scenario === 'failed') {
        assert.ok(result.stdout.includes(platform + ' P-256 public key import: ok'));
        assert.ok(
          result.stdout.includes(
            platform +
              ' ES256 fixed vector: ' +
              (scenario === 'success' ? 'ok' : 'invalid_signature'),
          ),
        );
        assert.ok(result.stdout.includes(platform + ' live JWKS: ok (keys imported: 2)'));
      } else assert.doesNotMatch(result.stdout, /P-256/u);
      if (['missing', 'unsafe'].includes(scenario))
        assert.ok(result.stderr.includes('Missing or invalid ' + platform + ' diagnostics'));
    }
  });
}

test('smoke reports independent key, signature and JWKS failures without exposing inputs', async () => {
  const { key } = await setup();
  const ok = { publicKey: 'ok', verify: 'ok', jwks: 'ok', keyCount: 1 };
  const fail = () => {
    throw new Error('private/value');
  };
  async function check(importPoint, keys, overrides) {
    const result = await diagnoseEdge(edgeURL, {
      importPoint,
      send: async () => Response.json({ keys }),
    });
    assert.deepEqual(result, { ...ok, ...overrides });
  }
  await check(edgeKeys.importPoint, [], { jwks: 'empty', keyCount: 0 });
  await check(edgeKeys.importPoint, [{ ...key, x: 'private/value' }], {
    jwks: 'invalid_key',
    keyCount: 0,
  });
  await check(edgeKeys.importPoint, [{ ...key, x: 'A'.repeat(43), y: 'A'.repeat(43) }], {
    jwks: 'key_import_failed',
    keyCount: 0,
  });
  await check(() => () => false, [key], { verify: 'invalid_signature' });
  await check(() => fail, [key], { verify: 'verify_failed' });
  await check(() => () => true, [key], { verify: 'invalid_accepted' });
  await check(fail, [key], {
    publicKey: 'key_import_failed',
    verify: 'skipped',
    jwks: 'key_import_failed',
    keyCount: 0,
  });
});
