import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { test } from 'node:test';

test('successful deployments report the provider without exposing deployment settings', () => {
  const cases = [
    {
      script: 'deploy-cf.mjs',
      provider: 'Cloudflare',
      env: {
        CLOUDFLARE_ACCOUNT_ID: 'testaccount',
        CLOUDFLARE_API_TOKEN: 'test-api-token',
        CLOUDFLARE_WORKER_NAME: 'test-worker',
        EDGE_TRUSTED_PUBLIC_KEYS: JSON.stringify([
          {
            kty: 'EC',
            crv: 'P-256',
            alg: 'ES256',
            use: 'sig',
            kid: '11111111-1111-4111-8111-111111111111',
            x: 'a'.repeat(43),
            y: 'b'.repeat(43),
          },
        ]),
      },
    },
    {
      script: 'deploy-eo.mjs',
      provider: 'EdgeOne',
      env: {
        TENCENT_SECRET_ID: 'test-secret-id',
        TENCENT_SECRET_KEY: 'test-secret-key',
        EDGEONE_ZONE_ID: 'test-zone',
        EDGEONE_FUNCTION_ID: 'test-function',
        EDGE_TRUSTED_PUBLIC_KEYS: JSON.stringify([
          {
            kty: 'EC',
            crv: 'P-256',
            alg: 'ES256',
            use: 'sig',
            kid: '11111111-1111-4111-8111-111111111111',
            x: 'a'.repeat(43),
            y: 'b'.repeat(43),
          },
        ]),
      },
    },
  ];
  const simulateDeployment = `
    import fs from 'node:fs/promises';
    import { syncBuiltinESMExports } from 'node:module';
    const readFile = fs.readFile;
    fs.readFile = async (path, options) => path.startsWith('dist/') ? '' : readFile(path, options);
    syncBuiltinESMExports();
    globalThis.fetch = async () => Response.json({ success: true, Response: {} });
    await import('./scripts/' + process.argv[1]);
  `;
  for (const { script, provider, env } of cases) {
    const result = spawnSync(
      process.execPath,
      ['--input-type=module', '--eval', simulateDeployment, script],
      { cwd: new URL('../', import.meta.url), env, encoding: 'utf8' },
    );
    assert.equal(result.status, 0, result.stderr);
    assert.ok(result.stdout.includes(provider));
    for (const value of Object.values(env)) {
      assert.ok(!result.stdout.includes(value) && !result.stderr.includes(value));
    }
  }
});

test('deployment commands report all invalid inputs before reading bundles or contacting a provider', () => {
  const cases = [
    {
      script: 'deploy-cf.mjs',
      env: { CLOUDFLARE_ACCOUNT_ID: 'private/value' },
      fields: [
        'CLOUDFLARE_ACCOUNT_ID',
        'CLOUDFLARE_API_TOKEN',
        'CLOUDFLARE_WORKER_NAME',
        'EDGE_TRUSTED_PUBLIC_KEYS',
      ],
    },
    {
      script: 'deploy-eo.mjs',
      env: { TENCENT_SECRET_KEY: 'private/value' },
      fields: [
        'TENCENT_SECRET_ID',
        'EDGEONE_ZONE_ID',
        'EDGEONE_FUNCTION_ID',
        'EDGE_TRUSTED_PUBLIC_KEYS',
      ],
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
