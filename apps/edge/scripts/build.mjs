import { build } from 'esbuild';

export const makersRoute = 'edge-functions/v1/[[default]].js';

export async function buildExecutor(platform, write) {
  const cloudflare = platform === 'cloudflare';
  return build({
    entryPoints: [`src/${platform}.ts`],
    bundle: true,
    format: 'esm',
    platform: 'browser',
    target: 'es2022',
    outfile: cloudflare ? 'dist/cloudflare.mjs' : `dist/edgeone/${makersRoute}`,
    write,
  });
}

if (import.meta.main) {
  await Promise.all([buildExecutor('cloudflare', true), buildExecutor('edgeone', true)]);
}
