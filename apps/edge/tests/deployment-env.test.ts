import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { test } from 'node:test';

const cases = [
  {
    script: 'deploy-cf.mjs',
    provider: 'Cloudflare',
    actions: ['PUT'],
    env: {
      CLOUDFLARE_ACCOUNT_ID: 'testaccount',
      CLOUDFLARE_API_TOKEN: 'test-api-token',
      CLOUDFLARE_WORKER_NAME: 'test-worker',
      EDGE_JWKS_URL: 'https://api.example.test/.well-known/heyblog-edge-jwks.json',
    },
  },
  {
    script: 'deploy-eo.mjs',
    provider: 'EdgeOne',
    actions: ['get', 'variables', 'update', 'publish'],
    env: {
      MAKERS_API_TOKEN: 'test-token',
      MAKERS_PROJECT_NAME: 'test-project',
      MAKERS_PROJECT_ID: 'test-id',
      EDGE_JWKS_URL: 'https://api.example.test/.well-known/heyblog-edge-jwks.json',
    },
  },
];
// Exercise the command boundary even before dist/ exists. All network I/O is intercepted.
function simulateDeployment(config: (typeof cases)[number], scenario: string, checkOnly = false) {
  const simulate = `
    import assert from 'node:assert/strict';
    import { Deployments, DeploymentTimeoutError, Projects, ConflictError } from '@edgeone/makers-sdk';
    import fs from 'node:fs/promises';
    import { syncBuiltinESMExports } from 'node:module';
    import timers from 'node:timers/promises';
    import { buildExecutor } from './scripts/build.mjs';
    const scenario = process.env.SCENARIO;
    const { key } = await (await import('./tests/fixtures.ts')).setup();
    crypto.subtle.importKey = () => { throw new Error('Native ECDSA unavailable'); };
    const platform = process.argv[1] === 'deploy-cf.mjs' ? 'cloudflare' : 'edgeone';
    const { outputFiles: [file] } = await buildExecutor(platform, false);
    const readFile = fs.readFile;
    fs.readFile = async (path, options) => path === file.path
      ? Buffer.from(scenario === 'stale' ? 'old bundle' : file.contents)
      : readFile(path, options);
    let attempts = 0;
    timers.setTimeout = async delay => assert.equal(delay, attempts * 1000);
    syncBuiltinESMExports();
    const variable = { key: 'EDGE_JWKS_URL', value: process.env.EDGE_JWKS_URL, env: ['Production'] };
    const create = ['new', 'duplicate', 'upload-failure'].includes(scenario);
    if (create) process.env.MAKERS_PROJECT_ID = '';
    const projectId = create ? 'new-id' : process.env.MAKERS_PROJECT_ID;
    const name = process.env.MAKERS_PROJECT_NAME;
    Projects.prototype.create = async input => {
      console.log('create');
      assert.deepEqual(input, { name, area: 'mainland', provider: 'Upload', initialEnvVars: [variable] });
      if (scenario === 'duplicate') throw new ConflictError('private/value');
      return { projectId };
    };
    Projects.prototype.get = async input => {
      console.log('get');
      assert.deepEqual(input, { projectId });
      return { projectId, name, area: scenario === 'wrong' ? 'global' : 'mainland', provider: 'Upload' };
    };
    Projects.prototype.DescribeProjectEnvs = async () => {
      console.log('variables');
      const env = scenario === 'shared' ? ['Production', 'Preview'] : ['Production'];
      return [{ key: 'OTHER', id: 1 }, { ...variable, id: 2, env, value: 'private/value' },
        { ...variable, id: 3, env: ['Preview'] }];
    };
    Projects.prototype.ModifyProjectEnvs = async input => {
      console.log('update');
      assert.deepEqual(input, { projectId, envVars: [{...variable, id: 2}] });
      if (scenario === 'env-error') throw new Error('private/value');
    };
    Deployments.prototype.deploy = async input => {
      console.log('publish');
      assert.equal(input.projectId, projectId);
      assert.equal(input.wait, true);
      assert.equal(input.env, 'Production');
      const route = 'edge-functions/v1/[[default]].js';
      assert.deepEqual(Object.keys(input.artifact.files).sort(), [route, 'index.html']);
      assert.match(input.artifact.files['index.html'], /^<!doctype html>/u);
      assert.ok(input.artifact.files[route].equals(file.contents));
      if (scenario === 'upload-failure') throw new Error('private/value');
      if (scenario === 'timeout') throw new DeploymentTimeoutError('private/value');
      return { projectId, env: 'Production', deploymentId: 'deploy-id',
        status: scenario === 'failed' ? 'Failed' : 'Success', previewUrl: 'private/value' };
    };
    globalThis.fetch = async (url, options) => {
      if (url === process.env.EDGE_JWKS_URL && (options.method ?? 'GET') === 'GET'
          && options.redirect === 'manual' && options.credentials === 'omit'
          && !new Headers(options.headers).has('Authorization')) {
        console.log('GET');
        attempts++;
        if (scenario === 'recover' && attempts === 1) throw new DOMException('private/value', 'TimeoutError');
        if (scenario === 'recover' && attempts === 2) return new Response(null, {status: 503});
        if (scenario === 'unavailable') throw new Error('private/value');
        if (scenario === 'redirect') return Response.redirect('https://example.test/private/value');
        if (scenario === 'denied') return new Response('private/value', {status: 403});
        if (scenario === 'malformed') return new Response('private/value');
        if (scenario === 'invalid') return Response.json({keys: [{d:'private/value'}]});
        if (scenario === 'off-curve') return Response.json({keys:[{...key,x:'A'.repeat(43),y:'A'.repeat(43)}]});
        return Response.json({ keys: scenario === 'empty' ? [] : [key] });
      }
      console.log(options.method);
      if (scenario === 'rejected') return new Response('private/value', { status: 403 });
      if (scenario === 'uncertain') throw new Error('private/value');
      if (scenario === 'error') return Response.json({ success: false, Response: { Error: { Code: 'private/value' } } });
      return Response.json({ success: true, Response: {} });
    };
    await import('./scripts/' + process.argv[1]);
  `;
  const result = spawnSync(
    process.execPath,
    ['--input-type=module', '--eval', simulate, config.script, ...(checkOnly ? ['--check'] : [])],
    {
      cwd: new URL('../', import.meta.url),
      env: { ...config.env, SCENARIO: scenario },
      encoding: 'utf8',
    },
  );
  for (const value of [...Object.values(config.env), 'private/value']) {
    assert.ok(!result.stdout.includes(value) && !result.stderr.includes(value));
  }
  return result;
}

