import { parseSessionResponse } from '../../api/auth/auth.responses.ts';
import { copySetCookie, readProblemCode, requestAuthAPI } from '../../api/auth/auth.server.ts';
import { endpoints } from '../../shared/origins.server.ts';

import { pageLocation } from './auth.server.ts';
import { loginDestination } from './auth-routing.ts';
import { afterLogin } from './profile-routing.ts';
import { webSignIn } from './sso.server.ts';

type FormAction = Readonly<{
  upstream: `/${string}`;
  body: (form: FormData) => Readonly<Record<string, string>>;
  fallback: string;
  success: string;
}>;

const actions: Readonly<Record<string, FormAction>> = {
  login: {
    upstream: '/api/web/auth/login',
    body: (form) => ({ identifier: field(form, 'identifier'), password: field(form, 'password') }),
    fallback: '/login',
    success: '/dashboard',
  },
  register: {
    upstream: '/api/web/auth/register',
    body: (form) => ({
      username: field(form, 'username'),
      email: field(form, 'email'),
      password: field(form, 'password'),
    }),
    fallback: '/register',
    success: '/verify-email?status=verification-sent',
  },
  'verify-email': {
    upstream: '/api/web/auth/verify-email',
    body: (form) => ({ email: field(form, 'email'), code: field(form, 'code') }),
    fallback: '/verify-email',
    success: '/login?status=verified',
  },
  'resend-verification': {
    upstream: '/api/web/auth/verify-email/resend',
    body: (form) => ({ email: field(form, 'email') }),
    fallback: '/verify-email',
    success: '/verify-email?status=verification-sent',
  },
  'password/forgot': {
    upstream: '/api/web/auth/password/forgot',
    body: (form) => ({ email: field(form, 'email') }),
    fallback: '/forgot-password',
    success: '/forgot-password?status=reset-sent',
  },
  'password/reset': {
    upstream: '/api/web/auth/password/reset',
    body: (form) => ({ token: field(form, 'token'), password: field(form, 'password') }),
    fallback: '/reset-password',
    success: '/login?status=password-reset',
  },
  password: {
    upstream: '/api/web/auth/password',
    body: (form) => ({
      current_password: field(form, 'current_password'),
      next_password: field(form, 'next_password'),
    }),
    fallback: '/dashboard/security',
    success: '/dashboard/security?status=password-updated',
  },
  logout: {
    upstream: '/api/web/auth/logout',
    body: () => ({}),
    fallback: '/login',
    success: '/login',
  },
  'blogsclub/unbind': {
    upstream: '/api/web/auth/blogsclub/unbind',
    body: () => ({}),
    fallback: '/dashboard/security',
    success: '/dashboard/security?status=oauth-updated',
  },
  'github/unbind': {
    upstream: '/api/web/auth/github/unbind',
    body: () => ({}),
    fallback: '/dashboard/security',
    success: '/dashboard/security?status=oauth-updated',
  },
};

function field(form: FormData, name: string): string {
  const value = form.get(name);
  return typeof value === 'string' ? value : '';
}

export async function submitAuthForm(request: Request, path: string): Promise<Response> {
  const action = Object.hasOwn(actions, path) ? actions[path] : undefined;
  if (!action) return new Response('Not Found', { status: 404 });
  const headers = new Headers({ 'Cache-Control': 'private, no-store' });
  const form = await request.formData();
  const next = loginDestination(form.get('next'));

  function redirect(location: string) {
    headers.set('Location', location);
    return new Response(null, { status: 303, headers });
  }

  function formLocation(page: string, error?: string) {
    const url = new URL(page, request.url);
    if (error) url.searchParams.set('error', error);
    if (form.has('next') && path !== 'logout' && url.pathname !== '/dashboard/security')
      url.searchParams.set('next', next);
    if (url.pathname === '/verify-email') {
      const email = field(form, path === 'login' ? 'identifier' : 'email').trim();
      if (email.includes('@')) url.searchParams.set('email', email);
    }
    if (url.pathname === '/reset-password') {
      const token = field(form, 'token').trim();
      if (token) url.searchParams.set('token', token);
    }
    return url.pathname + url.search;
  }

  const failure = (page: string, code: string) =>
    redirect(pageLocation(request, formLocation(page, code)));
  if (path === 'resend-verification' && !field(form, 'email').trim())
    return failure(action.fallback, 'invalid_email');
  const confirmation = form.get('confirm_password');
  if (
    ['register', 'password/reset', 'password'].includes(path) &&
    confirmation !== null &&
    confirmation !== form.get(path === 'password' ? 'next_password' : 'password')
  )
    return failure(action.fallback, 'password_mismatch');

  const response = await requestAuthAPI(request, action.upstream, {
    method: 'POST',
    body: action.body(form),
  });
  if (!response.ok) {
    const code = await readProblemCode(response);
    const verify =
      (path === 'register' && code === 'mail_unavailable') ||
      (path === 'login' && code === 'email_not_verified');
    return failure(verify ? '/verify-email' : action.fallback, code);
  }
  let location = formLocation(action.success);
  if (path === 'login') {
    const user = parseSessionResponse(await response.json().catch(() => null));
    if (!user) return failure('/login', 'request_failed');
    const { isAuth } = endpoints(new URL(request.url));
    location = isAuth ? webSignIn(next, 'continue') : afterLogin(next, user);
  }
  if (path === 'logout') location = '/auth/sso/continue?logout=1';
  copySetCookie(response, headers);
  return redirect(location);
}
