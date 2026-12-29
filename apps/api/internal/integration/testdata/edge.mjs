// Run the Hono executor and both key providers unchanged. Only the fixture API
// is reachable. The target is a local function and never issues network I/O.
import { createServer } from 'node:http';
import { createApp } from '../../../../edge/src/app.ts';
import { edgeAuth } from '../../../../edge/src/auth.ts';
import { createProofVerifier } from '../../../../edge/src/proof.ts';

const api = 'https://api.example.test';
const port = process.argv[2];
if (!/^\d+$/u.test(port)) throw new Error('Expected local API port');
const nativeFetch = globalThis.fetch;
globalThis.fetch = (input, init) => {
  const url = new URL(input);
  if (url.origin !== api) throw new Error('Unexpected origin');
  return nativeFetch('http://127.0.0.1:' + port + url.pathname, { ...init, redirect: 'error' });
};

const used = new Set();
const failed = new Set();
const verify = createProofVerifier(api + '/.well-known/heyblog-proof-jwks.json', async (id) => {
  if (used.has(id)) return false;
  used.add(id);
  return true;
});
const apps = new Map(
  ['CF', 'EO'].map((platform) => [
    platform,
    createApp({
      platform,
      node: {},
      resolve: async (host) =>
        /^blog-\d+\.example\.test$/u.test(host) ? { ip: '93.184.216.34' } : { error: 'dns_nonpublic' },
      auth: edgeAuth()(api + '/.well-known/heyblog-edge-jwks.json'),
      async fetch({ method, url }, { headers, signal }) {
        const token = headers.get('X-Heyblog-Proof');
        const result = await verify(token, { platform, method, url, purpose: 'monitor' });
        if (!result.ok) return new Response(null, { status: 403 });
        const path = new URL(url).pathname;
        if (path === '/redirect') {
          return new Response(null, { status: 302, headers: { location: '/final' } });
        }
        if ((path === '/timeout' || path === '/retry') && !failed.has(platform + url)) {
          failed.add(platform + url);
          if (path === '/retry') return new Response(null, { status: 502 });
          signal.throwIfAborted();
          await new Promise((_, reject) => {
            signal.addEventListener('abort', () => reject(new Error('target timeout')), {
              once: true,
            });
          });
        }
        return new Response(null, { status: 200 });
      },
    }),
  ]),
);

const server = createServer(async (req, res) => {
  try {
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    const body = Buffer.concat(chunks);
    const platform = req.url === '/v1/execute' ? JSON.parse(body).platform : (req.headers['x-fixture-platform'] ?? 'CF');
    const response = await apps.get(platform).request('https://edge.example.test' + req.url, {
      method: req.method,
      headers: req.headers,
      body: body.length ? body : undefined,
    });
    res.writeHead(response.status, Object.fromEntries(response.headers));
    res.end(Buffer.from(await response.arrayBuffer()));
  } catch {
    res.writeHead(500).end();
  }
});
server.listen(0, '127.0.0.1', () => process.stdout.write(String(server.address().port) + '\n'));
process.stdin.resume();
process.stdin.on('end', () => server.close());
