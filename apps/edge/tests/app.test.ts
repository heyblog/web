import assert from 'node:assert/strict';
import { test } from 'node:test';

import { createApp } from '../src/app.ts';
import { canonicalAudience, requestBinding, type TrustedPublicKey } from '../src/jwt.ts';
import type { Adapter, EdgeRequest } from '../src/protocol.ts';

const request: EdgeRequest = {
  url: 'https://edge.example.test/blog',
  method: 'GET',
  platform: 'CF',
  headers: {},
  maxBytes: 512,
  timeoutMs: 1000,
  resolvedIP: '1.1.1.1',
};

function encoded(value: unknown): string {
  return btoa(JSON.stringify(value)).replaceAll('+', '-').replaceAll('/', '_').replaceAll('=', '');
}

async function setup() {
  const pair = await crypto.subtle.generateKey({ name: 'ECDSA', namedCurve: 'P-256' }, true, [
    'sign',
    'verify',
  ]);
  const jwk = (await crypto.subtle.exportKey('jwk', pair.publicKey)) as JsonWebKey;
  const key: TrustedPublicKey = {
    kty: 'EC',
    crv: 'P-256',
    alg: 'ES256',
    use: 'sig',
    kid: '11111111-1111-4111-8111-111111111111',
    x: jwk.x ?? '',
    y: jwk.y ?? '',
  };
  async function token(
    claims: { purpose: 'execute' | 'pair'; binding: string },
    url = 'https://edge.example.test/v1/execute',
  ) {
    const now = Math.floor(Date.now() / 1000);
    const header = encoded({ typ: 'edge+jwt', alg: 'ES256', kid: key.kid });
    const payload = encoded({
      aud: canonicalAudience(url),
      platform: 'CF',
      ...claims,
      iat: now,
      exp: now + 30,
      jti: key.kid,
    });
    const signature = new Uint8Array(
      await crypto.subtle.sign(
        { name: 'ECDSA', hash: 'SHA-256' },
        pair.privateKey,
        new TextEncoder().encode(`${header}.${payload}`),
      ),
    );
    return `${header}.${payload}.${btoa(String.fromCharCode(...signature))
      .replaceAll('+', '-')
      .replaceAll('/', '_')
      .replaceAll('=', '')}`;
  }
  return { key, token };
}

function adapter(keys: readonly TrustedPublicKey[]): Adapter {
  return {
    platform: 'CF',
    trustedPublicKeys: keys,
    node: {},
    fetch: async () => new Response('ok'),
  };
}

test('pair challenge is public and verify returns the signing key id', async () => {
  const { key, token } = await setup();
  const app = createApp(adapter([key]));
  const challengeResponse = await app.request('https://edge.example.test/v1/pair/challenge', {
    method: 'POST',
  });
  assert.equal(challengeResponse.status, 200);
  const challenge = (await challengeResponse.json()) as { challenge: string };
  assert.equal(challenge.challenge.length, 43);
  const response = await app.request('https://edge.example.test/v1/pair/verify', {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${await token({ purpose: 'pair', binding: challenge.challenge })}`,
    },
  });
  assert.deepEqual(await response.json(), {
    platform: 'CF',
    challenge: challenge.challenge,
    kid: key.kid,
  });
});

test('execute verifies authorization before parsing and binds the target request', async () => {
  const { key, token } = await setup();
  let calls = 0;
  const app = createApp({
    ...adapter([key]),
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
      Authorization: `Bearer ${await token({ purpose: 'execute', binding: 'wrong' })}`,
      'Content-Type': 'application/json',
    },
    body: JSON.stringify(input),
  });
  assert.equal(mismatch.status, 401);
});

test('malformed keys and non-HTTPS audiences fail closed', async () => {
  const app = createApp({
    platform: 'CF',
    trustedPublicKeys: [],
    node: {},
    fetch: async () => new Response('unexpected'),
  });
  const response = await app.request('http://edge.example.test/v1/execute', {
    method: 'POST',
    body: JSON.stringify(request),
  });
  assert.equal(response.status, 401);
});
