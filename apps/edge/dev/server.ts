import { once } from 'node:events';
import type { IncomingMessage, ServerResponse } from 'node:http';
import { createServer } from 'node:https';

import { createApp } from '../src/app.ts';
import { edgeAuth } from '../src/auth.ts';
import { resolveTarget } from '../src/dns.ts';
import type { Platform } from '../src/protocol.ts';

import { demoSite } from './sites.ts';
import { localFetch } from './transport.ts';

const host = '127.0.0.1';
const proofKeys = '/.well-known/heyblog-proof-jwks.json';
const routes = new Map([
  ['/.well-known/heyblog-edge-jwks.json', 'GET'],
  [proofKeys, 'GET'],
  ['/api/edge/challenge', 'POST'],
  ['/api/edge/consume', 'POST'],
  ['/api/edge/advance', 'POST'],
]);

export async function gateway(request: Request, api: Settings['api']) {
  const { pathname, search } = new URL(request.url);
  if (search || routes.get(pathname) !== request.method) return new Response(null, { status: 404 });
  const headers = new Headers();
  for (const key of ['if-none-match', 'content-type', 'accept']) {
    const value = request.headers.get(key);
    if (value) headers.set(key, value);
  }
  headers.set('X-HeyBlog-Ingress', 'edge-dev');
  const origin = pathname === proofKeys ? api.external : api.internal;
  const upstream = await fetch(origin + pathname, {
    method: request.method,
    headers,
    body: request.method === 'POST' ? await request.arrayBuffer() : null,
    signal: AbortSignal.any([
      request.signal,
      AbortSignal.timeout(pathname === '/api/edge/advance' ? 9000 : 4000),
    ]),
    redirect: 'error',
  });
  const outgoing = new Headers();
  for (const name of [
    'content-type',
    'etag',
    'cache-control',
    'retry-after',
    'x-heyblog-continuation',
  ]) {
    const value = upstream.headers.get(name);
    if (value) outgoing.set(name, value);
  }
  return new Response(upstream.body, { status: upstream.status, headers: outgoing });
}

type Handler = (request: Request) => Promise<Response> | Response;
export function executor(
  platform: Platform,
  jwks: string,
  mode: 'mock' | 'live',
  directory: string,
): Handler {
  const auth = edgeAuth()(jwks);
  if (!auth) throw new Error('Invalid local JWKS origin');
  return (request) => {
    const node: Record<string, string> = {};
    return createApp({
      platform,
      auth,
      node,
      resolve: async (host, p, signal) => {
        if (demoSite(host)) return { ip: '93.184.216.34' };
        if (mode === 'mock' || host.endsWith('.test')) return { error: 'dns_nonpublic' };
        return resolveTarget(host, p, signal);
      },
      fetch: localFetch(mode, directory, node),
    }).fetch(request);
  };
}

async function serve(req: IncomingMessage, res: ServerResponse, port: number, handler: Handler) {
  const controller = new AbortController();
  res.once('close', () => controller.abort());
  const path = req.url ?? '';
  const authority = `${host}:${port}`;
  if (
    req.headers.host !== authority ||
    !/^\/[a-z0-9./-]+$/u.test(path) ||
    !['GET', 'POST'].includes(req.method ?? '') ||
    new URL('https://' + authority + path).pathname !== path
  ) {
    res.writeHead(404).end();
    return;
  }
  const chunks: Buffer[] = [];
  let size = 0;
  for await (const chunk of req) {
    if (!Buffer.isBuffer(chunk)) throw new Error('invalid body');
    size += chunk.length;
    if (size > 256 * 1024) {
      res.writeHead(413, { 'Cache-Control': 'no-store' }).end();
      return;
    }
    chunks.push(chunk);
  }
  const headers = new Headers();
  for (const key of [
    'content-type',
    'content-length',
    'authorization',
    'if-none-match',
    'accept',
  ]) {
    const value = req.headers[key];
    if (typeof value === 'string') headers.set(key, value);
  }
  if (req.method === 'POST') headers.set('content-length', String(size));
  const response = await handler(
    new Request(`https://${authority}${path}`, {
      method: req.method ?? 'GET',
      headers,
      body: req.method === 'POST' ? Buffer.concat(chunks) : null,
      signal: controller.signal,
    }),
  );
  res.writeHead(response.status, Object.fromEntries(response.headers));
  res.end(Buffer.from(await response.arrayBuffer()));
}

export type Settings = {
  mode: 'mock' | 'live';
  api: { external: string; internal: string };
  ports: { api: number; CF: number; EO: number };
  directory: string;
  key: string;
  cert: string;
};
export async function start(settings: Settings) {
  const { ports, mode, api, directory, key, cert } = settings;
  const jwks = `https://${host}:${ports.api}/.well-known/heyblog-edge-jwks.json`;
  const servers = (
    [
      ['api', (req: Request) => gateway(req, api)],
      ['CF', executor('CF', jwks, mode, directory)],
      ['EO', executor('EO', jwks, mode, directory)],
    ] as const
  ).map(([name, handler]) => {
    const port = ports[name];
    const server = createServer(
      { key, cert, requestTimeout: 10000, headersTimeout: 5000 },
      (req, res) => {
        void serve(req, res, port, handler).catch(() => {
          if (!res.headersSent) res.writeHead(502, { 'Cache-Control': 'no-store' });
          res.end();
        });
      },
    );
    return { server, port };
  });
  const stop = () => {
    for (const { server } of servers) {
      server.close();
      server.closeAllConnections();
    }
  };
  try {
    for (const { server, port } of servers) {
      server.listen(port, host);
      await once(server, 'listening');
    }
    return stop;
  } catch (error) {
    stop();
    throw error;
  }
}
