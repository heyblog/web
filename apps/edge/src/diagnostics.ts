import { z } from 'zod';

import { KeyReadError } from './api-request.ts';
import { decodeBase64url } from './base64url.ts';
import { dnsStages } from './dns.ts';
import { checkEdgeJWKS, type ES256Verifier, importPublicKey, type KeyOptions } from './jwks.ts';
import { verifyES256 } from './jwt.ts';

// Public, single-purpose fixture. Never used for authorization or cached as a trusted key.
const vector = {
  x: 'eN6Q2Yh-hqV9BLcxQ-hc0waQJeimg5pbMdeBRre3JZk',
  y: 'HbioV3L-6hHr5wEinZUUxMEcpk5kN_2rUeFcyu9tg2c',
  message: 'heyblog-edge-es256-self-test-v1',
  signature:
    'B5oGLTJUkte7wivwoHnLRlWVU8dkn9qWrpCGW0zzBbvZBQO9AKBjCv3CURQ8f1vLpeq3MFyi3kZAvkuvm7cwQA',
};

const keyDiagnostics = z.strictObject({
  publicKey: z.enum(['ok', 'invalid_key', 'key_import_failed']),
  verify: z.enum(['ok', 'skipped', 'invalid_signature', 'verify_failed', 'invalid_accepted']),
  jwks: z.enum(['ok', 'empty', 'invalid_key', 'key_import_failed', 'unavailable']),
  keyCount: z.int().min(0).max(6),
});
export type Diagnostics = z.infer<typeof keyDiagnostics>;
export const edgeDiagnostics = keyDiagnostics.extend({
  dns: z.enum(['ok', 'dns_timeout', 'dns_nonpublic', 'dns_not_found', 'resolver', ...dnsStages]),
});

async function checkVector(
  options: KeyOptions,
): Promise<Pick<Diagnostics, 'publicKey' | 'verify'>> {
  let key: ES256Verifier;
  try {
    key = await importPublicKey(vector, options);
  } catch (error) {
    return {
      publicKey: error instanceof KeyReadError ? error.reason : 'key_import_failed',
      verify: 'skipped',
    };
  }
  const signature = decodeBase64url(vector.signature);
  if (!signature || signature.length !== 64) return { publicKey: 'ok', verify: 'verify_failed' };
  const message = new TextEncoder().encode(vector.message);
  const valid = await verifyES256(key, signature, message);
  if (valid === null) return { publicKey: 'ok', verify: 'verify_failed' };
  if (!valid) return { publicKey: 'ok', verify: 'invalid_signature' };
  const changed = new TextEncoder().encode(vector.message + '!');
  const invalid = await verifyES256(key, signature, changed);
  if (invalid === null) return { publicKey: 'ok', verify: 'verify_failed' };
  return { publicKey: 'ok', verify: invalid ? 'invalid_accepted' : 'ok' };
}

export async function diagnoseEdge(url: string, options: KeyOptions): Promise<Diagnostics> {
  const vectorResult = await checkVector(options);
  try {
    // Fresh read using the same API transport, isolated from the authorization cache.
    const keyCount = await checkEdgeJWKS(url, options);
    return { ...vectorResult, jwks: keyCount ? 'ok' : 'empty', keyCount };
  } catch (error) {
    const jwks = error instanceof KeyReadError ? error.reason : 'unavailable';
    return { ...vectorResult, jwks, keyCount: 0 };
  }
}
