import assert from 'node:assert/strict';
import test from 'node:test';

import { parseProbe, parseReadiness, parseTaskSite } from '../src/api/task-center/edge.types.ts';
import {
  parseEdgeConnections,
  parseEdgeEvents,
  parseEdgeRevision,
  parseKeySets,
} from '../src/api/task-center/edge-management.types.ts';
import { parseProofConfig } from '../src/api/task-center/jwks.types.ts';
import { parseTaskEvent } from '../src/api/task-center/observability.types.ts';
import { ProtocolError } from '../src/api/task-center/parse.ts';
import {
  parseEvent,
  parseProof,
  parseSigningStatus,
} from '../src/api/task-center/signing.types.ts';
import {
  createTaskMutations,
  taskAPI,
  TaskTransportError,
} from '../src/api/task-center/task-center.browser.ts';
import { forwardTask } from '../src/api/task-center/task-center.proxy.server.ts';
import { parsePath, parseTarget } from '../src/api/task-center/tasks.types.ts';
import {
  actorLabel,
  edgeActivation,
  edgeClockOffset,
  edgeSecondsLeft,
  message,
  newSchedule,
  nodeLabel,
  proofVerdict,
  reason,
  signingGuidance,
  visibleRedirects,
} from '../src/application/task-center/model.ts';

test('only confirmed successful slash hops disappear from summaries', () => {
  const raw = {
    platform: 'EO',
    outcome: 'OK',
    http_status: 200,
    requests: 3,
    duration_ms: 30,
    node: null,
    redirects: ['/blog/', '/post'],
  };
  const path = parsePath({ ...raw, ignored_redirects: [0] });
  assert.deepEqual(visibleRedirects(path), ['/post']);
  assert.deepEqual(path.redirects, raw.redirects);
  assert.deepEqual(visibleRedirects(parsePath(raw)), raw.redirects);
  assert.deepEqual(visibleRedirects({ ...path, redirects: ['/blog/'] }), []);
  assert.deepEqual(visibleRedirects({ ...path, outcome: 'FAIL', http_status: 503 }), raw.redirects);
  assert.deepEqual(visibleRedirects({ ...path, outcome: 'UNKNOWN' }), raw.redirects);
  assert.throws(() => parsePath({ ...raw, ignored_redirects: ['0'] }), ProtocolError);
});

const id = '11111111-1111-4111-8111-111111111111';
test('event actors share a public label without exposing IDs or private account fields', () => {
  const event = {
    id,
    action: 'activate',
    actor_id: id,
    actor: { display_name: '值班员', username: 'operator', email: 'operator@example.test' },
    entity_id: null,
    key_id: null,
    created_at: '',
    outcome: 'accepted',
    platform: 'CF',
    at: '',
    success: true,
  };
  for (const { actor } of [parseTaskEvent(event), parseEvent(event), ...parseEdgeEvents([event])]) {
    assert.deepEqual(actor, { displayName: '值班员', username: 'operator' });
    assert.equal(actorLabel(id, actor), '值班员 (@operator)');
  }
  assert.equal(
    actorLabel(id, parseTaskEvent({ ...event, actor: undefined }).actor),
    '账号已不可用',
  );
  assert.equal(actorLabel(null, null), '系统');
  assert.equal(actorLabel('', null), '系统');
  assert.throws(() => parseEvent({ ...event, actor: { username: 'name' } }), ProtocolError);
});

