import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import test from 'node:test';

import { compileModule } from 'svelte/compiler';

import { completeEmailChange } from '../src/api/account-profile/email-change.browser.ts';
import { parseEmailChangeStatus } from '../src/api/account-profile/email-change.types.ts';
import { saveProfile } from '../src/api/account-profile/profile.browser.ts';
import { forwardProfile } from '../src/api/account-profile/profile.server.ts';
import { parseSessionResponse } from '../src/api/auth/auth.responses.ts';
import type { SessionUser } from '../src/api/auth/auth.types.ts';
import { profileRedirect } from '../src/application/auth/profile-routing.ts';

const user: SessionUser = {
  id: 'user-id',
  username: 'reader',
  display_name: 'Reader',
  email: 'r***@example.test',
  avatar_url: null,
  role: 'USER',
  permissions: [],
  active: true,
  access_status: 'ACTIVE',
  deletion_pending: false,
  email_verified: true,
  has_password: false,
  oauth_providers: ['GITHUB'],
  auth_version: 1,
  created_at: '2026-10-01T00:00:00Z',
  updated_at: '2026-10-01T00:00:00Z',
  last_login_at: null,
  profile_confirmation_required: true,
  username_changes_remaining: 1,
};

const controllerURL = new URL(
  '../src/application/auth/profile.controller.svelte.ts',
  import.meta.url,
);
const compiled = compileModule(stripTypeScriptTypes(await readFile(controllerURL, 'utf8')), {
  filename: controllerURL.pathname,
  generate: 'client',
}).js.code;
const hooks = registerHooks({
  load(url, context, next) {
    return url === controllerURL.href
      ? { source: compiled, format: 'module', shortCircuit: true }
      : next(url, context);
  },
});
const { createProfileController } =
  await import('../src/application/auth/profile.controller.svelte.ts');
hooks.deregister();

for (const code of ['unauthenticated', 'session_expired', 'invalid_token']) {
  test(`profile confirmation offers login recovery when the API returns ${code}`, async () => {
    // Given: an OAuth profile whose session can no longer authorize a save.
    const original = globalThis.fetch;
    globalThis.fetch = async () => Response.json({ code }, { status: 401 });
    const controller = createProfileController(user);
    try {
      // When: the user confirms the profile.
      const saved = await controller.submit('confirm');
      // Then: the form exposes login recovery without treating the outcome as uncertain.
      assert.equal(saved, false);
      assert.equal(controller.signIn, true);
      assert.equal(controller.error, '登录已过期，请重新登录后查看资料。');
      assert.equal(controller.uncertain, false);
      assert.equal(controller.busy, false);
    } finally {
      globalThis.fetch = original;
    }
  });
}

test('profile confirmation asks for refresh when the request is forbidden', async () => {
  // Given: the Web boundary rejects the profile request.
  const original = globalThis.fetch;
  globalThis.fetch = async () => Response.json({ code: 'forbidden' }, { status: 403 });
  const controller = createProfileController(user);
  try {
    // When: the user confirms the profile.
    const saved = await controller.submit('confirm');
    // Then: recovery describes refreshing the page rather than changing valid input.
    assert.equal(saved, false);
    assert.equal(controller.error, '暂时无法保存，请刷新页面后重试。');
    assert.equal(controller.signIn, false);
    assert.equal(controller.uncertain, false);
  } finally {
    globalThis.fetch = original;
  }
});

test('pending profiles return to the requested workspace after confirmation', () => {
  const url = new URL('https://web.example.test/management/tags?view=paths');
  assert.equal(
    profileRedirect(url, user),
    '/complete-profile?next=%2Fmanagement%2Ftags%3Fview%3Dpaths',
  );
  assert.equal(profileRedirect(url, { ...user, profile_confirmation_required: false }), null);
  assert.equal(profileRedirect(new URL('https://web.example.test/site'), user), null);
  assert.equal(profileRedirect(url, null), '/login?next=%2Fmanagement%2Ftags%3Fview%3Dpaths');
  const claimURL = new URL(
    'https://web.example.test/dashboard/claims?short_id=abc123456&purpose=address',
  );
  const claimNext = encodeURIComponent(claimURL.pathname + claimURL.search);
  assert.equal(profileRedirect(claimURL, null), `/login?next=${claimNext}`);
  assert.equal(profileRedirect(claimURL, user), `/complete-profile?next=${claimNext}`);
  const annotationURL = new URL('https://web.example.test/annotation/site123/history?page=2');
  const annotationNext = encodeURIComponent(annotationURL.pathname + annotationURL.search);
  assert.equal(profileRedirect(annotationURL, null), `/login?next=${annotationNext}`);
  assert.equal(profileRedirect(annotationURL, user), `/complete-profile?next=${annotationNext}`);
});

