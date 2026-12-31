import { createHash, randomBytes } from 'node:crypto';

import { parseSessionResponse } from '../../api/auth/auth.responses.ts';
import { applySessionRotation, requestAuthAPI } from '../../api/auth/auth.server.ts';
import { endpoints } from '../../shared/origins.server.ts';

import { readSessionUser, SessionUnavailableError } from './auth.server.ts';
import { loginDestination, loginLocation } from './auth-routing.ts';
import { afterLogin } from './profile-routing.ts';

const token = /^[a-zA-Z0-9_-]{43}$/u;
const random = () => randomBytes(32).toString('base64url');

function destination(input: string | null) {
  const path = loginDestination(input);
  return path.length > 1800 ||
    /^\/(?:api|auth|register|verify-email|reset-password|forgot-password)(?:[/?#]|$)/u.test(path)
    ? '/dashboard'
    : path;
}

export function webSignIn(next: string, step: 'start' | 'continue' = 'start') {
  return '/auth/sso/' + step + '?next=' + encodeURIComponent(destination(next));
}

export async function sso(request: Request) {
  const url = new URL(request.url);
  const { auth, web, isAuth } = endpoints(url);
  const other = isAuth ? web : auth;
  const headers = new Headers({
    'Cache-Control': 'private, no-store',
    'Referrer-Policy': 'no-referrer',
    'X-Robots-Tag': 'noindex, nofollow',
  });
  const fail = (status = 400) =>
    new Response(
      status === 400 ? '登录请求已失效，请重新登录。' : '登录服务暂时不可用，请稍后重试。',
      { status, headers },
    );
  const redirect = (location: string) => {
    headers.set('Location', location);
    return new Response(null, { status: 303, headers });
  };
  const query = url.searchParams;
  const secure = url.protocol === 'https:';
  const name = (state: string) =>
    (secure ? '__Host-' : '') + 'heyblog_sso_' + (isAuth ? 'auth_' : 'web_') + state;
  function cookie(state: string, value: string) {
    headers.append(
      'Set-Cookie',
      name(state) +
        '=' +
        value +
        '; HttpOnly; Path=/; SameSite=Lax; Max-Age=' +
        (value ? '180' : '0') +
        (secure ? '; Secure' : ''),
    );
  }
  if (request.method !== 'GET') return fail();

  if (url.pathname === '/auth/sso/start' || /^\/login\/?$/u.test(url.pathname)) {
    const state = random();
    const verifier = random();
    const next = Buffer.from(destination(query.get('next'))).toString('base64url');
    cookie(state, verifier + '.' + next);
    const challenge = createHash('sha256').update(verifier).digest('base64url');
    return redirect(other + '/auth/sso/authorize?' + new URLSearchParams({ state, challenge }));
  }
  const state = query.get('state') ?? '';
  if (!token.test(state) || query.getAll('state').length !== 1) return fail();
  if (url.pathname === '/auth/sso/authorize') {
    const challenge = query.get('challenge') ?? '';
    if (!token.test(challenge) || query.getAll('challenge').length !== 1) return fail();
    const callback = new URL('/auth/sso/callback', other);
    callback.searchParams.set('state', state);
    let user;
    try {
      user = await readSessionUser(request, headers);
    } catch (error) {
      if (error instanceof SessionUnavailableError) return fail(503);
      throw error;
    }
    if (user) {
      const response = await requestAuthAPI(request, '/api/web/auth/sso/authorize', {
        method: 'POST',
        body: { state, challenge },
      });
      const result: unknown = await response.json().catch(() => null);
      if (
        !response.ok ||
        !result ||
        typeof result !== 'object' ||
        !('code' in result) ||
        typeof result.code !== 'string' ||
        !token.test(result.code)
      )
        return fail(503);
      callback.searchParams.set('code', result.code);
    }
    return redirect(callback.href);
  }
  if (url.pathname !== '/auth/sso/callback') return fail();
  const matches = request.headers
    .get('cookie')
    ?.split(';')
    .map((pair) => pair.trim())
    .filter((pair) => pair.startsWith(name(state) + '='));
  if (matches?.length !== 1) return fail();
  cookie(state, '');
  const [verifier, encoded] = matches[0].slice(name(state).length + 1).split('.');
  if (!token.test(verifier) || !encoded) return fail();
  const next = destination(Buffer.from(encoded, 'base64url').toString());
  if (!query.has('code')) return redirect(auth + loginLocation(next) + '&sso=checked');
  const code = query.get('code') ?? '';
  if (!token.test(code) || query.getAll('code').length !== 1) return fail();
  const response = await requestAuthAPI(request, '/api/web/auth/sso/exchange', {
    method: 'POST',
    body: { code, state, verifier },
  });
  const user = parseSessionResponse(await response.json().catch(() => null));
  if (!response.ok || !user) return fail(response.status >= 500 ? 503 : 400);
  if (!applySessionRotation(request, response, headers)) return fail(503);
  return redirect(web + afterLogin(next, user));
}
