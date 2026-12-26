import assert from 'node:assert/strict';
import test from 'node:test';

import { parseProbe, parseTaskSite } from '../src/api/task-center/edge.types.ts';
import { ProtocolError } from '../src/api/task-center/parse.ts';
import { parseProof, parseSigningStatus } from '../src/api/task-center/signing.types.ts';
import { createTaskMutations } from '../src/api/task-center/task-center.browser.ts';
import { forwardTask } from '../src/api/task-center/task-center.proxy.server.ts';
import { parseTarget } from '../src/api/task-center/tasks.types.ts';
import { managementNavigation } from '../src/application/management/navigation.ts';
import { newSchedule } from '../src/application/task-center/model.ts';

const id = '11111111-1111-4111-8111-111111111111';
test('schedule edits serialize only writable fields while preserving revision', async (t) => {
  const input = { ...newSchedule(), name: 'Check', revision: 3 };
  const schedule = {
    ...input,
    id,
    next_at: null,
    builtin: false,
    blocked_count: 0,
    blocked_at: null,
    blocked_reason: '',
  };
  let calls = 0;
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    calls++;
    assert.equal(url, `/api/web/management/tasks/schedules/${id}`);
    assert.equal(init.method, 'PUT');
    assert.deepEqual(JSON.parse(String(init.body)), input);
    return Response.json(schedule);
  });
  assert.deepEqual(await createTaskMutations().save(schedule, id), schedule);
  assert.equal(calls, 1);
});
test('schedule creation never requests immediate activation', async (t) => {
  const input = { ...newSchedule(), name: 'hourly', enabled: true };
  let body: unknown;
  t.mock.method(globalThis, 'fetch', async (_url: string, init: RequestInit) => {
    body = JSON.parse(String(init.body));
    return Response.json({ ...input, enabled: false, id, revision: 1, next_at: null });
  });
  await createTaskMutations().save(input);
  assert.deepEqual(body, { ...input, enabled: false });
});
function mutation(body = '{}', origin = 'https://web.example.test') {
  return new Request('https://web.example.test/api/web/management/tasks/schedules', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Cookie: 'test=session',
      Origin: origin,
      'Sec-Fetch-Site': 'same-origin',
    },
    body,
  });
}
test('proxy rejects unknown paths and wrong methods before contacting API', async () => {
  // Given a dispatcher whose network call must remain unreachable.
  const forward = async () => {
    assert.fail('unexpected upstream dispatch');
  };
  // When a path escapes the explicit task operation list.
  const responses = await Promise.all([
    forwardTask(mutation(), 'tasks', '../request-signing/keys', forward),
    forwardTask(mutation(), 'tasks', 'overview', forward),
  ]);
  // Then neither operation is forwarded.
  assert.deepEqual(
    responses.map((r) => r.status),
    [404, 405],
  );
});
test('proxy rejects cross-origin writes and oversized streaming JSON', async () => {
  // Given valid task routes with hostile request metadata or payloads.
  const forward = async () => {
    assert.fail('unexpected upstream dispatch');
  };
  // When requests cross the bounded same-origin interface.
  const responses = await Promise.all([
    forwardTask(mutation('{}', 'https://other.test'), 'tasks', 'schedules', forward),
    forwardTask(
      mutation(JSON.stringify({ value: 'x'.repeat(65536) })),
      'tasks',
      'schedules',
      forward,
    ),
  ]);
  // Then upstream is untouched.
  assert.deepEqual(
    responses.map((r) => r.status),
    [403, 413],
  );
});
test('proxy preserves the exact accepted method and refreshed cookies', async () => {
  // Given an authenticated manual-run request.
  let calls = 0;
  // When forwarding the explicit allowlisted operation.
  const response = await forwardTask(
    mutation(),
    'tasks',
    `schedules/${id}/run`,
    async (request, path, init) => {
      calls++;
      assert.equal(path, `/api/web/management/tasks/schedules/${id}/run`);
      assert.equal(init?.method, 'POST');
      assert.deepEqual(init?.body, {});
      assert.equal(request.headers.get('Cookie'), 'test=session');
      return Response.json({ id }, { headers: { 'Set-Cookie': 'session=renewed; HttpOnly' } });
    },
  );
  // Then mutation is dispatched only once and session renewal survives.
  assert.equal(calls, 1);
  assert.equal(response.status, 200);
  assert.equal(response.headers.get('Cache-Control'), 'private, no-store');
  assert.match(response.headers.get('Set-Cookie') ?? '', /session=renewed/u);
});
test('public proof inspection does not require a management cookie', async () => {
  // Given a same-origin public proof request without authentication.
  const request = mutation(JSON.stringify({ token: '' }));
  request.headers.delete('Cookie');
  // When inspecting missing proof.
  const response = await forwardTask(
    request,
    'public-signing',
    'verify',
    async (_request, path) => {
      assert.equal(path, '/api/web/public/request-signing/verify');
      return Response.json({ status: 'missing' });
    },
  );
  // Then the public route remains accessible.
  assert.deepEqual(parseProof(await response.json()), {
    status: 'missing',
    binding: 'unbound',
    claims: null,
    key_id: null,
    key_state: null,
    expired: false,
  });
});
test('target parsing excludes leases and raw diagnostics', () => {
  // Given a target DTO containing server-only properties.
  const value = {
    id,
    site_id: id,
    address: 'https://example.test',
    kind: 'monitor',
    state: 'pending',
    result: null,
    sample_started_at: null,
    reason: '',
    usable: false,
    recoveries: 0,
    round_id: id,
    lease_token: 'secret',
    diagnostic: 'private',
  };
  // When exposing the typed browser contract.
  const target = parseTarget(value);
  // Then only permitted display properties survive.
  assert.equal('lease_token' in target, false);
  assert.equal('diagnostic' in target, false);
});
test('task queries preserve bounded filters and mutation idempotency without exposing internal routes', async () => {
  // Given a page read and an idempotent manual creation.
  const read = new Request(
    'https://web.example.test/api/web/management/tasks/runs?page=2&page_size=20&state=paused',
    {
      headers: {
        Cookie: 'session=test',
        Accept: 'application/json',
        Referer: 'https://web.example.test/management/tasks',
      },
    },
  );
  const write = mutation();
  write.headers.set('Idempotency-Key', id);
  const seen: string[] = [];
  const forward = async (
    _request: Request,
    path: `/${string}`,
    init?: { idempotencyKey?: string },
  ) => {
    seen.push(path);
    if (path.endsWith('/runs')) assert.equal(init?.idempotencyKey, id);
    return Response.json({});
  };
  // When valid operations cross the narrow proxy.
  assert.equal((await forwardTask(read, 'tasks', 'runs', forward)).status, 200);
  assert.equal((await forwardTask(write, 'tasks', 'runs', forward)).status, 200);
  const oversized = new Request(read.url.replace('page_size=20', 'page_size=101'), read);
  assert.equal((await forwardTask(oversized, 'tasks', 'runs', forward)).status, 400);
  // Then only the accepted page and single creation reach the API.
  assert.deepEqual(seen, [
    '/api/web/management/tasks/runs?page=2&page_size=20&state=paused',
    '/api/web/management/tasks/runs',
  ]);
});
test('proof parsing rejects malformed success', () => {
  // Given a success-shaped body without trustworthy claims.
  // When parsing its unknown status.
  const parse = () => parseProof({ status: 'trusted', claims: {} });
  // Then it cannot be shown as valid.
  assert.throws(parse, ProtocolError);
});
test('navigation separates task management from system signing authority', () => {
  // Given an admin with task management permission.
  // When building its management navigation.
  const paths = managementNavigation({ role: 'ADMIN', permissions: ['task.manage'] }).map(
    (item) => item.href,
  );
  // Then only the ordinary task surface is available.
  assert.equal(paths.includes('/management/tasks'), true);
  assert.equal(paths.includes('/management/edge'), true);
  assert.equal(
    managementNavigation({ role: 'ADMIN', permissions: ['site.manage'] }).some(
      (item) => item.href === '/management/edge',
    ),
    false,
  );
  assert.equal(paths.includes('/management/request-signing'), false);
});

