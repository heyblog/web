import assert from 'node:assert/strict';
import { once } from 'node:events';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { createServer, request as httpRequest } from 'node:http';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';

import { executor, gateway } from '../dev/server.ts';
import { demoSite } from '../dev/sites.ts';
import { localFetch, publicRequest } from '../dev/transport.ts';
import { execute } from '../src/execute.ts';
import type { EdgeRequest, Platform } from '../src/protocol.ts';

const target = (url: string, platform: Platform = 'CF'): EdgeRequest => ({
  url,
  method: 'GET',
  platform,
  resolvedIP: '93.184.216.34',
  headers: {},
  timeoutMs: 500,
  maxBytes: 65536,
});
const demo = (n: number, path = '/') =>
  `https://blog-${String(n).padStart(2, '0')}.heyblog.test${path}`;
const directory = join(import.meta.dirname, 'nonexistent');
function run(request: EdgeRequest, dir = directory) {
  const node: Record<string, string> = {};
  return execute(request, {
    platform: request.platform,
    node,
    fetch: localFetch('mock', dir, node),
  });
}
test('only the 36 seeded names receive fixtures and mock never dials', async () => {
  for (let i = 1; i <= 36; i++) assert.equal(demoSite(new URL(demo(i)).hostname), i);
  for (const url of [
    demo(0),
    demo(37),
    'https://external-1.heyblog.test/',
    'https://blog-01.heyblog.test.example.org/',
    'https://example.org/',
  ]) {
    const fetch = localFetch('mock', directory, {}, () => assert.fail('unexpected dial'));
    assert.equal(await fetch(target(url), {}), null);
  }
  for (const [n, cf, eo] of [
    [1, 200, 200],
    [9, 0, 200],
    [11, 200, 0],
    [21, 0, 0],
    [12, 403, 403],
    [13, 404, 404],
    [14, 429, 429],
    [15, 500, 500],
  ] as const) {
    assert.equal((await run(target(demo(n)))).status, cf);
    assert.equal((await run(target(demo(n), 'EO'))).status, eo);
  }
  assert.equal((await run({ ...target(demo(7)), timeoutMs: 30 })).error, 'target_timeout');
  assert.equal((await run(target(demo(6)))).headers['location'], '/welcome');
});
test('feed formats, opaque validators and proof files use the demo site only', async (t) => {
  for (const [n, path, content] of [
    [1, '/feed.xml', '<rss'],
    [2, '/feed.xml', '<feed'],
    [15, '/blog/feed.json', 'jsonfeed.org'],
  ] as const) {
    const input = target(demo(n, path));
    const res = await run(input);
    assert.ok(atob(res.body).includes(content));
    const tag = res.headers['etag'];
    assert.ok(tag);
    const cached = await run({ ...input, headers: { 'If-None-Match': tag } });
    assert.equal(cached.status, 304);
    assert.equal(cached.body, '');
  }
  const dir = await mkdtemp(join(tmpdir(), 'heyblog-proof-'));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const file = target(demo(5, '/blog/.well-known/heyblog-site-verification.txt'));
  assert.equal((await run(file, dir)).status, 404);
  const token = 'z'.repeat(43);
  await writeFile(join(dir, 'blog-05.heyblog.test.txt'), token);
  assert.equal(atob((await run(file, dir)).body), token);
  assert.ok(
    atob((await run(target(demo(5, '/blog')), dir)).body).includes(
      `name="heyblog-site-verification" content="${token}"`,
    ),
  );
  assert.equal((await run({ ...file, method: 'HEAD' }, dir)).body, '');
});
test('live transport pins the checked IP, preserves Host and returns one redirect', async (t) => {
  const seen: string[] = [];
  const server = createServer((req, res) => {
    seen.push([req.headers.host, req.url, req.headers.authorization, req.headers.cookie].join('|'));
    res.writeHead(302, { location: '/next' }).end('ok');
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => {
    server.close();
  });
  const addr = server.address();
  assert.ok(addr && typeof addr !== 'string');
  const node: Record<string, string> = {};
  const fetch = localFetch('live', directory, node, (input, init) =>
    publicRequest(input, init, (options, callback) => {
      assert.equal(options.hostname, input.resolvedIP);
      return httpRequest({ ...options, hostname: '127.0.0.1', port: addr.port }, callback);
    }),
  );
  const adapter = { platform: 'CF', node, fetch } as const;
  const result = await execute(target('http://example.org/posts?q=one'), adapter);
  assert.equal(result.status, 302);
  assert.equal(result.headers['location'], '/next');
  assert.equal(atob(result.body), 'ok');
  assert.equal(result.node['transport'], 'live');
  assert.equal((await execute(target(demo(1)), adapter)).node['transport'], 'mock');
  assert.equal((await execute(target(demo(37)), adapter)).error, 'unsafe_target');
  assert.equal(
    (await execute({ ...target('http://example.org/'), resolvedIP: '127.0.0.1' }, adapter)).error,
    'unsafe_target',
  );
  assert.deepEqual(seen, ['example.org|/posts?q=one||']);
});
test('gateway serves proof keys from the external API and Edge traffic from the internal API', async (t) => {
  async function listen(name: string) {
    const server = createServer((req, res) => {
      res.end(name + '/' + String(req.headers['x-heyblog-ingress']));
    });
    t.after(() => {
      server.close();
    });
    server.listen(0, '127.0.0.1');
    await once(server, 'listening');
    const address = server.address();
    assert.ok(address && typeof address !== 'string');
    return 'http://127.0.0.1:' + String(address.port);
  }
  const api = { external: await listen('external'), internal: await listen('internal') };
  for (const [path, method, name] of [
    ['/.well-known/heyblog-proof-jwks.json', 'GET', 'external'],
    ['/.well-known/heyblog-edge-jwks.json', 'GET', 'internal'],
    ['/api/edge/advance', 'POST', 'internal'],
  ] as const) {
    const response = await gateway(
      new Request('https://127.0.0.1' + path, {
        method,
        headers: { 'X-HeyBlog-Ingress': 'spoof' },
      }),
      api,
    );
    assert.equal(await response.text(), name + '/edge-dev');
  }
});

test('gateway rejects unrelated methods and paths and local executors require real authorization', async () => {
  for (const [path, method] of [
    ['/api/web/auth/me', 'GET'],
    ['/api/edge/consume', 'GET'],
    ['/.well-known/heyblog-proof-jwks.json', 'POST'],
    ['/api/edge/challenge?extra', 'POST'],
  ] as const) {
    assert.equal(
      (
        await gateway(new Request('https://127.0.0.1' + path, { method }), {
          internal: 'invalid',
          external: 'invalid',
        })
      ).status,
      404,
    );
  }
  for (const platform of ['CF', 'EO'] as const) {
    const serve = executor(
      platform,
      'https://127.0.0.1:8443/.well-known/heyblog-edge-jwks.json',
      'mock',
      directory,
    );
    assert.equal(
      (await serve(new Request('https://127.0.0.1/v1/execute', { method: 'POST' }))).status,
      401,
    );
  }
});
