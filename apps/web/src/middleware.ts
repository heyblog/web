import { defineMiddleware } from 'astro:middleware';

import { readSessionUser, SessionUnavailableError } from './application/auth/auth.server';
import { isAccountPage, profileRedirect } from './application/auth/profile-routing';
import { sso } from './application/auth/sso.server';
import { isIndexablePath, listingSeo } from './shared/indexing';
import { endpoints } from './shared/origins.server';
import { stripPrivateUserSearch } from './shared/user-search';

export const onRequest = defineMiddleware(async (context, next) => {
  if (
    context.url.search &&
    (context.request.method === 'GET' || context.request.method === 'HEAD')
  ) {
    const clean = new URL(context.url);
    if (stripPrivateUserSearch(clean)) {
      return new Response(null, {
        status: 302,
        headers: {
          Location: clean.href,
          'Cache-Control': 'private, no-store',
          'Referrer-Policy': 'no-referrer',
        },
      });
    }
  }
  const sessionPage =
    isAccountPage(context.url.pathname) ||
    /^\/(?:complete-profile|login)\/?$/u.test(context.url.pathname);
  const sessionHeaders = new Headers();
  if (sessionPage) {
    sessionHeaders.set('Cache-Control', 'private, no-store');
    sessionHeaders.set('X-Robots-Tag', 'noindex, follow');
    try {
      context.locals.sessionUser = await readSessionUser(context.request, sessionHeaders);
    } catch (error) {
      if (!(error instanceof SessionUnavailableError)) throw error;
      return new Response('暂时无法读取登录状态，请稍后刷新重试。', {
        status: 503,
        headers: {
          'Content-Type': 'text/plain; charset=utf-8',
          'Cache-Control': 'private, no-store',
          'Retry-After': '5',
          'X-Robots-Tag': 'noindex, follow',
        },
      });
    }
    const { isAuth, auth } = endpoints(context.url);
    if (
      isAuth &&
      !context.locals.sessionUser &&
      !['sso', 'error', 'status'].some((param) => context.url.searchParams.has(param)) &&
      context.request.method === 'GET'
    )
      return sso(context.request);
    const location = profileRedirect(context.url, context.locals.sessionUser);
    if (location) {
      sessionHeaders.set('Location', location.startsWith('/login?') ? auth + location : location);
      return new Response(null, { status: 302, headers: sessionHeaders });
    }
  }
  const response = await next();
  if (
    sessionPage ||
    !isIndexablePath(context.url.pathname) ||
    !listingSeo(context.url.pathname, context.url.search).indexable ||
    response.status >= 400
  ) {
    // Native redirects and fetch responses can have immutable headers.
    const indexedResponse = new Response(response.body, response);
    indexedResponse.headers.set('X-Robots-Tag', 'noindex, follow');
    if (sessionPage) {
      indexedResponse.headers.set('Cache-Control', 'private, no-store');
      for (const cookie of sessionHeaders.getSetCookie())
        indexedResponse.headers.append('Set-Cookie', cookie);
    }
    return indexedResponse;
  }
  return response;
});
