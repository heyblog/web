import { once } from 'node:events';
import { createServer, type IncomingMessage, type ServerResponse } from 'node:http';

import { authPort, origins } from '../../shared/origins.server.ts';
import { stripPrivateUserSearch } from '../../shared/user-search.ts';

const authPage = /^\/(?:login|register|verify-email|forgot-password|reset-password)\/?$/u;
const authForm =
  /^\/api\/web\/auth\/(?:login|register|verify-email|resend-verification|password\/(?:forgot|reset))$/u;
const oauthStart = /^\/api\/web\/auth\/(?:github|blogsclub)\/start$/u;
const oauthCallback = /^\/auth\/(?:github|blogsclub)\/callback\/?$/u;
const authAsset =
  /^\/(?:_astro\/[\w./-]+|favicon\.(?:png|svg|ico)|theme-init\.js|icons\/[\w.-]+)$/u;
const devAsset = /^\/(?:@|src\/|node_modules\/|\.astro\/|__vite)/u;

// The listener chooses the audience before Astro or static file handling. Never
// let forwarded host/protocol headers switch a request to the other audience.
export function acceptRequest(req: IncomingMessage, res: ServerResponse, dev = false) {
  const port = req.socket.localPort;
  const auth = port === authPort;
  const audience = auth ? 'auth' : 'web';
  const prod = req.headers.host === new URL(origins.public[audience]).host;
  const local = req.headers.host === '127.0.0.1:' + port;
  const reject = (status = 404) => {
    res.writeHead(status, { 'Cache-Control': 'private, no-store' });
    res.end();
    return false;
  };
  if (!prod && !local) return reject(421);
  delete req.headers['x-forwarded-host'];
  delete req.headers['x-forwarded-port'];
  delete req.headers.forwarded;
  req.headers['x-forwarded-proto'] = prod ? 'https' : 'http';
  const hosts = prod ? origins.public : origins.local;
  const raw = req.url ?? '';
  const url = URL.parse(raw, hosts[audience]);
  if (
    !url ||
    !raw.startsWith('/') ||
    raw.startsWith('//') ||
    raw.includes('\\') ||
    url.origin !== hosts[audience]
  )
    return reject(400);
  const path = url.pathname;
  if (
    (path.startsWith('/auth/') || path.startsWith('/api/web/auth/')) &&
    (path.includes('%') || path.includes('//'))
  )
    return reject(400);
  if (path === '/healthz') {
    res.writeHead(204);
    res.end();
    return false;
  }
  const read = req.method === 'GET' || req.method === 'HEAD';
  const redirect = (location: string) => {
    if (!read) return reject();
    res.writeHead(302, {
      Location: location,
      'Cache-Control': 'private, no-store',
      'Referrer-Policy': 'no-referrer',
      'X-Robots-Tag': 'noindex, nofollow',
    });
    res.end();
    return false;
  };
  if (auth && path === '/') return redirect('/login');
  if (authPage.test(path) && !auth) {
    stripPrivateUserSearch(url);
    return redirect(hosts.auth + path + url.search);
  }
  if (oauthCallback.test(path)) {
    const state = url.searchParams.getAll('state');
    if (state.length !== 1 || !/^[aw]_[A-Za-z0-9_-]{32}$/u.test(state[0])) return reject(400);
    const web = state[0]?.startsWith('w_');
    if (auth && web) return redirect(hosts.web + path + url.search);
    if (!auth && !web) return reject();
  } else if (oauthStart.test(path)) {
    const intent = url.searchParams.getAll('intent');
    if (intent.length > 1 || auth !== ((intent[0] || 'login') === 'login')) return reject();
  } else if (authForm.test(path)) {
    if (!auth) return reject();
  } else if (
    auth &&
    !authPage.test(path) &&
    path !== '/auth/popup' &&
    path !== '/api/web/auth/logout' &&
    !path.startsWith('/auth/sso/') &&
    !authAsset.test(path) &&
    !(dev && devAsset.test(path))
  ) {
    if (/^\/(?:about|site|blog|announcements|members|graph|dashboard)(?:\/|$)/u.test(path))
      return redirect(hosts.web + path + url.search);
    return reject();
  }
  if (req.headers.cookie) {
    const cookies = req.headers.cookie
      .split(';')
      .map((pair) => pair.trim())
      .filter((pair) => {
        if (/^(?:__Host-)?heyblog_sso_/u.test(pair)) return path === '/auth/sso/callback';
        return auth
          ? !/^heyblog_(?:access_token=|refresh_token=|oauth_)/u.test(pair)
          : !pair.startsWith('heyblog_auth_');
      })
      .map((pair) =>
        auth
          ? pair.replace(/^heyblog_auth_(?=access_token=|refresh_token=|oauth_)/u, 'heyblog_')
          : pair,
      );
    if (cookies.length) req.headers.cookie = cookies.join('; ');
    else delete req.headers.cookie;
  }
  return true;
}

export async function listen(
  handler: (req: IncomingMessage, res: ServerResponse) => void,
  host: string,
  port: number,
) {
  const server = createServer(handler);
  server.listen(port, host);
  await once(server, 'listening');
  return server;
}
