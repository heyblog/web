import { readFile } from 'node:fs/promises';
import { join } from 'node:path';

import type { EdgeRequest } from '../src/protocol.ts';

const sites = new Map<string, number>(
  Array.from(
    { length: 36 },
    (_, i) => [`blog-${String(i + 1).padStart(2, '0')}.heyblog.test`, i + 1] as const,
  ),
);
export function demoSite(host: string) {
  return sites.get(host);
}

function feed(n: number, url: URL) {
  const link = url.origin + '/posts/1';
  const title = `Demo ${n}`;
  if (url.pathname.endsWith('.json'))
    return [
      'application/feed+json',
      JSON.stringify({
        version: 'https://jsonfeed.org/version/1.1',
        title,
        home_page_url: url.origin,
        feed_url: url.href,
        items: [
          {
            id: link,
            url: link,
            title,
            content_text: 'Demo post',
            date_published: '2026-01-01T00:00:00Z',
          },
        ],
      }),
    ] as const;
  if (n % 2 === 0)
    return [
      'application/atom+xml',
      `<feed xmlns="http://www.w3.org/2005/Atom"><title>${title}</title><id>${url.origin}</id><updated>2026-01-01T00:00:00Z</updated><entry><id>${link}</id><link href="${link}"/><title>${title}</title><updated>2026-01-01T00:00:00Z</updated><summary>Demo post</summary></entry></feed>`,
    ] as const;
  return [
    'application/rss+xml',
    `<rss version="2.0"><channel><title>${title}</title><link>${url.origin}</link><description>Demo</description><item><title>${title}</title><link>${link}</link><guid>${link}</guid><pubDate>Thu, 01 Jan 2026 00:00:00 GMT</pubDate></item></channel></rss>`,
  ] as const;
}

// The applicant places the issued token on the fictional site. The API still
// compares the digest and checks ownership, generation and expiry on receipt.
async function proof(directory: string, host: string) {
  try {
    const value = (await readFile(join(directory, host + '.txt'), 'utf8')).trim();
    return /^[\w-]{43}$/u.test(value) ? value : '';
  } catch {
    return '';
  }
}

export async function fixture(
  n: number,
  request: EdgeRequest,
  init: RequestInit,
  directory: string,
): Promise<Response> {
  const url = new URL(request.url);
  const path = url.pathname;
  const body = (text: string) => (request.method === 'HEAD' ? null : text);
  if (path.endsWith('/feed.xml') || path.endsWith('/feed.json')) {
    const [type, content] = feed(n, url);
    const etag = `"demo-${n}-${path.endsWith('.xml') ? 'xml' : 'json'}-1"`;
    const modified = 'Thu, 01 Jan 2026 00:00:00 GMT';
    const headers = new Headers(init.headers);
    const cached = headers.has('if-none-match')
      ? headers.get('if-none-match') === etag
      : headers.get('if-modified-since') === modified;
    return new Response(cached ? null : body(content), {
      status: cached ? 304 : 200,
      headers: { etag, 'Last-Modified': modified, 'Content-Type': type },
    });
  }
  const token = await proof(directory, url.hostname);
  if (path.endsWith('/.well-known/heyblog-site-verification.txt'))
    return new Response(body(token), { status: token ? 200 : 404 });
  if (path === '/timeout' || n === 7) {
    return new Promise((_, reject) => {
      const abort = () => reject(new Error('timeout'));
      if (!init.signal || init.signal.aborted) abort();
      else init.signal.addEventListener('abort', abort, { once: true });
    });
  }
  if (
    (n % 9 === 0 && request.platform === 'CF') ||
    (n % 11 === 0 && request.platform === 'EO') ||
    n === 21
  )
    throw new Error('offline');
  if (path === '/redirect' || (n === 6 && path === '/'))
    return new Response(null, { status: 302, headers: { location: '/welcome' } });
  const status =
    new Map([
      [12, 403],
      [13, 404],
      [14, 429],
      [15, 500],
    ]).get(n) ?? 200;
  const meta = token ? `<meta name="heyblog-site-verification" content="${token}">` : '';
  return new Response(
    body(
      `<!doctype html><html><head>${meta}<title>Demo ${n}</title></head><body>Demo ${n}</body></html>`,
    ),
    {
      status,
      headers: {
        'Content-Type': 'text/html; charset=utf-8',
        ...(status === 429 ? { 'Retry-After': '1' } : {}),
      },
    },
  );
}
