import { spawnSync } from 'node:child_process';
import { existsSync, readFileSync } from 'node:fs';

export function checkPlatform(platform, env, manifest, smoke) {
  if (!['cf', 'eo'].includes(platform)) throw new Error('Choose cf or eo.');
  if (!smoke || (platform === 'eo' && !manifest.devDependencies?.['@edgeone/makers-sdk'])) {
    throw new Error('Select a CI commit with the Edge smoke check and Makers deployment support.');
  }
  const required =
    platform === 'cf'
      ? ['CLOUDFLARE_ACCOUNT_ID', 'CLOUDFLARE_API_TOKEN', 'CLOUDFLARE_WORKER_NAME']
      : ['MAKERS_API_TOKEN', 'MAKERS_PROJECT_ID', 'MAKERS_PROJECT_NAME'];
  for (const key of ['EDGE_JWKS_URL', ...required]) {
    if (!env[key]?.trim()) throw new Error('Set ' + key + ' before deploying.');
  }
}

if (import.meta.main) {
  const { PLATFORM, PUBLISH } = process.env;
  try {
    checkPlatform(
      PLATFORM,
      process.env,
      JSON.parse(readFileSync('apps/edge/package.json', 'utf8')),
      existsSync('apps/edge/scripts/smoke.mjs'),
    );
  } catch (error) {
    console.error(error.message);
    process.exit(1);
  }
  // Deployment performs the same bundle, configuration and live key checks as --check.
  const command = PUBLISH === 'true' ? 'deploy:' : 'deploy:check:';
  const result = spawnSync('pnpm', ['--dir', 'apps/edge', 'run', command + PLATFORM], {
    stdio: 'inherit',
  });
  if (result.error) console.error('Could not start pnpm. Check the repository setup step.');
  process.exitCode = result.status ?? 1;
}