test('session parser preserves account policy and rejects unusable quota responses', () => {
  assert.deepEqual(parseSessionResponse({ user }), user);
  assert.equal(parseSessionResponse({ user: { ...user, username_changes_remaining: 2 } }), null);
  assert.equal(
    parseSessionResponse({ user: { ...user, profile_confirmation_required: undefined } }),
    null,
  );
});

test('profile proxy enforces same-origin method and field boundaries before forwarding', async () => {
  const original = globalThis.fetch;
  let calls = 0;
  globalThis.fetch = async () => {
    calls++;
    return Response.json({ user });
  };
  try {
    const request = (method: string, origin: string, body: object) =>
      new Request('https://web.example.test/api/web/account/username', {
        method,
        headers: { Origin: origin, 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      });
    assert.equal(
      (
        await forwardProfile(
          request('POST', 'https://other.test', { username: 'next' }),
          'username',
        )
      ).status,
      403,
    );
    assert.equal(
      (
        await forwardProfile(
          request('PATCH', 'https://web.example.test', { username: 'next' }),
          'username',
        )
      ).status,
      405,
    );
    assert.equal(
      (
        await forwardProfile(
          request('POST', 'https://web.example.test', {
            username: 'next',
            username_changes_remaining: 1,
          }),
          'username',
        )
      ).status,
      422,
    );
    assert.equal(calls, 0);
  } finally {
    globalThis.fetch = original;
  }
});

test('profile proxy preserves renewed cookies and forwards the selected operation once', async () => {
  Object.assign(process.env, {
    AUTH_API_BASE_URL: 'http://auth.internal:10006',
    API_AUTH_WEB_TOKEN: 'auth-test-service-token-0123456789abcdef',
    WEB_API_BASE_URL: 'http://api.internal:10106',
    API_WEB_TOKEN: 'test-web-service-token-0123456789abcdef',
  });
  const original = globalThis.fetch;
  const calls: Request[] = [];
  globalThis.fetch = async (input, init) => {
    calls.push(new Request(input, init));
    return Response.json(
      { user },
      { headers: { 'Set-Cookie': 'heyblog_access_token=new; HttpOnly' } },
    );
  };
  try {
    const response = await forwardProfile(
      new Request('https://web.example.test/api/web/account/profile/confirm', {
        method: 'POST',
        headers: {
          Origin: 'https://web.example.test',
          'Content-Type': 'application/json',
          Cookie: 'heyblog_access_token=old',
        },
        body: JSON.stringify({ username: 'reader', display_name: 'Reader' }),
      }),
      'profile/confirm',
    );
    assert.equal(response.status, 200);
    assert.equal(calls.length, 1);
    assert.equal(calls[0]?.url, 'http://api.internal:10106/api/web/account/profile/confirm');
    assert.equal(calls[0]?.headers.get('cookie'), 'heyblog_access_token=old');
    assert.deepEqual(response.headers.getSetCookie(), ['heyblog_access_token=new; HttpOnly']);
    assert.equal(response.headers.get('cache-control'), 'private, no-store');
  } finally {
    globalThis.fetch = original;
  }
});

test('profile transport reports ambiguous failures without retrying a mutation', async () => {
  const original = globalThis.fetch;
  let calls = 0;
  globalThis.fetch = async () => {
    calls++;
    throw new TypeError('network disconnected');
  };
  try {
    assert.deepEqual(await saveProfile({ kind: 'username', username: 'next_reader' }), {
      ok: false,
      code: 'request_failed',
      uncertain: true,
    });
    assert.equal(calls, 1);
  } finally {
    globalThis.fetch = original;
  }
});

test('email change allows only the intended routes and same-origin requests', async (t) => {
  const upstream = t.mock.method(globalThis, 'fetch', async () => Response.json({ user }));
  const origin = 'https://web.example.test';
  async function forward(path: string, init: RequestInit) {
    return forwardProfile(new Request(`${origin}/api/web/account/${path}`, init), path);
  }

  assert.equal((await forward('email-change/details', {})).status, 404);
  assert.equal((await forward('email-change/complete', { method: 'GET' })).status, 405);
  assert.equal(
    (await forward('email-change', { headers: { Accept: 'application/json' } })).status,
    403,
  );
  assert.equal(
    (
      await forward('email-change', {
        method: 'POST',
        headers: { Origin: 'https://other.test', 'Content-Type': 'application/json' },
        body: '{"email":"new@example.test"}',
      })
    ).status,
    403,
  );
  assert.equal(
    (
      await forward('email-change', {
        method: 'DELETE',
        headers: { Origin: origin },
      })
    ).status,
    400,
  );
  assert.equal(upstream.mock.callCount(), 0);
});

test('email change completion forwards its request ID and both rotated cookies', async (t) => {
  Object.assign(process.env, {
    AUTH_API_BASE_URL: 'http://auth.internal:10006',
    API_AUTH_WEB_TOKEN: 'auth-test-service-token-0123456789abcdef',
    WEB_API_BASE_URL: 'http://api.internal:10106',
    API_WEB_TOKEN: 'test-web-service-token-0123456789abcdef',
  });
  const changedUser = { ...user, email: 'n***@example.test' };
  const origin = 'https://web.example.test';
  const id = '019ded7f-4be3-7168-8953-b64109326083';
  const cookies = ['heyblog_access_token=new; HttpOnly', 'heyblog_refresh_token=new; HttpOnly'];
  const requests: Request[] = [];
  t.mock.method(globalThis, 'fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    requests.push(new Request(input, init));
    const headers = new Headers();
    for (const cookie of cookies) headers.append('Set-Cookie', cookie);
    return Response.json({ user: changedUser }, { headers });
  });
  const path = 'email-change/complete';
  const response = await forwardProfile(
    new Request(`${origin}/api/web/account/${path}`, {
      method: 'POST',
      headers: {
        Origin: origin,
        'Content-Type': 'application/json',
        Cookie: 'heyblog_access_token=old',
        'X-HeyBlog-Email-Change-ID': id,
      },
      body: '{}',
    }),
    path,
  );
  assert.equal(requests.length, 1);
  assert.equal(requests[0]?.url, `http://api.internal:10106/api/web/account/${path}`);
  assert.equal(requests[0]?.headers.get('X-HeyBlog-Email-Change-ID'), id);
  assert.equal(requests[0]?.headers.get('Cookie'), 'heyblog_access_token=old');
  assert.deepEqual(await requests[0]?.json(), {});
  assert.deepEqual(response.headers.getSetCookie(), cookies);
  assert.equal(response.headers.get('Cache-Control'), 'private, no-store');
  assert.deepEqual(await response.json(), { user: changedUser });
});