test('manual runs can include or exclude hidden blogs without changing the schedule', async (t) => {
  const bodies: unknown[] = [];
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    assert.equal(url, '/api/web/management/tasks/schedules/' + id + '/run');
    bodies.push(JSON.parse(String(init.body)));
    return Response.json({ id });
  });
  const requests = createTaskMutations();
  await requests.run(id);
  await requests.run(id, true);
  await requests.run(id, false);
  assert.deepEqual(bodies, [{}, { include_hidden: true }, { include_hidden: false }]);
  assert.equal(newSchedule().configuration.include_hidden, false);
});

test('the task proxy bounds blog scope and Edge filters to their operations', async () => {
  const headers = {
    Cookie: 'session=test',
    Accept: 'application/json',
    Referer: 'https://web.example.test/management/edge',
  };
  const get = async (path: string, query = '') => {
    const request = new Request(
      'https://web.example.test/api/web/management/tasks/' + path + query,
      { headers },
    );
    return (await forwardTask(request, 'tasks', path, async () => Response.json({}))).status;
  };
  assert.equal(await get('sites', '?include_hidden=true&q=blog'), 200);
  assert.equal(await get('sites', '?include_hidden=removed'), 400);
  assert.equal(await get('sites/abc123456/monitoring'), 200);
  assert.equal(await get('probes/' + id), 200);
  assert.equal(await get('candidates/' + id), 200);
  assert.equal(await get('candidates/' + id, '?q=private'), 400);
  assert.equal(await get('probes/' + id, '?url=example.test'), 400);
  assert.equal(
    await get('runs/' + id + '/targets', '?platform=EO&outcome=FAIL&reason=target_timeout'),
    200,
  );
  assert.equal(await get('runs/' + id + '/attempts', '?platform=CF&platform=EO'), 400);
  assert.equal(await get('runs/' + id + '/events', '?platform=EO'), 400);
  assert.equal(await get('probes/claim'), 404);
});

