import assert from 'node:assert/strict';
import test from 'node:test';

import { requestSiteChecks } from '../src/api/sites/site-checks.browser.ts';

const round = { roundAt: '2026-10-01T12:00:00Z', edgeOne: 'OK', cloudflare: 'FAIL' };

test('site checks preserve the order and distinguish an untested node from an unknown outcome', async () => {
  const signal = new AbortController().signal;
  const rounds = [round, { ...round, edgeOne: 'SKIPPED', cloudflare: 'UNKNOWN' }];
  const result = await requestSiteChecks('A1b2C3d4E', signal, async (input, init) => {
    assert.equal(input, '/api/web/public/site-checks/A1b2C3d4E');
    assert.equal(init?.cache, 'no-store');
    assert.equal(init?.signal, signal);
    assert.equal(new Headers(init?.headers).get('Accept'), 'application/json');
    return Response.json({ rounds });
  });
  assert.deepEqual(result, rounds);
});

test('site checks only accept a successful empty list as empty history', async () => {
  const load = (response: Response) =>
    requestSiteChecks('A1b2C3d4E', new AbortController().signal, async () => response);
  assert.deepEqual(await load(Response.json({ rounds: [] })), []);
  for (const response of [
    Response.json({ rounds: [] }, { status: 503 }),
    Response.json({}),
    Response.json({ rounds: [{ ...round, roundAt: 'invalid' }] }),
    Response.json({ rounds: [{ ...round, cloudflare: 'BAD' }] }),
  ]) {
    await assert.rejects(load(response), TypeError);
  }
});
