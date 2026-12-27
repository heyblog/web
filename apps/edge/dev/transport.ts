import * as http from 'node:http';
import * as https from 'node:https';
import { isIP } from 'node:net';

import type { Adapter, EdgeRequest } from '../src/protocol.ts';
import { publicIP } from '../src/target.ts';

import { demoSite, fixture } from './sites.ts';

// Dial the address already resolved and checked for this hop. Keep the
// original HTTP Host and TLS identity. Never delegate redirects to Node.
export function publicRequest(
  request: EdgeRequest,
  init: RequestInit,
  send: (
    options: https.RequestOptions,
    callback: (response: http.IncomingMessage) => void,
  ) => http.ClientRequest = new URL(request.url).protocol === 'https:'
    ? https.request
    : http.request,
): Promise<Response> {
  const url = new URL(request.url);
  const name = url.hostname.replace(/^\[|\]$/gu, '');
  const ip = request.resolvedIP;
  if (!isIP(ip) || !publicIP(ip) || (isIP(name) && name !== ip))
    throw new Error('invalid destination');
  const headers = Object.fromEntries(new Headers(init.headers));
  return new Promise((resolve, reject) => {
    const outgoing = send(
      {
        protocol: url.protocol,
        hostname: ip,
        port: url.port || undefined,
        agent: false,
        servername: isIP(name) ? '' : name,
        method: request.method,
        path: url.pathname + url.search,
        headers: { ...headers, host: url.host, 'accept-encoding': 'identity' },
        signal: init.signal ?? undefined,
      },
      (incoming) => {
        try {
          const status = incoming.statusCode ?? 0;
          const empty = request.method === 'HEAD' || [204, 205, 304].includes(status);
          const responseHeaders = new Headers();
          for (const key of ['location', 'content-type', 'etag', 'last-modified', 'retry-after']) {
            const value = incoming.headers[key];
            if (typeof value === 'string') responseHeaders.set(key, value);
          }
          if (empty) incoming.destroy();
          resolve(
            new Response(
              empty
                ? null
                : new ReadableStream<Uint8Array>({
                    start(controller) {
                      incoming.on('error', (error) => controller.error(error));
                      incoming.on('end', () => controller.close());
                      incoming.on('data', (chunk: Buffer) => {
                        controller.enqueue(chunk);
                        if (!controller.desiredSize || controller.desiredSize < 0) incoming.pause();
                      });
                    },
                    pull() {
                      incoming.resume();
                    },
                    cancel() {
                      incoming.destroy();
                    },
                  }),
              { status, headers: responseHeaders },
            ),
          );
        } catch (error) {
          incoming.destroy();
          reject(error);
        }
      },
    );
    outgoing.on('error', reject);
    outgoing.end();
  });
}

export function localFetch(
  mode: 'mock' | 'live',
  directory: string,
  node: Record<string, string>,
  send = publicRequest,
): Adapter['fetch'] {
  return async (request, init) => {
    const host = new URL(request.url).hostname;
    const site = demoSite(host);
    if (site) {
      node['transport'] = 'mock';
      return fixture(site, request, init, directory);
    }
    if (mode !== 'live' || host.replace(/\.$/u, '').endsWith('.test')) return null;
    node['transport'] = 'live';
    return send(request, init);
  };
}