test('deployments preflight once before provider calls and report the provider safely', () => {
  for (const config of cases) {
    const result = simulateDeployment(config, 'success');
    assert.equal(result.status, 0, result.stderr);
    assert.deepEqual(result.stdout.trim().split('\n').slice(0, -1), ['GET', ...config.actions]);
    assert.ok(result.stdout.includes(config.provider));
  }
});

test('read-only preflights accept an empty initial JWKS without contacting providers', () => {
  for (const config of cases) {
    const result = simulateDeployment(config, 'empty', true);
    assert.equal(result.status, 0, result.stderr);
    assert.match(result.stdout, /^GET\n[^\n]*0 keys[^\n]*\n$/u);
  }
});

test('preflight retries temporary JWKS failures before any provider calls', () => {
  for (const config of cases) {
    for (const checkOnly of [true, false]) {
      const result = simulateDeployment(config, 'recover', checkOnly);
      assert.equal(result.status, 0, result.stderr);
      assert.deepEqual(result.stdout.trim().split('\n').slice(0, -1), [
        'GET',
        'GET',
        'GET',
        ...(checkOnly ? [] : config.actions),
      ]);
      assert.match(result.stderr, /timeout.*Retrying in 1s/u);
      assert.match(result.stderr, /HTTP 503.*Retrying in 2s/u);
    }
    const failed = simulateDeployment(config, 'unavailable');
    assert.equal(failed.status, 1);
    assert.equal(failed.stdout, 'GET\nGET\nGET\n');
    assert.match(failed.stderr, /Edge JWKS unavailable after 3 attempts/u);
  }
});

