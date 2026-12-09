import assert from 'node:assert/strict';
import test from 'node:test';

import { parseDeploymentStatus } from '../src/api/deployment-status/deployment-status.responses.ts';
import { readDeploymentStatus } from '../src/api/deployment-status/deployment-status.server.ts';
import { canViewDeploymentStatus } from '../src/application/management/navigation.ts';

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
    WEB_API_BASE_URL: 'http://api.internal:10201',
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
    assert.equal(calls[0]?.url, 'http://api.internal:10201/api/web/management/deployment-status');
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
