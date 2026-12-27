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
    actions: ['ModifyFunction', 'HandleFunctionRuntimeEnvironment'],
    env: {
      TENCENT_SECRET_ID: 'test-secret-id',
      TENCENT_SECRET_KEY: 'test-secret-key',
      EDGEONE_ZONE_ID: 'test-zone',
      EDGEONE_FUNCTION_ID: 'test-function',
      EDGE_JWKS_URL: 'https://api.example.test/.well-known/heyblog-edge-jwks.json',
    },
  },
];
// Exercise the command boundary even before dist/ exists. All network I/O is intercepted.
function simulateDeployment(config: (typeof cases)[number], scenario: string, checkOnly = false) {
  const simulate = `
    import fs from 'node:fs/promises';
    import { syncBuiltinESMExports } from 'node:module';
    import { buildExecutor } from './scripts/build.mjs';
    const scenario = process.env.SCENARIO;
    const platform = process.argv[1] === 'deploy-cf.mjs' ? 'cloudflare' : 'edgeone';
    const { outputFiles: [file] } = await buildExecutor(platform, false);
    const readFile = fs.readFile;
    fs.readFile = async (path, options) => path === file.path
      ? Buffer.from(scenario === 'stale' ? 'old bundle' : file.contents)
      : readFile(path, options);
    syncBuiltinESMExports();
    globalThis.fetch = async (url, options) => {
      if (url === process.env.EDGE_JWKS_URL && (options.method ?? 'GET') === 'GET'
          && options.redirect === 'error' && options.credentials === 'omit'
          && !new Headers(options.headers).has('Authorization')) {
        console.log('GET');
        if (scenario === 'unavailable') throw new Error('private/value');
        return Response.json({ keys: scenario === 'invalid' ? [{ d: 'private/value' }] : [] });
      }
      console.log(options.headers['X-TC-Action'] ?? options.method);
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
    const result = simulateDeployment(config, 'success', true);
    assert.equal(result.status, 0, result.stderr);
    assert.match(result.stdout, /^GET\n[^\n]*0 keys[^\n]*\n$/u);
  }
});

test('stale bundles and unavailable or malformed JWKS prevent deployment', () => {
  for (const config of cases) {
    for (const scenario of ['stale', 'unavailable', 'invalid']) {
      const result = simulateDeployment(config, scenario);
      assert.equal(result.status, 1);
      assert.equal(result.stdout, scenario === 'stale' ? '' : 'GET\n');
      assert.match(result.stderr, scenario === 'stale' ? /bundle/u : /Edge JWKS/u);
    }
  }
});

test('provider errors stop deployment without logging payloads or exceptions', () => {
  for (const config of cases) {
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
        TENCENT_SECRET_KEY: 'private/value',
        EDGE_JWKS_URL: 'https://example.org/.well-known/heyblog-proof-jwks.json',
      },
      fields: ['TENCENT_SECRET_ID', 'EDGEONE_ZONE_ID', 'EDGEONE_FUNCTION_ID', 'EDGE_JWKS_URL'],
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
