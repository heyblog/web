import assert from 'node:assert/strict';
import { test } from 'node:test';

import { resolveTarget } from '../src/dns.ts';

const host = 'blog.example.com';
const type = 'application/dns-message';
const v4 = [1, 1, 1, 1];
const v6 = [38, 6, 71, 0, 71, 0, 0, 0, 0, 0, 0, 0, 0, 0, 17, 17];
function record(data: number[], rrType: number, owner = 12) {
  return [192, owner, 0, rrType, 0, 1, 0, 0, 0, 60, 0, data.length, ...data];
}
function response(data: number[]) {
  return new Response(Uint8Array.from(data), { headers: { 'content-type': type } });
}
function mock(
  reply: (queryType: number, question: number[]) => number[][],
  code = 0,
  calls: string[] = [],
): typeof fetch {
  return async (input, init) => {
    assert.equal(init?.method, 'POST');
    assert.equal(init.redirect, 'manual');
    assert.equal(init.credentials, 'omit');
    assert.deepEqual(init.headers, { Accept: type, 'Content-Type': type });
    assert.ok(init.body instanceof Uint8Array);
    const question = [...init.body];
    const rrType = init.body[init.body.length - 3];
    assert.ok(rrType === 1 || rrType === 28);
    assert.equal(String.fromCharCode(...question.slice(12, -4)), '\x04blog\x07example\x03com\x00');
    calls.push(String(input));
    const records = reply(rrType, question);
    question[2] = 129;
    question[3] = 128 + code;
    question[7] = records.length;
    return response([...question, ...records.flat()]);
  };
}

test('each platform asks its own resolver for A and AAAA and validates compressed aliases', async () => {
  for (const platform of ['CF', 'EO'] as const) {
    const calls: string[] = [];
    const lookup = mock(
      (t, q) => [
        record([3, 99, 100, 110, 192, 17], 5),
        record(t === 1 ? v4 : v6, t, q.length + 12),
      ],
      0,
      calls,
    );
    assert.deepEqual(await resolveTarget('Blog.Example.COM.', platform, undefined, lookup), {
      ip: '1.1.1.1',
    });
    const url =
      platform === 'CF' ? 'https://cloudflare-dns.com/dns-query' : 'https://doh.pub/dns-query';
    assert.deepEqual(calls, [url, url]);
  }
  const ipv6Only = mock((t) => (t === 1 ? [] : [record(v6, t)]));
  assert.deepEqual(await resolveTarget(host, 'EO', undefined, ipv6Only), {
    ip: '2606:4700:4700:0:0:0:0:1111',
  });
});

test('literals and forbidden or malformed names never invoke DNS', async () => {
  let calls = 0;
  const noFetch: typeof fetch = async () => {
    calls++;
    throw new Error();
  };
  for (const name of [
    '127.0.0.1',
    '127.1',
    '001.1.1.1',
    '0x7f.0.0.1',
    '192.168.1.2',
    '198.18.0.1',
    '[::1]',
    '[2001::1]',
    '[::ffff:7f00:1]',
    '2001:4860:zzz',
    'localhost.',
    'foo.LOCALHOST',
    'foo.local.',
    'home.arpa',
    'bad..example.com',
    'x.com/path',
    'alice@host.com',
  ]) {
    assert.deepEqual(
      await resolveTarget(name, 'EO', undefined, noFetch),
      { error: 'dns_nonpublic' },
      name,
    );
  }
  assert.deepEqual(await resolveTarget('1.1.1.1', 'CF', undefined, noFetch), { ip: '1.1.1.1' });
  assert.deepEqual(await resolveTarget('[2606:4700:4700::1111]', 'CF', undefined, noFetch), {
    ip: '2606:4700:4700::1111',
  });
  assert.equal(calls, 0);
});

