import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import test from 'node:test';

import { sso } from '../src/application/auth/sso.server.ts';
import { origins } from '../src/shared/origins.server.ts';

import { systemActor } from './fixtures/managed-users.ts';

const env = {
  WEB_API_BASE_URL: 'https://web.internal',
  AUTH_API_BASE_URL: 'https://auth.internal',
  API_WEB_TOKEN: 'W'.repeat(32),
  API_AUTH_WEB_TOKEN: 'A'.repeat(32),
};
const user = {
  ...systemActor,
  auth_version: 1,
  avatar_url: null,
  username_changes_remaining: 1,
  profile_confirmation_required: false,
};
const { auth, web } = origins.public;
for (const target of [auth, web]) {
  test('SSO binds the browser, destination and one-time exchange for ' + target, async (t) => {
    Object.assign(process.env, env);
    const source = target === auth ? web : auth;
    const token = (origin: string) =>
      origin === auth ? env.API_AUTH_WEB_TOKEN : env.API_WEB_TOKEN;
    const requests: Request[] = [];
    t.mock.method(globalThis, 'fetch', async (input: URL, init: RequestInit) => {
      requests.push(new Request(input, init));
      if (input.pathname.endsWith('/authorize')) return Response.json({ code: 'x'.repeat(43) });
      const headers = new Headers();
      if (input.pathname.endsWith('/exchange')) {
        for (const k of ['access', 'refresh'])
          headers.append('Set-Cookie', 'heyblog_' + k + '_token=new; Path=/; HttpOnly; Secure');
      }
      return Response.json({ user }, { headers });
    });
    const begin = await sso(
      new Request(target + '/auth/sso/start?next=%2Fdashboard%2Fprofile%3Ffoo%3D1'),
    );
    const cookie = begin.headers.getSetCookie()[0];
    assert.match(
      cookie,
      /^__Host-heyblog_sso_.*HttpOnly; Path=\/; SameSite=Lax; Max-Age=180; Secure$/u,
    );
    const authorize = new URL(begin.headers.get('location') ?? '');
    assert.equal(authorize.origin, source);
    const grant = await sso(
      new Request(authorize, { headers: { Cookie: 'heyblog_access_token=source' } }),
    );
    const callback = new URL(grant.headers.get('location') ?? '');
    assert.equal(callback.origin, target);
    assert.equal(callback.searchParams.has('verifier'), false);
    const headers = { Cookie: cookie.split(';')[0] };
    const tampered = new URL(callback);
    tampered.searchParams.set('state', 'z'.repeat(43));
    assert.equal((await sso(new Request(tampered, { headers }))).status, 400);
    assert.equal((await sso(new Request(callback))).status, 400);
    assert.equal(requests.length, 2);
    const result = await sso(new Request(callback, { headers }));
    assert.equal(result.headers.get('location'), web + '/dashboard/profile?foo=1');
    assert.equal(result.headers.get('referrer-policy'), 'no-referrer');
    assert.match(result.headers.getSetCookie()[0], /Max-Age=0/u);
    assert.equal(
      result.headers.getSetCookie()[1].split('=')[0],
      target === auth ? 'heyblog_auth_access_token' : 'heyblog_access_token',
    );
    assert.deepEqual(
      requests.map((r) => r.headers.get('X-HeyBlog-Web-Token')),
      [token(source), token(source), token(target)],
    );
    assert.ok(requests.every((r) => new URL(r.url).origin === env.AUTH_API_BASE_URL));
    assert.equal(requests[2].headers.get('Cookie'), null);
    const body: unknown = await requests[2].json();
    assert.ok(
      body && typeof body === 'object' && 'verifier' in body && 'state' in body && 'code' in body,
    );
    const { verifier, state, code } = body;
    assert.ok(typeof verifier === 'string');
    assert.equal(code, 'x'.repeat(43));
    assert.equal(state, authorize.searchParams.get('state'));
    assert.deepEqual(await requests[1].json(), {
      state,
      challenge: createHash('sha256').update(verifier).digest('base64url'),
    });
  });
}
