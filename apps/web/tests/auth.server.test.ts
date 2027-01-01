import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';

import { copySetCookie, requestAuthAPI } from '../src/api/auth/auth.server.ts';
import type { SessionUser } from '../src/api/auth/auth.types.ts';
import { oauthAuthorizationURL } from '../src/api/auth/oauth.types.ts';
import { readSessionUser, safeNext } from '../src/application/auth/auth.server.ts';
import { submitAuthForm } from '../src/application/auth/auth-form.server.ts';
import { loginDestination, loginLocation } from '../src/application/auth/auth-routing.ts';
import { confirmationLocation, profileRedirect } from '../src/application/auth/profile-routing.ts';
import { loadUsersPage } from '../src/application/management/users-page.server.ts';

import { systemActor } from './fixtures/managed-users.ts';

const authEnvironment = {
  AUTH_API_BASE_URL: 'http://auth.internal:10006',
  API_AUTH_WEB_TOKEN: 'auth-test-service-token-0123456789abcdef',
  WEB_API_BASE_URL: 'http://api.internal:10106',
  API_WEB_TOKEN: 'test-web-service-token-0123456789abcdef',
};

const session: SessionUser = {
  ...systemActor,
  access_status: 'ACTIVE',
  auth_version: 1,
  avatar_url: null,
  username_changes_remaining: 1,
  profile_confirmation_required: false,
};
const rotated = [
  'heyblog_access_token=new-access; Path=/; HttpOnly; Secure; SameSite=Lax',
  'heyblog_refresh_token=new-refresh; Path=/; HttpOnly; Secure; SameSite=Lax',
];

function sessionResponse(user = session, cookies = rotated) {
  const headers = new Headers();
  for (const cookie of cookies) headers.append('Set-Cookie', cookie);
  return Response.json({ user }, { headers });
}