test('email change completion reports an ambiguous network outcome without resubmitting', async (t) => {
  const id = '019ded7f-4be3-7168-8953-b64109326083';
  const fetch = t.mock.method(globalThis, 'fetch', async () => {
    throw new TypeError('network disconnected');
  });
  assert.deepEqual(await completeEmailChange(id), {
    ok: false,
    code: 'request_failed',
    uncertain: true,
  });
  assert.equal(fetch.mock.callCount(), 1);
});

test('invalid usernames do not enter the one-time rename confirmation', async () => {
  // Given: a user editing a username outside the allowed format.
  const controller = createProfileController({ ...user, profile_confirmation_required: false });
  controller.username = 'Invalid Name';
  // When: the rename is submitted.
  const saved = await controller.submit('username');
  // Then: validation stays on the username and no irreversible-action confirmation opens.
  assert.equal(saved, false);
  assert.equal(controller.confirming, false);
  assert.ok(controller.fieldErrors.username);
});

test('username conflicts produce field feedback without a generic form failure', async () => {
  // Given: the server rejects a claimed username.
  const original = globalThis.fetch;
  globalThis.fetch = async () => Response.json({ code: 'username_taken' }, { status: 409 });
  const controller = createProfileController(user);
  try {
    // When: the profile is confirmed.
    const saved = await controller.submit('confirm');
    // Then: only the username needs correction.
    assert.equal(saved, false);
    assert.ok(controller.fieldErrors.username);
    assert.equal(controller.error, '');
    assert.equal(controller.uncertain, false);
  } finally {
    globalThis.fetch = original;
  }
});

test('session and pending change never hydrate full or malformed account email', () => {
  for (const [input, expected] of [
    ['reader@example.test', 'r***@example.test'],
    ['r***@example.test', 'r***@example.test'],
    ['x@example.test', '***@example.test'],
    ['***@example.test', '***@example.test'],
    ['invalid', '***'],
    ['reader@example.test/private', '***'],
    ['reader@example.test?token=abc', '***'],
    ['reader@-example.test', '***'],
    ['reader@example..test', '***'],
    ['reader..name@example.test', '***'],
    ['https://reader@example.test', '***'],
    ['reader@example.test@other.test', '***'],
    ['reader@example.test\n', '***'],
    ['re\u0000ader@example.test', '***'],
    ['陌生人@example.test', '陌***@example.test'],
  ] as const) {
    assert.equal(parseSessionResponse({ user: { ...user, email: input } })?.email, expected);
    assert.equal(
      parseEmailChangeStatus({
        sites: [],
        request: {
          id: '019ded7f-4be3-7168-8953-b64109326083',
          new_email: input,
          expires_at: '2026-10-01T01:00:00Z',
          old_verified: true,
          new_verified: false,
        },
      })?.request?.new_email,
      expected,
    );
  }
});
