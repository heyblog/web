import { build } from 'esbuild';

export async function buildExecutor(platform, write) {
  const cloudflare = platform === 'cloudflare';
  return build({
    entryPoints: [`src/${platform}.ts`],
    bundle: true,
    format: cloudflare ? 'esm' : 'iife',
    platform: 'browser',
    target: 'es2022',
    outfile: cloudflare ? 'dist/cloudflare.mjs' : 'dist/edgeone.js',
    write,
  });
}

if (import.meta.main) {
  await Promise.all([buildExecutor('cloudflare', true), buildExecutor('edgeone', true)]);
}
