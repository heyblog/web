import { readFile } from 'node:fs/promises';
import { setTimeout as sleep } from 'node:timers/promises';

import { z } from 'zod';

import { TransientJWKSFailure } from '../src/api-request.ts';
import { edgeKeys } from '../src/edge-keys.ts';
import { checkEdgeJWKS, edgeJWKSURL } from '../src/jwks.ts';
import { publicIP } from '../src/target.ts';

import { buildExecutor } from './build.mjs';

export const requiredSetting = z
  .string({ error: 'is required' })
  .regex(/^[!-~]+$/u, 'must be a nonempty value without spaces or control characters');

export function publicHost(url) {
  const host = new URL(url).hostname.replace(/\.$/u, '');
  if (host.startsWith('[') || /^[\d.]+$/u.test(host)) return publicIP(host);
  return host !== 'localhost' && !host.endsWith('.localhost') && host !== 'api.example.com';
}

const publicOrigin = edgeJWKSURL.pipe(
  z.string().refine(publicHost, 'must use the public API hostname'),
);

export function fail(message) {
  console.error(message);
  process.exit(1);
}

export function deploymentEnvironment(fields) {
  if (process.argv.length > 2 && (process.argv.length !== 3 || process.argv[2] !== '--check'))
    fail('The only supported deployment option is --check.');
  const result = z
    .object({ ...fields, EDGE_JWKS_URL: requiredSetting.pipe(publicOrigin) })
    .safeParse(process.env);
  if (result.success) return result.data;
  const problems = result.error.issues.map((issue) => `${issue.path.join('.')} ${issue.message}`);
  fail(['Invalid deployment environment:', ...problems].join('\n'));
}

async function preflightJWKS(url) {
  const delays = [1000, 2000];
  for (let attempt = 0; ; attempt++) {
    try {
      return await checkEdgeJWKS(url, edgeKeys, 10_000);
    } catch (error) {
      if (!(error instanceof TransientJWKSFailure))
        fail(
          'Cannot validate the Edge JWKS. Check EDGE_JWKS_URL, the HTTP response and the public key set.',
        );
      if (attempt === delays.length)
        fail(
          `Edge JWKS unavailable after ${attempt + 1} attempts (${error.message}). Check HTTPS access from the deployment runner.`,
        );
      console.warn(
        `Edge JWKS request failed (${error.message}). Retrying in ${delays[attempt] / 1000}s.`,
      );
      await sleep(delays[attempt]);
    }
  }
}

export async function checkedBundle(platform, jwksURL) {
  // Compare the exact bytes to be uploaded, even when called outside the mise build task.
  const {
    outputFiles: [expected],
  } = await buildExecutor(platform, false);
  const bundle = await readFile(expected.path).catch(() => null);
  if (!bundle?.equals(expected.contents))
    fail(`Missing or stale ${platform} bundle. Run mise run //apps/edge:build and retry.`);
  if (platform === 'edgeone' && bundle.byteLength > 5 * 1024 * 1024)
    fail('The Makers Edge Function exceeds 5 MiB. Reduce the bundle size before deploying.');
  const count = await preflightJWKS(jwksURL);
  if (process.argv[2] === '--check') {
    console.log(
      `${platform} bundle and settings checked. Edge JWKS contains ${count} keys. No deployment was attempted.`,
    );
    process.exit(0);
  }
  return bundle;
}

export async function providerRequest(action, url, options, accepted) {
  try {
    const response = await fetch(url, {
      ...options,
      signal: AbortSignal.timeout(60000),
      redirect: 'error',
    });
    if (!response.ok || !accepted(await response.json()))
      fail(`${action} rejected (HTTP ${response.status}). Inspect the provider dashboard.`);
  } catch {
    fail(`${action} result unknown. Inspect the provider dashboard before retrying.`);
  }
}
