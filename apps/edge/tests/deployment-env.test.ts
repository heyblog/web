import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { test } from 'node:test';

test('deployment commands report all invalid inputs before reading bundles or contacting a provider', () => {
  const cases = [
    {
      script: 'deploy-cf.mjs',
      env: { CLOUDFLARE_ACCOUNT_ID: 'private/value' },
      fields: [
        'CLOUDFLARE_ACCOUNT_ID',
        'CLOUDFLARE_API_TOKEN',
        'CLOUDFLARE_WORKER_NAME',
        'EDGE_SERVICE_TOKEN',
      ],
    },
    {
      script: 'deploy-eo.mjs',
      env: { TENCENT_SECRET_KEY: 'private/value' },
      fields: ['TENCENT_SECRET_ID', 'EDGEONE_ZONE_ID', 'EDGEONE_FUNCTION_ID'],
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
