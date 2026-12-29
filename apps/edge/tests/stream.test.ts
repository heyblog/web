import assert from 'node:assert/strict';
import { once } from 'node:events';
import { createServer } from 'node:http';
import { test } from 'node:test';

import { execute } from '../src/execute.ts';
import type { EdgeRequest } from '../src/protocol.ts';

const request: EdgeRequest = {
  url: 'https://example.com/',
  method: 'GET',
  platform: 'CF',
  headers: {},
  maxBytes: 512,
  timeoutMs: 200,
  resolvedIP: '1.1.1.1',
};

test('a maximum size binary response preserves bytes across stream chunks', async () => {
  const payload = Buffer.alloc(4 << 20);
  for (let index = 0; index < payload.length; index++) {
    payload[index] = (index + Math.floor(index / 4096)) & 0xff;
  }
  const result = await execute(
    { ...request, maxBytes: payload.length, timeoutMs: 1000 },
    {
      platform: 'CF',
      token: 'unused-at-execution-boundary',
      node: {},
      fetch: async () =>
        new Response(
          new ReadableStream<Uint8Array>({
            start(controller) {
              controller.enqueue(payload.subarray(0, 3));
              controller.enqueue(payload.subarray(3));
              controller.close();
            },
          }),
        ),
    },
  );
  assert.equal(result.status, 200);
  assert.equal(result.error, undefined);
  assert.ok(Buffer.from(result.body, 'base64').equals(payload));
  assert.equal(result.body.length, Math.ceil(payload.length / 3) * 4);
});

for (const scenario of ['timeout', 'oversized', 'complete'] as const) {
  test(`native response stream releases its reader after ${scenario}`, async (t) => {
    // Given a real HTTP response that stalls, exceeds the limit, or completes.
    const server = createServer((_, response) => {
      response.writeHead(200);
      switch (scenario) {
        case 'timeout':
          response.write('partial');
          break;
        case 'oversized':
          response.write(Buffer.alloc(request.maxBytes + 1));
          break;
        case 'complete':
          response.end('ok');
          break;
      }
    });
    t.after(async () => {
      server.closeAllConnections();
      await new Promise<void>((resolve, reject) => {
        server.close((error) => (error ? reject(error) : resolve()));
      });
    });
    server.listen(0, '127.0.0.1');
    await once(server, 'listening');
    const address = server.address();
    assert.ok(address && typeof address === 'object');
    const responses: Response[] = [];

    // When native Fetch consumes the stream under the executor's real abort signal.
    const result = await execute(request, {
      platform: 'CF',
      token: 'unused-at-execution-boundary',
      node: {},
      fetch: async (_, init) => {
        const response = await fetch(`http://127.0.0.1:${address.port}/`, init);
        responses.push(response);
        return response;
      },
    });

    // Then cleanup releases the reader even when cancelling an errored stream rejects.
    assert.equal(responses.length, 1);
    assert.equal(responses[0]?.body?.locked, false);
    switch (scenario) {
      case 'timeout':
        assert.equal(result.error, 'target_timeout');
        break;
      case 'oversized':
        assert.equal(result.error, 'response_limit');
        break;
      case 'complete':
        assert.equal(result.error, undefined);
        assert.equal(result.status, 200);
        assert.equal(result.body, btoa('ok'));
        break;
    }
  });
}

test('monitor GET keeps the status and redirect without buffering a large body', async () => {
  let cancelled = false;
  const result = await execute(
    { ...request, statusOnly: true },
    {
      platform: 'CF',
      token: 'unused-at-execution-boundary',
      node: {},
      fetch: async () =>
        new Response(
          new ReadableStream({
            start(controller) {
              controller.enqueue(new Uint8Array(request.maxBytes + 1));
            },
            cancel() {
              cancelled = true;
            },
          }),
          { status: 302, headers: { location: '/next' } },
        ),
    },
  );
  assert.equal(result.status, 302);
  assert.equal(result.headers['location'], '/next');
  assert.equal(result.body, '');
  assert.equal(cancelled, true);
});

test('Makers native connection and stream timeouts are target timeouts', async () => {
  for (const code of ['net_exception_connect_timeout', 'net_exception_timeout']) {
    const result = await execute(
      { ...request, platform: 'EO' },
      {
        node: {},
        platform: 'EO',
        fetch: async () => {
          if (code === 'net_exception_connect_timeout') throw new Error(code);
          return new Response(
            new ReadableStream({
              start(controller) {
                controller.error(new Error(code));
              },
            }),
          );
        },
      },
    );
    assert.equal(result.error, 'target_timeout');
  }
});

test('the overall deadline cancels stalled readers even if fetch ignores its signal', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  let cancelled = false;
  let started!: () => void;
  const ready = new Promise<void>((resolve) => {
    started = resolve;
  });
  const result = execute(
    { ...request, platform: 'EO' },
    {
      node: {},
      platform: 'EO',
      fetch: async () =>
        new Response(
          new ReadableStream({
            pull() {
              started();
            },
            cancel() {
              cancelled = true;
            },
          }),
        ),
    },
  );
  await ready;
  t.mock.timers.tick(request.timeoutMs);
  assert.equal((await result).error, 'target_timeout');
  assert.ok(cancelled);
});

test('EO target bodies preserve byte ranges for ArrayBuffers and DataViews', async () => {
  const result = await execute(
    { ...request, platform: 'EO' },
    {
      platform: 'EO',
      node: {},
      fetch: async () =>
        new Response(
          new ReadableStream({
            start(c) {
              c.enqueue(new Uint8Array([1, 2]).buffer);
              c.enqueue(new DataView(new Uint8Array([0, 3, 4, 5]).buffer, 1, 2));
              c.close();
            },
          }),
        ),
    },
  );
  assert.equal(result.body, 'AQIDBA==');
});