test('schedule edits serialize only writable fields while preserving revision', async (t) => {
  const input = { ...newSchedule(), name: 'Check', revision: 3 };
  const schedule = {
    ...input,
    id,
    site_names: { [id]: '示例博客' },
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
test('manual tasks and schedule writes accept a bounded selection of 10,000 sites', async () => {
  const ids = Array.from({ length: 10000 }, () => crypto.randomUUID());
  const input = { configuration: { scope: 'selected', site_ids: ids } };
  const body = JSON.stringify(input);
  for (const path of ['runs', 'schedules', `schedules/${id}`]) {
    const request = path.includes('/')
      ? new Request(mutation(body), { method: 'PUT' })
      : mutation(body);
    const response = await forwardTask(request, 'tasks', path, async (_req, _path, init) => {
      assert.deepEqual(init?.body, input);
      return Response.json({ id });
    });
    assert.equal(response.status, 200);
  }
  const reject = async () => assert.fail('unexpected upstream dispatch');
  assert.equal((await forwardTask(mutation(body), 'tasks', 'probes', reject)).status, 413);
  ids.push(crypto.randomUUID());
  assert.equal(
    (await forwardTask(mutation(JSON.stringify(input)), 'tasks', 'runs', reject)).status,
    413,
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
test('manual runs can include or exclude hidden blogs without changing the schedule', async (t) => {
  const bodies: unknown[] = [];
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    assert.equal(url, '/api/web/management/tasks/schedules/' + id + '/run');
    bodies.push(JSON.parse(String(init.body)));
    return Response.json({ id });
  });
  const requests = createTaskMutations();
  await requests.run(id);
  await requests.run(id, { include_hidden: true });
  await requests.run(id, { include_hidden: false });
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
  assert.equal(await get('schedules', '?resolve_sites=' + id), 200);
  assert.equal(await get('schedules', '?resolve_sites=any'), 400);
  assert.equal(await get('runs/' + id, '?resolve_sites=true'), 200);
  assert.equal(await get('runs/' + id, '?resolve_sites=true&q=private'), 400);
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

test('candidate check retains only the skipped result and safe reason code', async (t) => {
  const result = { state: 'skipped', reason: 'mock_target', paths: [] };
  t.mock.method(globalThis, 'fetch', async () =>
    Response.json({ ...result, diagnostic: 'private' }),
  );
  assert.deepEqual(await taskAPI.candidate(id), result);
  t.mock.method(globalThis, 'fetch', async () =>
    Response.json({ ...result, run_id: id, diagnostic: 'private' }),
  );
  assert.deepEqual(await taskAPI.candidate(id), { ...result, run_id: id });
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
  assert.equal(proofVerdict(parseProof(proof)), '签名已过期');
  assert.equal(proofVerdict(parseProof(revoked)), '密钥已撤销');
  assert.equal(proofVerdict(parseProof({ status: 'invalid' })), '签名无效');
  const valid = { ...proof, status: 'valid', expired: false };
  assert.equal(proofVerdict(parseProof(valid)), '签名有效且请求匹配');
  assert.equal(proofVerdict(parseProof({ ...valid, binding: 'unbound' })), '签名有效，未核对请求');
  assert.equal(proofVerdict(parseProof({ ...valid, binding: 'mismatch' })), '请求不匹配');
  assert.throws(() => parseProof({ ...revoked, status: 'valid' }), ProtocolError);
  assert.throws(() => parseProof({ status: 'valid' }), ProtocolError);
  assert.equal(parseProof({ ...proof, status: 'invalid' }).claims, null);
});

test('readiness distinguishes current mode, pairing and latest JWKS checks', () => {
  const platform = {
    platform: 'CF',
    workers: 0,
    configured: false,
    paired: true,
    verified_at: '2026-01-01T00:00:00Z',
    refresh_status: 'timeout',
    refreshed_at: '2025-12-31T22:00:00Z',
    signing_ready: true,
    retry_at: null,
    reasons: ['no_worker'],
    last_success_at: null,
    last_failure_at: null,
  };
  const readiness = {
    mode: 'mock',
    workers: 0,
    dual_workers: 0,
    platforms: [platform],
    edge_jwks_url: 'https://127.0.0.1:10206/.well-known/heyblog-edge-jwks.json',
    proof_jwks_url: 'https://127.0.0.1:10206/.well-known/heyblog-proof-jwks.json',
  };
  for (const mode of ['mock', 'live', 'cloud']) {
    const expected = { ...readiness, mode };
    assert.deepEqual(parseReadiness({ ...expected, secret: 'excluded' }), expected);
  }
  for (const invalid of [
    { mode: 'unknown' },
    { edge_jwks_url: readiness.proof_jwks_url },
    { proof_jwks_url: readiness.proof_jwks_url + '?key=secret' },
    { platforms: [{ ...platform, refresh_status: 'invalid' }] },
  ])
    assert.throws(() => parseReadiness({ ...readiness, ...invalid }), ProtocolError);
});

test('signing guidance prioritizes recovery and separates initial setup from rotation', () => {
  const first = signingGuidance(['signing_key_missing', 'master_key_missing']);
  assert.match(first, /openssl rand -base64 32/u);
  assert.match(first, /API_REQUEST_SIGNING_MASTER_KEY.*重启.*自动/u);
  assert.doesNotMatch(first, /立即轮换/u);
  for (const code of ['master_key_restore', 'signing_key_invalid']) {
    const restore = signingGuidance([code, 'master_key_missing', 'signing_key_missing']);
    assert.match(restore, /恢复原/u);
    assert.doesNotMatch(restore, /openssl|轮换/u);
  }
  assert.match(signingGuidance(['signing_key_missing']), /启用/u);
  assert.match(signingGuidance(['signing_disabled']), /允许签发/u);
  assert.match(signingGuidance(['signing_revoked']), /新密钥/u);
  assert.doesNotMatch(reason('blocked:signing_key_missing,master_key_missing'), /活动/u);
});

test('local outcomes describe the transport used for that request', () => {
  assert.match(nodeLabel({ transport: 'mock' }), /未访问公网/u);
  assert.match(nodeLabel({ transport: 'live' }), /本机发起公网请求/u);
  assert.equal(nodeLabel({ colo: 'SIN' }), '节点 SIN');
  assert.equal(nodeLabel({ transport: 'unexpected' }), '');
  assert.match(reason('blocked:mock_target'), /已登记的测试站点/u);
  assert.match(message(new TaskTransportError(409, 'local_endpoint')), /本地端口/u);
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
  const options = { include_hidden: true, force_dual: true, exclude_sample: true };
  await requests.run(id, options);
  await requests.retry(id, 'failed', options);
  await requests.retry(id, 'unfinished', { include_hidden: true });
  await requests.retry(id, 'all', {
    include_hidden: false,
    force_dual: false,
    exclude_sample: false,
  });
  assert.deepEqual(seen, [
    ['run', options],
    ['retry', { selection: 'failed', ...options }],
    ['retry', { selection: 'unfinished', include_hidden: true }],
    [
      'rerun',
      { selection: 'all', include_hidden: false, force_dual: false, exclude_sample: false },
    ],
  ]);
});

test('Edge admin checks accept only the two JWKS addresses and live refresh metadata', async () => {
  const sets = ['proof', 'edge'].map((name) => ({
    url: 'https://api.example.test/.well-known/heyblog-' + name + '-jwks.json',
    available: true,
    checked_at: null,
    etag: '"one"',
    cache: 'public, max-age=300',
    key_ids: [id],
  }));
  assert.deepEqual(
    parseKeySets(sets).map((s) => s.kind),
    ['proof', 'edge'],
  );
  assert.equal(
    parseKeySets([{ ...sets[0], available: false, error_kind: 'timeout' }, sets[1]])[0]?.errorKind,
    'timeout',
  );
  assert.throws(() => parseKeySets([sets[0], sets[0]]), ProtocolError);
  assert.throws(
    () => parseKeySets([{ ...sets[0], url: 'https://api.example.test/private' }, sets[1]]),
    ProtocolError,
  );
  const jwks = {
    key_id: id,
    refreshed_at: '2026-01-01T00:00:00Z',
    etag: '"one"',
    cache: 'revalidated',
  };
  assert.equal(parseEdgeRevision({ revision: 2, jwks }).refresh?.cache, 'revalidated');
  assert.throws(
    () => parseEdgeRevision({ revision: 2, jwks: { ...jwks, cache: 'stale' } }),
    ProtocolError,
  );
  const send = (query: string) =>
    forwardTask(
      new Request('https://web.example.test/api/web/management/tasks/edge/jwks' + query, {
        headers: {
          Cookie: 'session=test',
          Accept: 'application/json',
          Referer: 'https://web.example.test/management/edge',
        },
      }),
      'tasks',
      'edge/jwks',
      async (_req, path) => {
        assert.equal(path, '/api/web/management/tasks/edge/jwks?live=true');
        return Response.json(sets);
      },
    );
  assert.equal((await send('?live=true')).status, 200);
  assert.equal((await send('?live=true&live=true')).status, 400);
  assert.equal((await send('?url=https://example.com')).status, 400);
});

const jwk = { kty: 'EC', use: 'sig', alg: 'ES256', crv: 'P-256', kid: id, x: 'x', y: 'y' };
test('public configuration exposes only the current Proof origin, policy and public coordinates', async () => {
  const request = new Request('https://web.example.test/api/web/public/request-signing/config', {
    headers: { Accept: 'application/json', Referer: 'https://web.example.test/request-signing' },
  });
  const config = {
    jwks_url: 'https://api.example.test/.well-known/heyblog-proof-jwks.json',
    algorithm: 'ES256',
    max_age_seconds: 300,
    cache_control: 'public, max-age=300',
    keys: [jwk],
  };
  for (const origin of ['https://api.example.test', 'https://new.example.test']) {
    const expected = { ...config, jwks_url: origin + '/.well-known/heyblog-proof-jwks.json' };
    const response = await forwardTask(
      request,
      'public-signing',
      'config',
      async (upstream, path, init) => {
        assert.equal(path, '/api/web/public/request-signing/config');
        assert.equal(init?.method, 'GET');
        assert.equal(upstream.headers.has('Cookie'), false);
        return Response.json(
          { ...expected, edge_url: 'excluded', keys: [{ ...jwk, d: 'excluded' }] },
          { headers: { 'Set-Cookie': 'test=renewed' } },
        );
      },
    );
    assert.equal(response.status, 200);
    assert.equal(response.headers.get('Cache-Control'), 'private, no-store');
    assert.equal(response.headers.has('Set-Cookie'), false);
    assert.deepEqual(await response.json(), expected);
  }
  for (const jwks_url of [
    config.jwks_url.replace('proof', 'edge'),
    config.jwks_url.replace('https:', 'http:'),
    config.jwks_url.replace('api.', 'user@api.'),
    config.jwks_url + '?other=1',
  ]) {
    assert.throws(() => parseProofConfig({ ...config, jwks_url }), ProtocolError);
  }
  assert.throws(() => parseProofConfig({ ...config, keys: [jwk, jwk] }), ProtocolError);
  const rejected = await forwardTask(request, 'public-signing', 'config', async () =>
    Response.json({ ...config, algorithm: 'other' }),
  );
  assert.equal(rejected.status, 502);
  const denied = async () => assert.fail('unexpected upstream dispatch');
  assert.equal(
    (await forwardTask(new Request(request.url), 'public-signing', 'config', denied)).status,
    403,
  );
  assert.equal((await forwardTask(mutation(), 'public-signing', 'config', denied)).status, 405);
});

const edge = {
  platform: 'CF',
  url: 'https://edge.example.test/v1/execute',
  revision: 2,
  enabled: false,
  active: null,
  pending: null,
  retired: null,
  retired_at: null,
  retired_until: null,
  revoked_at: '2026-01-01T00:00:00Z',
  verified_url: '',
  verified_until: null,
  activation_not_before: null,
  last_check_at: null,
  last_check_ok: false,
  last_jwks_checked_at: null,
  last_jwks_check_ok: false,
  last_jwks_error: '',
};
test('pending keys need a valid pairing and an elapsed publication window', () => {
  const paired = {
    ...edge,
    pending: { jwk, fingerprint: id },
    verified_url: edge.url,
    verified_until: '2026-01-02T00:05:00Z',
    activation_not_before: '2026-01-02T00:00:05Z',
    last_check_at: '2026-01-02T00:00:00Z',
    last_check_ok: true,
  };
  const [c] = parseEdgeConnections([paired]);
  assert.ok(c);
  const start = Date.parse(paired.last_check_at);
  assert.equal(edgeActivation(c, start).wait, 5);
  const received = start + 30_000;
  const offset = edgeClockOffset(new Date(start).toUTCString(), received, true);
  assert.equal(offset, -30_000);
  assert.equal(edgeActivation(c, received + offset + 5000).ready, true);
  assert.equal(edgeActivation(c, start - 750).wait, 5);
  assert.equal(edgeClockOffset(null, received, true), null);
  assert.deepEqual(edgeActivation(c, start + 4999), { verified: true, wait: 1, ready: false });
  assert.equal(edgeActivation(c, start + 5000).ready, true);
  assert.equal(edgeActivation(c, Date.parse(paired.verified_until)).ready, false);
  assert.equal(edgeActivation({ ...c, activationNotBefore: null }, start).ready, false);
  assert.equal(
    edgeActivation({ ...c, active: c.pending, pending: null, activationNotBefore: null }, start)
      .ready,
    true,
  );
  assert.throws(
    () => parseEdgeConnections([{ ...paired, activation_not_before: 'bad' }]),
    ProtocolError,
  );
  assert.match(message(new TaskTransportError(409, 'edge_activation_pending')), /倒计时/u);
});

test('connection reads retain the previous refresh after a failed check and show key transitions', () => {
  const previous = {
    ...edge,
    enabled: true,
    active: { jwk, fingerprint: id },
    retired: { jwk: { ...jwk, kid: 'previous' }, fingerprint: 'previous' },
    retired_at: '2026-01-02T00:00:00Z',
    retired_until: '2026-01-02T00:01:05Z',
    last_jwks_checked_at: '2026-01-02T00:00:12Z',
    last_jwks_error: 'timeout',
    jwks: { refreshed_at: '2026-01-02T00:00:00Z', cache: 'revalidated', etag: '"one"', key_id: id },
  };
  const [before, after] = parseEdgeConnections([previous, edge]);
  assert.equal(before?.checkError, 'timeout');
  assert.equal(before?.refresh?.keyId, id);
  assert.equal(before?.checkedAt, previous.last_jwks_checked_at);
  assert.equal(before?.retired?.jwk.kid, 'previous');
  assert.equal(before?.retiredUntil, previous.retired_until);
  const rounded = Date.parse(previous.retired_at) - 750;
  assert.equal(edgeSecondsLeft(previous.retired_at, previous.retired_until, rounded), 65);
  assert.equal(after?.refresh, null);
  assert.equal(after?.revokedAt, edge.revoked_at);
  assert.equal(after?.retired, null);
  assert.throws(
    () => parseEdgeConnections([{ ...previous, last_jwks_error: 'raw error' }]),
    ProtocolError,
  );
  const event = {
    platform: 'CF',
    action: 'revoke',
    actor_id: id,
    at: edge.revoked_at,
    success: true,
  };
  assert.equal(parseEdgeEvents([event])[0]?.action, 'revoke');
});

test('only Edge pairing receives longer proxy and browser budgets, retaining mutation keys and cancellation', async (t) => {
  const anonymous = mutation();
  anonymous.headers.delete('Cookie');
  const deny = async () => assert.fail('unexpected upstream dispatch');
  assert.equal((await forwardTask(anonymous, 'tasks', 'edge/CF/revoke', deny)).status, 401);
  assert.equal(
    (await forwardTask(mutation(), 'public-signing', 'edge/CF/revoke', deny)).status,
    404,
  );
  assert.equal((await forwardTask(mutation(), 'tasks', 'edge/XX/revoke', deny)).status, 404);
  const durations: number[] = [];
  t.mock.method(AbortSignal, 'timeout', (ms: number) => {
    durations.push(ms);
    return new AbortController().signal;
  });
  const controller = new AbortController();
  const seen: string[] = [];
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    seen.push(url);
    assert.ok(new Headers(init.headers).get('Idempotency-Key'));
    if (url.endsWith('/verify')) {
      assert.deepEqual(JSON.parse(String(init.body)), { revision: 1, url: edge.url });
      controller.abort();
      assert.equal(init.signal?.aborted, true);
      throw new Error('cancelled');
    }
    assert.deepEqual(JSON.parse(String(init.body)), { revision: 1 });
    return Response.json(edge);
  });
  const actions = createTaskMutations();
  for (const name of ['verify', 'check', 'disable', 'revoke'] as const) {
    const write = mutation('{"revision":1}');
    write.headers.set('Idempotency-Key', id);
    const result = await forwardTask(
      write,
      'tasks',
      'edge/CF/' + name,
      async (upstream, path, init) => {
        assert.equal(path, '/api/web/management/tasks/edge/CF/' + name);
        assert.equal(init?.timeoutMs, name === 'verify' || name === 'check' ? 15_000 : undefined);
        assert.equal(init?.idempotencyKey, id);
        assert.deepEqual(init?.body, { revision: 1 });
        assert.equal(upstream.signal, write.signal);
        return Response.json(edge);
      },
    );
    assert.equal(result.status, 200);
    if (name === 'verify') {
      await assert.rejects(
        actions.edge('CF', name, 1, edge.url, controller.signal),
        (error) => error instanceof TaskTransportError && error.uncertain,
      );
    } else {
      assert.equal((await actions.edge('CF', name, 1)).revokedAt, edge.revoked_at);
    }
  }
  assert.deepEqual(durations, [20_000, 20_000, 15_000, 15_000]);
  assert.deepEqual(
    seen.map((url) => url.split('/').at(-1)),
    ['verify', 'check', 'disable', 'revoke'],
  );
});
