import assert from 'node:assert/strict';
import { test } from 'node:test';

import { edgeAuth } from '../src/auth.ts';
import { executeChain } from '../src/chain.ts';
import { execute } from '../src/execute.ts';
import type { Adapter, EdgeRequest } from '../src/protocol.ts';

import { edgeURL, endpoint } from './fixtures.ts';

const request: EdgeRequest = {
  url: 'https://example.com/',
  method: 'GET',
  platform: 'CF',
  headers: {},
  statusOnly: true,
  maxBytes: 1024,
  timeoutMs: 2000,
  resolvedIP: '1.1.1.1',
};
function adapter(response: Response): Adapter {
  return { platform: 'CF', node: {}, fetch: async () => response };
}
const html = { 'Content-Type': 'text/html; charset=utf-8' };

test('action headers confirm a challenge without returning body or cookies', async () => {
  for (const [name, value, provider, status] of [
    ['cf-mitigated', 'challenge', 'cloudflare', 503],
    ['x-amzn-waf-action', 'captcha', 'aws', 405],
    ['x-amzn-waf-action', 'challenge', 'aws', 202],
    ['x-vercel-mitigated', 'challenge', 'vercel', 429],
  ] as const) {
    const response = new Response('private', {
      status,
      headers: { [name]: value, 'set-cookie': 'private' },
    });
    const result = await execute(request, adapter(response));
    assert.deepEqual(result.mitigation, { provider, confidence: 'confirmed' });
    assert.equal(result.status, status);
    assert.ok(!JSON.stringify(result).includes('private'));
  }
});

test('HTML heuristics require a combination of page features and remain tentative', async () => {
  for (const [page, expected] of [
    [
      '<title>Just a moment...</title><script src="/cdn-cgi/challenge-platform/a"></script>',
      'cloudflare',
    ],
    [
      '<title>Human verification</title><script src="https://test.awswaf.com/challenge.js"></script>',
      'aws',
    ],
    ['<script>document.cookie="acw_sc__v2=...";location.reload()</script>', 'aliyun'],
    ['<title>Vercel Security Checkpoint</title><script type="module"></script>', 'vercel'],
    ['<title>安全验证</title><form id="captcha">', 'generic'],
    [
      '<title>Newsletter</title><div class="cf-turnstile"></div><script src="/captcha.js"></script>',
      undefined,
    ],
    ['<title>Just a moment...</title>', undefined],
    ['<p>How to troubleshoot a challenge</p>', undefined],
    [' '.repeat(16384) + '<title>安全验证</title><form id="captcha">', undefined],
  ] as const) {
    const response = new Response(page, { headers: html });
    const result = await execute(request, adapter(response));
    assert.deepEqual(
      result.mitigation,
      expected ? { provider: expected, confidence: 'suspected' } : undefined,
    );
    assert.equal(result.body, '');
    assert.equal(response.body?.locked, false);
  }
});

test('a suspected 302 JS challenge stops before redirect authorization', async () => {
  let advances = 0;
  const auth = edgeAuth(async () => {
    advances++;
    throw new Error('unexpected advance');
  })(edgeURL);
  const response = new Response(
    '<script>document.cookie="private";location.replace("/private")</script>',
    {
      status: 302,
      headers: { ...html, location: '/private', 'eo-log-uuid': 'private' },
    },
  );
  const result = await executeChain(
    { ...request, maxRedirects: 3 },
    {
      ...adapter(response),
      auth,
      resolve: async () => ({ ip: '1.1.1.1' }),
    },
    endpoint,
    'continuation',
  );
  assert.equal(advances, 0);
  assert.deepEqual(result.mitigation, { provider: 'edgeone', confidence: 'suspected' });
  assert.equal(result.status, 302);
  assert.ok(!JSON.stringify(result).includes('private'));
});

test('sample is bounded by one second and remaining budget even with stalled cancel', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout', 'Date'] });
  for (const timeoutMs of [2000, 50]) {
    let cancelled = false;
    let start!: () => void;
    const started = new Promise<void>((resolve) => {
      start = resolve;
    });
    const response = new Response(
      new ReadableStream({
        pull() {
          start();
        },
        cancel() {
          cancelled = true;
          return new Promise<void>(() => {});
        },
      }),
      { status: 503, headers: html },
    );
    const op = execute({ ...request, timeoutMs }, adapter(response));
    await started;
    t.mock.timers.tick(Math.min(1000, timeoutMs));
    const result = await op;
    assert.equal(result.status, 503);
    assert.equal(result.error, undefined);
    assert.equal(response.body?.locked, false);
    assert.equal(cancelled, true);
  }
});

test('HEAD and non-HTML skip sampling while content requests preserve the body', async () => {
  const page = '<title>人机验证</title><form id="captcha">';
  const head = await execute(
    { ...request, method: 'HEAD' },
    adapter(new Response(page, { headers: html })),
  );
  assert.equal(head.mitigation, undefined);
  const other = await execute(request, adapter(new Response(page)));
  assert.equal(other.mitigation, undefined);
  const content = await execute(
    { ...request, statusOnly: false },
    adapter(new Response(page, { headers: html })),
  );
  assert.equal(content.mitigation, undefined);
  assert.equal(Buffer.from(content.body, 'base64').toString(), page);
});