test('auth API forwards only service credentials and browser cookies', async () => {
  // Given
  Object.assign(process.env, authEnvironment);
  const originalFetch = globalThis.fetch;
  let upstreamRequest: Request | undefined;
  globalThis.fetch = async (input, init) => {
    upstreamRequest = new Request(input, init);
    return new Response(JSON.stringify({ user: { id: 'user-id' } }), {
      headers: [
        ['Content-Type', 'application/json'],
        ['Set-Cookie', 'heyblog_access_token=renewed; Path=/; HttpOnly'],
      ],
    });
  };

  try {
    // When
    const response = await requestAuthAPI(
      new Request('https://web.example.test/api/web/auth/me', {
        headers: { Cookie: 'heyblog_access_token=current', 'X-Real-IP': '203.0.113.10' },
      }),
      '/api/web/auth/me',
    );

    // Then
    assert.equal(upstreamRequest?.url, 'http://auth.internal:10006/api/web/auth/me');
    assert.equal(upstreamRequest?.headers.get('Cookie'), 'heyblog_access_token=current');
    assert.equal(
      upstreamRequest?.headers.get('X-HeyBlog-Web-Token'),
      authEnvironment.API_WEB_TOKEN,
    );
    assert.equal(upstreamRequest?.headers.get('X-Real-IP'), '203.0.113.10');
    assert.equal(upstreamRequest?.headers.get('X-Forwarded-For'), '203.0.113.10');
    assert.deepEqual(response.headers.getSetCookie(), [
      'heyblog_access_token=renewed; Path=/; HttpOnly',
    ]);
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test('auth API gives the GitHub callback a longer timeout', async () => {
  // Given
  Object.assign(process.env, authEnvironment);
  const originalFetch = globalThis.fetch;
  const originalTimeout = AbortSignal.timeout;
  let requestedTimeout: number | undefined;
  globalThis.fetch = async () => new Response(null, { status: 204 });
  AbortSignal.timeout = (milliseconds) => {
    requestedTimeout = milliseconds;
    return originalTimeout(1_000);
  };

  try {
    // When
    await requestAuthAPI(
      new Request('https://web.example.test/auth/github/callback'),
      '/api/web/auth/github/callback?code=code&state=state',
    );

    // Then
    assert.equal(requestedTimeout, 55_000);

    await requestAuthAPI(
      new Request('https://web.example.test/api/web/auth/login'),
      '/api/web/auth/login',
    );
    assert.equal(requestedTimeout, 10_000);

    for (const action of ['review', 'review-draft']) {
      await requestAuthAPI(
        new Request(`https://web.example.test/management/site-audits/audit/${action}`),
        `/management/site-audits/audit/${action}`,
        { method: 'POST', body: {} },
      );
      assert.equal(requestedTimeout, 10_000);
    }
  } finally {
    globalThis.fetch = originalFetch;
    AbortSignal.timeout = originalTimeout;
  }
});

test('OAuth diagnostics correlate requests without including credentials or query values', async () => {
  Object.assign(process.env, authEnvironment);
  const originalFetch = globalThis.fetch;
  const originalInfo = console.info;
  const originalWarn = console.warn;
  const diagnostics: unknown[] = [];
  let fail = false;
  let sentID: string | null = null;
  globalThis.fetch = async (_input, init) => {
    sentID = new Headers(init?.headers).get('X-Request-ID');
    if (fail) throw new Error('private upstream detail');
    return new Response(null, { status: 204, headers: { 'X-Request-ID': sentID ?? '' } });
  };
  console.info = (...values) => {
    diagnostics.push(values);
  };
  console.warn = (...values) => {
    diagnostics.push(values);
  };
  try {
    const request = new Request('https://web.example.test/auth/github/callback?code=private-code', {
      headers: { 'X-Request-ID': 'incoming-request-0123', Cookie: 'private-cookie' },
    });
    const success = await requestAuthAPI(
      request,
      '/api/web/auth/github/callback?code=private-code&state=private-state',
    );
    assert.equal(sentID, 'incoming-request-0123');
    assert.equal(success.headers.get('X-Request-ID'), sentID);
    fail = true;
    const failure = await requestAuthAPI(
      new Request(request.url, { headers: { 'X-Request-ID': 'invalid id' } }),
      '/api/web/auth/github/start',
    );
    assert.match(sentID ?? '', /^[a-f0-9]{32}$/u);
    assert.equal(failure.status, 502);
    assert.equal(failure.headers.get('X-Request-ID'), sentID);
    const problem: unknown = await failure.json();
    assert.ok(problem && typeof problem === 'object' && 'request_id' in problem);
    assert.equal(problem.request_id, sentID);
    const logged = JSON.stringify(diagnostics);
    assert.ok(logged.includes('incoming-request-0123'));
    for (const secret of [
      'private-code',
      'private-state',
      'private-cookie',
      'private upstream detail',
      authEnvironment.API_WEB_TOKEN,
    ])
      assert.ok(!logged.includes(secret));
    assert.equal(diagnostics.length, 2);
  } finally {
    globalThis.fetch = originalFetch;
    console.info = originalInfo;
    console.warn = originalWarn;
  }
});

test('auth transport forwards management throttling headers without exposing upstream diagnostics', async () => {
  Object.assign(process.env, authEnvironment);
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async () =>
    Response.json(
      { code: 'rate_limited' },
      {
        status: 429,
        headers: {
          'Retry-After': '60',
          'RateLimit-Remaining': '0',
          'X-Internal-Debug': 'private',
        },
      },
    );
  try {
    const response = await requestAuthAPI(
      new Request('https://web.example.test/management/tags/data'),
      '/management/taxonomy/tags',
    );
    assert.equal(response.status, 429);
    assert.equal(response.headers.get('Retry-After'), '60');
    assert.equal(response.headers.get('RateLimit-Remaining'), '0');
    assert.equal(response.headers.get('X-Internal-Debug'), null);
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test('session reader treats an unauthorized API response as signed out', async () => {
  // Given
  Object.assign(process.env, authEnvironment);
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async () => new Response(null, { status: 401 });

  try {
    // When
    const user = await readSessionUser(
      new Request('https://web.example.test/dashboard', {
        headers: { Cookie: 'heyblog_access_token=expired' },
      }),
      new Headers(),
    );

    // Then
    assert.equal(user, null);
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test('session reader distinguishes service failure from a signed-out session', async () => {
  Object.assign(process.env, authEnvironment);
  const originalFetch = globalThis.fetch;
  try {
    for (const status of [502, 503]) {
      globalThis.fetch = async () => new Response(null, { status });
      await assert.rejects(
        readSessionUser(
          new Request('https://web.example.test/management', {
            headers: { Cookie: 'heyblog_access_token=current' },
          }),
          new Headers(),
        ),
        { name: 'SessionUnavailableError' },
      );
    }
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test('safeNext accepts only root-relative same-origin paths', () => {
  // Given / When / Then
  assert.equal(safeNext('/dashboard/account'), '/dashboard/account');
  assert.equal(safeNext('//attacker.example/path'), '/dashboard');
  assert.equal(safeNext('https://attacker.example/path'), '/dashboard');
  assert.equal(safeNext('/\\attacker.example/path'), '/dashboard');
  assert.equal(safeNext('/dashboard\n/path'), '/dashboard');
  assert.equal(safeNext('/a/..//attacker.example/path'), '/dashboard');
  assert.equal(safeNext('/%2E%2E//attacker.example/path'), '/dashboard');
});

test('SSR refreshes once after 401 and uses both rotated cookies for the same protected render', async (t) => {
  Object.assign(process.env, authEnvironment);
  const calls: Request[] = [];
  t.mock.method(globalThis, 'fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const call = new Request(input, init);
    calls.push(call);
    switch (new URL(call.url).pathname) {
      case '/api/web/auth/me':
        return new Response(null, { status: 401 });
      case '/api/web/auth/refresh':
        return sessionResponse();
      case '/api/web/management/users':
        return Response.json({ users: [], total: 0, page: 1, page_size: 20 });
      default:
        throw new Error('unexpected request');
    }
  });
  const request = new Request('https://web.example.test/management/users', {
    headers: {
      Cookie:
        'theme=dark; heyblog_refresh_token=old; heyblog_access_token=expired; heyblog_access_token=duplicate',
    },
  });
  const headers = new Headers();
  const actor = await readSessionUser(request, headers);
  assert.deepEqual(actor, session);
  assert.equal((await loadUsersPage(request, actor)).kind, 'ready');
  assert.deepEqual(
    calls.map((call) => [call.method, new URL(call.url).pathname]),
    [
      ['GET', '/api/web/auth/me'],
      ['POST', '/api/web/auth/refresh'],
      ['GET', '/api/web/management/users'],
    ],
  );
  assert.match(calls[1]?.headers.get('Cookie') ?? '', /heyblog_refresh_token=old/u);
  assert.equal(
    calls[2]?.headers.get('Cookie'),
    'theme=dark; heyblog_access_token=new-access; heyblog_refresh_token=new-refresh',
  );
  assert.deepEqual(headers.getSetCookie(), rotated);
});

test('refresh-only sessions resume pending confirmation and preserve the protected query', async (t) => {
  Object.assign(process.env, authEnvironment);
  const calls: Request[] = [];
  t.mock.method(globalThis, 'fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    calls.push(new Request(input, init));
    return sessionResponse({ ...session, profile_confirmation_required: true });
  });
  const request = new Request('https://web.example.test/dashboard/claims?purpose=address', {
    headers: { Cookie: 'heyblog_refresh_token=old' },
  });
  const headers = new Headers();
  const user = await readSessionUser(request, headers);
  assert.equal(
    profileRedirect(new URL(request.url), user),
    '/complete-profile?next=%2Fdashboard%2Fclaims%3Fpurpose%3Daddress',
  );
  assert.deepEqual(headers.getSetCookie(), rotated);
  assert.deepEqual(
    calls.map((call) => call.url),
    [authEnvironment.AUTH_API_BASE_URL + '/api/web/auth/refresh'],
  );
});

test('session recovery never retries an unavailable service or commits an incomplete rotation', async (t) => {
  Object.assign(process.env, authEnvironment);
  let reply = new Response(null, { status: 503 });
  const upstream = t.mock.method(globalThis, 'fetch', async () => reply);
  const read = (cookie: string, headers: Headers) =>
    readSessionUser(
      new Request('https://web.example.test/login', { headers: { cookie } }),
      headers,
    );
  const headers = new Headers();
  assert.equal(await read('theme=dark; other_heyblog_refresh_token=not-a-session', headers), null);
  assert.equal(upstream.mock.callCount(), 0);
  const both = 'heyblog_access_token=old; heyblog_refresh_token=current';
  await assert.rejects(read(both, headers), { name: 'SessionUnavailableError', status: 503 });
  assert.equal(upstream.mock.callCount(), 1);
  reply = sessionResponse(session, []);
  assert.deepEqual(await read(both, headers), session);
  assert.equal(upstream.mock.callCount(), 2);
  const refresh = 'heyblog_refresh_token=current';
  reply = new Response(null, { status: 401 });
  assert.equal(await read(refresh, headers), null);
  for (const response of [
    new Response(null, { status: 503 }),
    sessionResponse(session, rotated.slice(0, 1)),
    new Response('{'),
  ]) {
    reply = response;
    await assert.rejects(read(refresh, headers), { name: 'SessionUnavailableError' });
  }
  assert.equal(upstream.mock.callCount(), 6);
  assert.deepEqual(headers.getSetCookie(), []);
});

function authForm(path: string, fields: Record<string, string>) {
  return submitAuthForm(
    new Request('https://web.example.test/api/web/auth/' + path, {
      method: 'POST',
      body: new URLSearchParams(fields),
    }),
    path,
  );
}

test('failed login, reauthentication and profile confirmation retain the actual safe destination', async (t) => {
  Object.assign(process.env, authEnvironment);
  const next = '/management/users?q=reader&page=2#details';
  const wrapped = confirmationLocation(next);
  assert.equal(loginLocation(wrapped), loginLocation(next));
  assert.equal(loginDestination('/complete-profile?next=%2F%2Fother.test'), '/dashboard');
  let reply = Response.json({ code: 'invalid_credentials' }, { status: 401 });
  t.mock.method(globalThis, 'fetch', async () => reply);
  const fields = { identifier: 'reader', password: 'test-value', next: wrapped };
  const failure = await authForm('login', fields);
  const location = new URL(failure.headers.get('Location') ?? '');
  assert.equal(location.pathname, '/login');
  assert.equal(location.searchParams.get('error'), 'invalid_credentials');
  assert.equal(location.searchParams.get('next'), next);
  assert.equal(failure.headers.get('Cache-Control'), 'private, no-store');
  reply = new Response('invalid');
  const malformed = await authForm('login', fields);
  assert.equal(new URL(malformed.headers.get('Location') ?? '').searchParams.get('next'), next);
  for (const pending of [true, false]) {
    reply = sessionResponse({ ...session, profile_confirmation_required: pending });
    const success = await authForm('login', fields);
    assert.equal(success.status, 303);
    assert.equal(success.headers.get('Location'), pending ? wrapped : next);
    assert.deepEqual(success.headers.getSetCookie(), rotated);
  }
});

test('registration, verification and resend retain next and keep email out of redirects', async (t) => {
  Object.assign(process.env, authEnvironment);
  const next = '/dashboard/sites?view=mine';
  const email = 'new@example.test';
  const calls: Request[] = [];
  let reply = Response.json({ code: 'email_not_verified' }, { status: 403 });
  t.mock.method(globalThis, 'fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    calls.push(new Request(input, init));
    return reply;
  });
  async function submit(path: string, fields: Record<string, string>) {
    const response = await authForm(path, { next, ...fields });
    const url = new URL(response.headers.get('Location') ?? '', 'https://web.example.test');
    assert.equal(url.searchParams.get('next'), next);
    assert.equal(url.searchParams.has('password'), false);
    assert.equal(url.searchParams.has('code'), false);
    return url;
  }
  const login = await submit('login', { identifier: email, password: 'local' });
  assert.equal(login.pathname, '/verify-email');
  assert.equal(login.searchParams.has('email'), false);
  const blank = await submit('resend-verification', { email: '' });
  assert.equal(blank.pathname, '/verify-email');
  assert.equal(blank.searchParams.get('error'), 'invalid_email');
  const mismatch = await submit('register', { email, password: 'one', confirm_password: 'two' });
  assert.equal(mismatch.searchParams.get('error'), 'password_mismatch');
  assert.equal(calls.length, 1);
  reply = new Response(null, { status: 202 });
  const registered = await submit('register', {
    email: 'prior@example.test',
    username: 'new',
    password: 'password',
  });
  assert.equal(registered.pathname, '/verify-email');
  assert.equal(registered.searchParams.has('email'), false);
  for (const failed of [true, false]) {
    reply = failed
      ? Response.json({ code: 'rate_limited' }, { status: 429 })
      : new Response(null, { status: 204 });
    const resent = await submit('resend-verification', { email, code: '123456' });
    assert.equal(resent.pathname, '/verify-email');
    assert.equal(resent.searchParams.has('email'), false);
    assert.equal(
      resent.searchParams.get(failed ? 'error' : 'status'),
      failed ? 'rate_limited' : 'verification-sent',
    );
    assert.deepEqual(await calls.at(-1)?.json(), { email });
    reply = failed
      ? Response.json({ code: 'invalid_verification_code' }, { status: 400 })
      : new Response(null, { status: 204 });
    const verified = await submit('verify-email', { email, code: '123456' });
    assert.equal(verified.pathname, failed ? '/verify-email' : '/login');
    assert.equal(verified.searchParams.has('email'), false);
  }
});

test('copySetCookie preserves multiple upstream cookie headers', () => {
  // Given
  const source = new Response(null, {
    headers: [
      ['Set-Cookie', 'one=1; Path=/'],
      ['Set-Cookie', 'two=2; Path=/'],
    ],
  });
  const target = new Headers();

  // When
  copySetCookie(source, target);

  // Then
  assert.deepEqual(target.getSetCookie(), ['one=1; Path=/', 'two=2; Path=/']);
});

test('OAuth start accepts only the GitHub authorization endpoint', () => {
  assert.equal(
    oauthAuthorizationURL('github', 'https://github.com/login/oauth/authorize?state=state-token'),
    'https://github.com/login/oauth/authorize?state=state-token',
  );
  assert.equal(oauthAuthorizationURL('github', 'https://attacker.example/authorize'), null);
});

test('OAuth entry components avoid prefetching authorization flows', async () => {
  const source = await readFile(
    new URL('../src/components/auth/OAuthButton.svelte', import.meta.url),
    'utf8',
  );
  assert.match(source, /type="button"/u);
  assert.match(source, /data-astro-prefetch="false"/u);
});

test('user management routes share the guarded page loader', async () => {
  const source = await readFile(
    new URL('../src/pages/management/users/index.astro', import.meta.url),
    'utf8',
  );

  assert.match(
    source,
    /import\s*\{[^}]*\bloadUsersPage\b[^}]*\}\s*from\s*['"]@\/application\/management\/users-page\.server['"]/u,
  );
  assert.match(source, /await loadUsersPage\(Astro.request, Astro.locals.sessionUser\)/u);
});

test('email searches are removed before login, profile confirmation and SSO redirects', () => {
  const list = '/management/users?q=editor%40example.test&role=ADMIN';
  const detail = '/management/users/target?returnTo=' + encodeURIComponent(list);
  assert.equal(safeNext(list), '/management/users?role=ADMIN');
  assert.equal(safeNext(detail), '/management/users/target');
  for (const path of [list, detail, loginLocation(detail)]) {
    assert.doesNotMatch(loginLocation(path), /editor/u);
    assert.doesNotMatch(confirmationLocation(path), /editor/u);
    assert.doesNotMatch(loginDestination(path), /editor/u);
  }
  assert.equal(safeNext('/site?q=user%40example.test'), '/site?q=user%40example.test');
});