test('stale bundles, redirects, access denials and invalid JWKS stop deployment immediately', () => {
  for (const config of cases) {
    for (const scenario of ['stale', 'redirect', 'denied', 'malformed', 'invalid', 'off-curve']) {
      const result = simulateDeployment(config, scenario);
      assert.equal(result.status, 1);
      assert.equal(result.stdout, scenario === 'stale' ? '' : 'GET\n');
      assert.match(result.stderr, scenario === 'stale' ? /bundle/u : /Edge JWKS/u);
    }
  }
});

test('Makers creates a mainland project without an ID and preserves it on upload failure', () => {
  const eo = cases.find(({ provider }) => provider === 'EdgeOne');
  assert.ok(eo);
  for (const scenario of ['new', 'upload-failure']) {
    const result = simulateDeployment(eo, scenario);
    assert.equal(result.status, scenario === 'new' ? 0 : 1, result.stderr);
    assert.match(result.stdout, /^GET\ncreate\n.*MAKERS_PROJECT_ID=new-id.*\npublish\n/u);
    if (scenario === 'upload-failure') assert.match(result.stderr, /before retrying/u);
  }
});

test('Makers blocks conflicting updates and reports failed or uncertain deployments', () => {
  const eo = cases.find(({ provider }) => provider === 'EdgeOne');
  assert.ok(eo);
  for (const [scenario, expected, last] of [
    ['duplicate', /duplicate name/u, 'create'],
    ['wrong', /mainland/u, 'get'],
    ['shared', /Production record/u, 'variables'],
    ['env-error', /environment check/u, 'update'],
    ['timeout', /timeout/u, 'publish'],
    ['failed', /deployment failed/u, 'publish'],
  ] as const) {
    const result = simulateDeployment(eo, scenario);
    assert.equal(result.status, 1);
    assert.match(result.stderr, expected);
    assert.equal(result.stdout.trim().split('\n').at(-1), last);
  }
});

test('Cloudflare errors stop deployment without logging payloads or exceptions', () => {
  for (const config of cases.filter(({ provider }) => provider === 'Cloudflare')) {
    for (const [scenario, expected] of Object.entries({
      rejected: /HTTP 403/u,
      uncertain: /result unknown/u,
      error: /rejected/u,
    })) {
      const result = simulateDeployment(config, scenario);
      assert.equal(result.status, 1);
      assert.equal(result.stdout, `GET\n${config.actions[0]}\n`);
      assert.match(result.stderr, expected);
    }
  }
});

test('deployment commands report all invalid inputs before reading bundles or contacting a provider', () => {
  const cases = [
    {
      script: 'deploy-cf.mjs',
      env: {
        CLOUDFLARE_ACCOUNT_ID: 'private/value',
        EDGE_JWKS_URL: 'https://127.0.0.1:10206/.well-known/heyblog-edge-jwks.json',
      },
      fields: [
        'CLOUDFLARE_ACCOUNT_ID',
        'CLOUDFLARE_API_TOKEN',
        'CLOUDFLARE_WORKER_NAME',
        'EDGE_JWKS_URL',
      ],
    },
    {
      script: 'deploy-eo.mjs',
      env: {
        MAKERS_PROJECT_ID: 'private/value',
        EDGE_JWKS_URL: 'https://example.org/.well-known/heyblog-proof-jwks.json',
      },
      fields: ['MAKERS_API_TOKEN', 'MAKERS_PROJECT_NAME', 'MAKERS_PROJECT_ID', 'EDGE_JWKS_URL'],
    },
  ];
  for (const { script, env, fields } of cases) {
    const result = spawnSync(
      process.execPath,
      [fileURLToPath(new URL(`../scripts/${script}`, import.meta.url))],
      { env, encoding: 'utf8' },
    );
    assert.equal(result.status, 1);
    const [, ...problems] = result.stderr.trim().split('\n');
    assert.deepEqual(
      problems.map((line) => line.split(' ')[0]),
      fields,
    );
    assert.doesNotMatch(result.stderr, /private\/value/u);
  }
});
