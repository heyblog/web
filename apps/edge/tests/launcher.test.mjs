import assert from 'node:assert/strict';
import test from 'node:test';

import { applicationEnvironment, developmentPorts } from '../../../scripts/development.mjs';

test('the development launcher only passes API credentials to their consumers', () => {
  const env = {
    API_REQUEST_SIGNING_MASTER_KEY: 'fixture',
    API_WEB_TOKEN: 'web',
    API_AUTH_WEB_TOKEN: 'auth',
    AUTH_API_BASE_URL: 'http://127.0.0.1:10006',
    API_TASK_WORKER_TOKEN: 'worker',
    GITHUB_TOKEN: 'github',
    TASK_WORKER_API_URL: 'http://127.0.0.1:10206',
    API_DATABASE_URL: 'db',
    API_PUBLIC_ORIGIN: 'https://api.example.com',
    MAKERS_API_TOKEN: 'test-token',
    MAKERS_PROJECT_ID: 'test-project',
  };
  const local = { mode: 'mock', cert: 'public', ports: { api: 8443, CF: 10401, EO: 10406 } };
  const api = applicationEnvironment('api', env, local);
  assert.equal(api.API_AUTH_WEB_TOKEN, 'auth');
  assert.equal(api.API_REQUEST_SIGNING_MASTER_KEY, 'fixture');
  assert.equal(api.API_PUBLIC_ORIGIN, 'https://127.0.0.1:8443');
  assert.equal(api.GITHUB_TOKEN, undefined);
  assert.equal(applicationEnvironment('api', env).API_PUBLIC_ORIGIN, env.API_PUBLIC_ORIGIN);
  for (const app of ['worker', 'web', 'edge', 'compose']) {
    const settings = applicationEnvironment(app, env, local);
    assert.equal(settings.API_REQUEST_SIGNING_MASTER_KEY, undefined);
    assert.equal(settings.API_DATABASE_URL, undefined);
    assert.equal(settings.API_AUTH_WEB_TOKEN, app === 'web' ? 'auth' : undefined);
    assert.equal(settings.AUTH_API_BASE_URL, app === 'web' ? env.AUTH_API_BASE_URL : undefined);
    assert.equal(settings.API_WEB_TOKEN, app === 'web' ? 'web' : undefined);
    assert.equal(settings.API_TASK_WORKER_TOKEN, app === 'worker' ? 'worker' : undefined);
    assert.equal(settings.EDGE_DEV_MODE, app === 'worker' ? 'mock' : undefined);
  }
});
test('ports are distinct before starting any dependencies', () => {
  assert.deepEqual(developmentPorts({}), [8443, 10401, 10406]);
  for (const key of [
    '10406',
    '10201',
    '10001',
    '10006',
    '10101',
    '10106',
    '10206',
    '10301',
    '8443',
    '70000',
    '12abc',
  ])
    assert.throws(() => developmentPorts({ EDGE_DEV_CF_PORT: key }));
});
