import assert from 'node:assert/strict';
import test from 'node:test';

import { parseDeploymentStatus } from '../src/api/deployment-status/deployment-status.responses.ts';
import {
  readDeploymentPanel,
  readDeploymentStatus,
} from '../src/api/deployment-status/deployment-status.server.ts';
import type { Readiness } from '../src/api/task-center/edge.types.ts';
import { deploymentPanel } from '../src/application/management/deployment-status.ts';
import { canViewDeploymentStatus } from '../src/application/management/navigation.ts';
import { edgeNodes } from '../src/application/task-center/edge-health.ts';

const payload = {
  api: {
    state: 'healthy',
    commit: '622bc62df9e3b1e7d10205d8b52550e67f56933b',
    built_at: '2026-12-07T10:00:00Z',
    started_at: '2026-12-07T10:02:00Z',
  },
  database: { state: 'healthy', last_backup_at: '2026-12-06T09:30:00Z' },
  redis: { state: 'healthy' },
  worker: {
    state: 'healthy',
    commit: '622bc62df9e3b1e7d10205d8b52550e67f56933b',
    latest_heartbeat_at: '2026-12-07T10:03:00Z',
    online_count: 1,
    known_count: 2,
    mixed_commits: false,
    draining: false,
  },
} as const;

test('deployment status remains system-administrator only', () => {
  assert.equal(canViewDeploymentStatus({ role: 'SYS_ADMIN' }), true);
  assert.equal(canViewDeploymentStatus({ role: 'ADMIN' }), false);
  assert.equal(canViewDeploymentStatus({ role: 'USER' }), false);
});

test('deployment status boundary accepts complete safe state', () => {
  assert.deepEqual(parseDeploymentStatus(payload), payload);
  assert.equal(
    parseDeploymentStatus({
      ...payload,
      worker: { ...payload.worker, online_count: 3, known_count: 2 },
    }),
    null,
  );
  assert.equal(
    parseDeploymentStatus({
      ...payload,
      api: { ...payload.api, commit: 'commit with whitespace' },
    }),
    null,
  );
  assert.equal(
    parseDeploymentStatus({
      ...payload,
      database: { ...payload.database, last_backup_at: 'not-a-timestamp' },
    }),
    null,
  );
  assert.deepEqual(parseDeploymentStatus({ ...payload, database: { state: 'healthy' } }), {
    ...payload,
    database: { state: 'healthy' },
  });
});

test('deployment status server read forwards private authentication and rejects malformed success', async () => {
  Object.assign(process.env, {
    AUTH_API_BASE_URL: 'http://auth.internal:10006',
    API_AUTH_WEB_TOKEN: 'auth-test-service-token-0123456789abcdef',
    WEB_API_BASE_URL: 'http://api.internal:10106',
    API_WEB_TOKEN: 'test-web-service-token-0123456789abcdef',
  });
  const previous = globalThis.fetch;
  const calls: Array<{ url: string; request: RequestInit | undefined }> = [];
  try {
    globalThis.fetch = async (input, init) => {
      calls.push({ url: String(input), request: init });
      return Response.json(payload);
    };
    const result = await readDeploymentStatus(
      new Request('https://web.example.test/management', {
        headers: { Cookie: 'heyblog_access=private-session' },
      }),
    );
    assert.equal(result.ok, true);
    assert.equal(calls[0]?.url, 'http://api.internal:10106/api/web/management/deployment-status');
    const headers = new Headers(calls[0]?.request?.headers);
    assert.equal(headers.get('X-HeyBlog-Web-Token'), process.env.API_WEB_TOKEN);
    assert.equal(headers.get('Cookie'), 'heyblog_access=private-session');

    globalThis.fetch = async () => Response.json({ api: {} });
    const malformed = await readDeploymentStatus(
      new Request('https://web.example.test/management', { headers: { Cookie: 'session=test' } }),
    );
    assert.deepEqual(
      { ok: malformed.ok, status: malformed.ok ? 200 : malformed.status },
      { ok: false, status: 502 },
    );
  } finally {
    globalThis.fetch = previous;
  }
});

type Platform = Readiness['platforms'][number];
const cloudflare: Platform = {
  platform: 'CF',
  workers: 1,
  paired: true,
  configured: true,
  signing_ready: true,
  reasons: [],
  refresh_status: 'refreshed',
  verified_at: '2026-12-07T10:03:00Z',
  refreshed_at: '2026-12-07T10:03:00Z',
  retry_at: null,
  last_success_at: null,
  last_failure_at: '2026-12-07T10:05:00Z',
};
const edgeOne: Platform = { ...cloudflare, platform: 'EO' };
const readiness: Readiness = {
  mode: 'cloud',
  workers: 1,
  dual_workers: 1,
  edge_jwks_url: 'https://example.test/.well-known/heyblog-edge-jwks.json',
  proof_jwks_url: 'https://example.test/.well-known/heyblog-proof-jwks.json',
  platforms: [cloudflare, edgeOne],
};

