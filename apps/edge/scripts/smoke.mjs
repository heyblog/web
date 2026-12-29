import { Deadline } from '../src/deadline.ts';
import { edgeDiagnostics } from '../src/diagnostics.ts';
import { readJSON } from '../src/response.ts';

import { fail, publicHost } from './deployment-env.mjs';

const [platform, endpoint, ...extra] = process.argv.slice(2);
const origin = URL.canParse(endpoint) ? new URL(endpoint).origin : '';
if (
  extra.length ||
  !['CF', 'EO'].includes(platform) ||
  endpoint !== origin + '/v1/execute' ||
  !origin.startsWith('https://') ||
  !publicHost(origin)
) {
  fail('Run deploy:smoke with CF or EO and the public HTTPS URL ending in /v1/execute.');
}

function reportDiagnostics(value) {
  const result = edgeDiagnostics.safeParse(value);
  if (!result.success)
    fail(
      `Missing or invalid ${platform} diagnostics. Check the deployed bundle and X-HeyBlog-Smoke header.`,
    );
  const { publicKey, verify, jwks, keyCount, dns } = result.data;
  console.log(`${platform} P-256 public key import: ${publicKey}`);
  console.log(`${platform} ES256 fixed vector: ${verify}`);
  console.log(`${platform} live JWKS: ${jwks} (keys imported: ${keyCount})`);
  console.log(platform + ' DNS (A/AAAA): ' + dns);
  if (dns !== 'ok')
    fail(platform + ' DNS check failed. Check the resolver and the reported stage.');
  if (publicKey !== 'ok' || verify !== 'ok' || jwks !== 'ok' || !keyCount)
    fail(`${platform} diagnostics failed. Check the reported stages before pairing.`);
}

async function check(method, path, status) {
  const deadline = new Deadline();
  const name = `${method} ${path}`;
  const diagnose = path === '/v1/pair/challenge';
  try {
    await deadline.run(12000, undefined, async () => {
      const response = await fetch(origin + path, {
        method,
        headers: diagnose ? { 'X-HeyBlog-Smoke': '1' } : {},
        redirect: 'manual',
        credentials: 'omit',
        cache: 'no-store',
        signal: deadline.signal,
      });
      try {
        if (response.status !== status)
          fail(
            `${name} returned HTTP ${response.status}. Expected ${status}. Check routing and the API binding.`,
          );
        if (diagnose) {
          const data = await readJSON(response, 1024, deadline);
          if (
            data?.platform !== platform ||
            typeof data.challenge !== 'string' ||
            !/^[A-Za-z0-9_-]{43}$/u.test(data.challenge)
          )
            fail('Invalid pairing challenge. Check the selected platform and API binding.');
          reportDiagnostics(data.diagnostics);
        }
      } finally {
        await response.body?.cancel().catch(() => {});
      }
    });
  } catch {
    fail(`${name} could not be verified. Check HTTPS connectivity and the executor response.`);
  }
  console.log(`${name} HTTP ${status}`);
}
await check('GET', '/v1/execute', 404);
await check('POST', '/v1/execute', 401);
await check('POST', '/v1/pair/verify', 401);
await check('POST', '/v1/pair/challenge', 200);
console.log(
  `${platform} routes and challenge verified. Complete signed pairing in the admin console.`,
);