test('any private, mapped or fake result blocks dispatch for the entire host', async () => {
  for (const bad of [
    [10, 1, 2, 3],
    [198, 19, 0, 1],
    [...Array<number>(10).fill(0), 255, 255, 127, 0, 0, 1],
    [252, ...Array<number>(15).fill(0)],
  ]) {
    const lookup = mock((t) => {
      const answers = [record(t === 1 ? v4 : v6, t)];
      if (bad.length === (t === 1 ? 4 : 16)) answers.push(record(bad, t));
      return answers;
    });
    assert.deepEqual(await resolveTarget(host, 'CF', undefined, lookup), {
      error: 'dns_nonpublic',
    });
  }
});

test('only conclusive absence of both address families is a DNS miss', async () => {
  for (const code of [0, 3]) {
    assert.deepEqual(
      await resolveTarget(
        host,
        'CF',
        undefined,
        mock(() => [], code),
      ),
      { error: 'dns_not_found' },
    );
  }
  const malformed: (typeof fetch)[] = [
    mock(() => [], 2),
    mock((t) => [record([1], t)]),
    mock((t) => [record(t === 1 ? v4 : v6, t, 250)]),
    mock((t, q) => {
      q[13] = 100;
      return [];
    }),
    mock((t, q) => {
      if (t === 28) q[4] = 1;
      return t === 28 ? [] : [record(v4, t)];
    }),
    async () => new Response('redirect', { status: 302 }),
    async () => new Response('network', { status: 500 }),
    async () => response(Array<number>(65536).fill(0)),
  ];
  for (const lookup of malformed) {
    const result = await resolveTarget(host, 'EO', undefined, lookup);
    assert.ok('error' in result && result.error === 'resolver');
    assert.ok(result.dnsStage === 'http' || result.dnsStage === 'format');
  }
});

test('network timeouts and cancellation bound both DNS requests', async () => {
  assert.deepEqual(
    await resolveTarget(host, 'CF', undefined, async () => {
      throw new DOMException('timeout', 'TimeoutError');
    }),
    { error: 'dns_timeout' },
  );
  const controller = new AbortController();
  const signals: AbortSignal[] = [];
  const pending = resolveTarget(host, 'EO', controller.signal, async (_, init) => {
    if (init?.signal) signals.push(init.signal);
    return new Promise<Response>(() => {});
  });
  controller.abort();
  assert.deepEqual(await pending, { error: 'dns_timeout' });
  assert.equal(signals.length, 2);
  assert.ok(signals.every((signal) => signal.aborted));
});

test('EO reads mixed ArrayBuffer and offset view chunks without including adjacent bytes', async () => {
  const send = mock((t) => [record(t === 1 ? v4 : v6, t)]);
  const result = await resolveTarget(host, 'EO', undefined, async (url, init) => {
    const data = await (await send(url, init)).arrayBuffer();
    return new Response(
      new ReadableStream({
        start(c) {
          c.enqueue(data.slice(0, 3));
          c.enqueue(new DataView(data, 3, 10));
          c.enqueue(new Uint8Array(data, 13));
          c.close();
        },
      }),
      { headers: { 'Content-Type': type } },
    );
  });
  assert.deepEqual(result, { ip: '1.1.1.1' });
});

test('resolver diagnostics distinguish request, HTTP, read and inconsistent answers', async () => {
  const scenarios: [string, typeof fetch][] = [
    [
      'request',
      async () => {
        throw new Error('private');
      },
    ],
    ['http', async () => new Response(null, { status: 403 })],
    [
      'read',
      async () =>
        new Response(
          new ReadableStream({
            start(c) {
              c.error(new Error('private'));
            },
          }),
          { headers: { 'Content-Type': type } },
        ),
    ],
    [
      'answer',
      async (url, init) =>
        mock(() => [], init?.body instanceof Uint8Array && init.body.at(-3) === 1 ? 3 : 0)(
          url,
          init,
        ),
    ],
  ];
  for (const [dnsStage, send] of scenarios)
    assert.deepEqual(await resolveTarget(host, 'EO', undefined, send), {
      error: 'resolver',
      dnsStage,
    });
});