test('removed sites and raw probe diagnostics are excluded from task controls', () => {
  const site = {
    id,
    short_id: 'abc123456',
    name: 'Site',
    address: 'https://example.test',
    visibility: 'REMOVED',
  };
  assert.throws(() => parseTaskSite(site), ProtocolError);
  const probe = parseProbe({
    id,
    state: 'failed',
    diagnostic: 'private',
    paths: [
      {
        platform: 'EO',
        outcome: 'UNKNOWN',
        platform_status: 429,
        http_status: 0,
        requests: 1,
        duration_ms: 5,
        redirects: null,
        node: null,
        error_kind: 'platform_rate_limited',
        body: 'private',
        user_agent: 'HeyBlogBot/1.0 HeyBlog-Proof/private',
      },
    ],
  });
  assert.equal(probe.paths[0]?.platform_status, 429);
  assert.equal(probe.paths[0]?.http_status, 0);
  assert.equal(probe.paths[0]?.user_agent, 'HeyBlogBot/1.0 HeyBlog-Proof/<redacted>');
  assert.equal(JSON.stringify(probe).includes('private'), false);
});

test('JWKS can be fetched outside the browser without forwarding credentials or weakening key management', async () => {
  const request = new Request('https://web.example.test/api/web/public/request-signing/jwks', {
    headers: { Cookie: 'test=session', Authorization: 'test' },
  });
  const response = await forwardTask(
    request,
    'public-signing',
    'jwks',
    async (upstream, path, init) => {
      assert.equal(path, '/api/web/public/request-signing/jwks');
      assert.equal(init?.method, 'GET');
      assert.equal(upstream.headers.has('Cookie'), false);
      assert.equal(upstream.headers.has('Authorization'), false);
      return Response.json({ keys: [] }, { headers: { 'Set-Cookie': 'test=renewed' } });
    },
  );
  assert.equal(response.status, 200);
  assert.equal(response.headers.has('Set-Cookie'), false);
  const denied = async () => assert.fail('unexpected upstream dispatch');
  assert.equal((await forwardTask(request, 'public-signing', 'keys', denied)).status, 403);
  assert.equal((await forwardTask(request, 'request-signing', 'status', denied)).status, 403);
  assert.equal((await forwardTask(mutation(), 'public-signing', 'jwks', denied)).status, 405);
  assert.equal((await forwardTask(mutation(), 'public-signing', 'rotate', denied)).status, 404);
  assert.equal(
    (await forwardTask(new Request(request.url + '?q=private'), 'public-signing', 'jwks', denied))
      .status,
    400,
  );
});

test('proof state preserves expiry and binding independently of revocation', () => {
  const claims = {
    method: 'HEAD',
    url: 'https://example.test/',
    platform: 'CF',
    purpose: 'monitor',
    jti: id,
    iat: 10,
    exp: 70,
  };
  const proof = {
    status: 'expired',
    key_id: id,
    key_state: 'retired',
    expired: true,
    binding: 'matched',
    claims,
  };
  assert.deepEqual(parseProof(proof), proof);
  const revoked = { ...proof, status: 'revoked', key_state: 'revoked', binding: 'mismatch' };
  assert.deepEqual(parseProof(revoked), revoked);
  assert.throws(() => parseProof({ ...revoked, status: 'valid' }), ProtocolError);
  assert.throws(() => parseProof({ status: 'valid' }), ProtocolError);
  assert.equal(parseProof({ ...proof, status: 'invalid' }).claims, null);
});

test('signing status displays platform counts and masked previews only', () => {
  const group = { purpose: 'monitor', platform: 'EO' };
  const status = {
    reasons: ['master_key_missing'],
    next_rotation_at: null,
    last_attempt_at: null,
    rotation_error: 'master_key_missing',
    affected_schedules: 1,
    active_runs: 0,
    previews: [{ ...group, user_agent: 'HeyBlog-Proof/<signature>' }],
    stats: [{ ...group, issued: 2, failed: 1, last_issued_at: null }],
  };
  assert.deepEqual(parseSigningStatus({ ...status, secret: 'private' }), status);
  assert.throws(
    () => parseSigningStatus({ ...status, stats: [{ ...group, issued: 1 }] }),
    ProtocolError,
  );
});

test('manual overrides and retries retain the explicit route and sample selection', async (t) => {
  const seen: unknown[] = [];
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    seen.push([url.split('/').at(-1), JSON.parse(String(init.body))]);
    return Response.json({ id });
  });
  const requests = createTaskMutations();
  const options = { force_dual: true, exclude_sample: true };
  await requests.run(id, true, options);
  await requests.retry(id, 'failed', options);
  await requests.retry(id, 'all', { force_dual: false, exclude_sample: false });
  assert.deepEqual(seen, [
    ['run', { include_hidden: true, ...options }],
    ['retry', { selection: 'failed', ...options }],
    ['rerun', { selection: 'all', force_dual: false, exclude_sample: false }],
  ]);
});