test('Edge state separates deployment blockers, failed checks and target site failures', () => {
  function state(changes: Partial<Platform>) {
    return edgeNodes(
      { ...readiness, platforms: [{ ...cloudflare, ...changes }] },
      Date.parse('2026-12-07T10:06:00Z'),
    )[0]?.state;
  }
  assert.equal(state({}), 'ready');
  assert.equal(state({ retry_at: '2026-12-07T10:05:00Z' }), 'ready');
  assert.equal(state({ retry_at: '2026-12-07T10:07:00Z' }), 'attention');
  assert.equal(state({ reasons: ['cf_backoff'] }), 'attention');
  for (const refresh_status of ['rejected', 'timeout', 'unavailable'] as const)
    assert.equal(state({ refresh_status }), 'attention');
  assert.equal(state({ signing_ready: false }), 'unavailable');
  assert.equal(state({ workers: 0, reasons: ['cf_backoff'] }), 'unavailable');
  assert.equal(state({ configured: false }), 'unavailable');
  assert.equal(state({ reasons: ['worker_disabled'] }), 'unavailable');
  assert.equal(state({ paired: false, workers: 0 }), 'disabled');
  assert.equal(state({ verified_at: 'bad date' }), 'unknown');
  assert.deepEqual(
    edgeNodes({ ...readiness, platforms: [edgeOne] }).map((node) => node.state),
    ['unknown', 'ready'],
  );
});

test('deployment summary weighs enabled platforms independently and preserves partial reads', () => {
  const offline = { ...cloudflare, workers: 0 };
  const disabled = { ...edgeOne, paired: false };
  const overall = (...platforms: Platform[]) =>
    deploymentPanel(payload, { ...readiness, platforms }, payload.api.commit).overall.label;
  assert.equal(overall(cloudflare, edgeOne), '整体运行正常');
  assert.equal(overall(cloudflare, disabled), '整体运行正常');
  assert.equal(overall(offline, edgeOne), '需关注');
  assert.equal(overall(offline, disabled), '不可用');
  assert.equal(overall(offline, { ...edgeOne, signing_ready: false }), '不可用');
  assert.equal(overall({ ...cloudflare, refresh_status: 'timeout' }, edgeOne), '需关注');
  assert.equal(overall(cloudflare), '需关注');
  assert.equal(overall(), '需关注');
  const missing = deploymentPanel(null, readiness, payload.api.commit);
  assert.equal(missing.overall.label, '需关注');
  assert.equal(missing.groups[0]?.rows[1]?.label, '未知');
  assert.equal(missing.groups[2]?.rows[1]?.label, '已就绪');
  const unverified = deploymentPanel(
    { ...payload, database: { state: 'healthy' } },
    null,
    payload.api.commit,
  );
  assert.equal(unverified.groups[1]?.rows[0]?.label, '正常');
  assert.match(unverified.groups[1]?.rows[0]?.detail ?? '', /暂无已验证/u);
  assert.equal(unverified.groups[2]?.rows[0]?.label, '未知');
});

test('only known differing revisions or mixed online workers trigger version warnings', () => {
  const { commit } = payload.api;
  assert.equal(deploymentPanel(payload, readiness, commit.slice(0, 9)).mismatch, false);
  assert.equal(deploymentPanel(payload, readiness, 'unknown').mismatch, false);
  const different = deploymentPanel(payload, readiness, '123456789');
  assert.equal(different.mismatch, true);
  assert.equal(different.overall.label, '需关注');
  const mixed = deploymentPanel(
    { ...payload, worker: { ...payload.worker, mixed_commits: true } },
    readiness,
    commit,
  );
  assert.equal(mixed.mismatch, true);
  assert.ok(!JSON.stringify(mixed.groups).includes(commit));
});

test('deployment panel reads use only authenticated GETs and isolate upstream errors', async (t) => {
  Object.assign(process.env, {
    AUTH_API_BASE_URL: 'http://auth.internal:10006',
    API_AUTH_WEB_TOKEN: 'auth-test-service-token-0123456789abcdef',
    WEB_API_BASE_URL: 'http://api.internal:10106',
    API_WEB_TOKEN: 'test-web-service-token-0123456789abcdef',
  });
  const paths: string[] = [];
  let failing = '/api/web/management/tasks/readiness';
  t.mock.method(globalThis, 'fetch', async (url: URL, init: RequestInit) => {
    const path = url.pathname;
    paths.push(`${init.method} ${path}`);
    const cookie = new Headers(init.headers).get('Cookie');
    if (cookie !== 'session=test') return new Response(null, { status: 401 });
    if (path === failing) return Response.json({ code: 'unavailable' }, { status: 503 });
    return Response.json(path.endsWith('readiness') ? readiness : payload, {
      headers: { 'Set-Cookie': 'session=renewed' },
    });
  });
  const request = new Request('https://example.test/management', {
    headers: { Cookie: 'session=test' },
  });
  const first = await readDeploymentPanel(request);
  assert.deepEqual(paths, [
    'GET /api/web/management/deployment-status',
    'GET /api/web/management/tasks/readiness',
  ]);
  assert.deepEqual(first.status, payload);
  assert.equal(first.readiness, null);
  failing = '/api/web/management/deployment-status';
  const second = await readDeploymentPanel(request);
  assert.equal(second.status, null);
  assert.deepEqual(second.readiness, readiness);
  assert.deepEqual(second.headers.getSetCookie(), ['session=renewed']);
});
