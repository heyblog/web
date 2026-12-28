import { z } from 'zod';

import { createKeyProvider, type ES256Verifier } from './jwks.ts';
import { parseJWT } from './jwt.ts';

const proofClaims = z.strictObject({
  purpose: z.enum(['monitor', 'rss', 'verification', 'probe']),
  method: z.enum(['GET', 'HEAD']),
  platform: z.enum(['CF', 'EO']),
  url: z.string().min(1),
  iat: z.int().positive(),
  exp: z.int().positive(),
  jti: z.uuid(),
  nonce: z.string().min(1).max(256).optional(),
});

export type ProofClaims = z.infer<typeof proofClaims>;
export type ProofRequest = Omit<ProofClaims, 'iat' | 'exp' | 'jti'>;
export type ProofResult =
  | { ok: true; claims: ProofClaims }
  | {
      ok: false;
      error:
        'missing' | 'invalid' | 'expired' | 'unknown_kid' | 'unavailable' | 'mismatch' | 'replay';
    };

function normalize(raw: string) {
  if (raw.length > 8192 || /[\\#\t\r\n]/u.test(raw)) return null;
  // Reject ambiguous paths before URL can silently resolve dot segments.
  const path = /^https?:\/\/[^/?]+([^?]*)/iu.exec(raw)?.[1];
  if (path === undefined) return null;
  try {
    if (
      decodeURIComponent(path)
        .split('/')
        .some((part) => part === '.' || part === '..')
    )
      return null;
    const url = new URL(raw);
    if (url.username || url.password || (url.port && url.port !== '80' && url.port !== '443'))
      return null;
    return url.href;
  } catch {
    return null;
  }
}

async function webCryptoPoint(point: Uint8Array<ArrayBuffer>): Promise<ES256Verifier> {
  const key = await crypto.subtle.importKey(
    'raw',
    point,
    { name: 'ECDSA', namedCurve: 'P-256' },
    false,
    ['verify'],
  );
  return (signature, data) =>
    crypto.subtle.verify(
      { name: 'ECDSA', hash: { name: 'SHA-256' } },
      key,
      signature.buffer,
      data.buffer,
    );
}

/** Create once per site. The optional callback must atomically consume the ID and challenge until expiry. */
export function createProofVerifier(
  url: string,
  consume?: (jti: string, exp: number, nonce?: string) => Promise<boolean>,
) {
  const lookup = createKeyProvider(url, 'proof', { importPoint: webCryptoPoint });
  return async (token: string, expected: ProofRequest): Promise<ProofResult> => {
    if (!token) return { ok: false, error: 'missing' };
    const parsed = parseJWT(token, 'JWT');
    if (!parsed) return { ok: false, error: 'invalid' };
    const payload = proofClaims.safeParse(parsed.payload);
    if (!payload.success) return { ok: false, error: 'invalid' };
    const claims = payload.data;
    if (
      claims.exp - claims.iat < 60 ||
      claims.exp - claims.iat > 300 ||
      claims.iat > Date.now() / 1000
    )
      return { ok: false, error: 'invalid' };
    const result = await lookup(parsed.kid, false);
    if ('error' in result) return { ok: false, error: result.error };
    if (!(await parsed.valid(result.key))) return { ok: false, error: 'invalid' };
    if (claims.exp <= Date.now() / 1000) return { ok: false, error: 'expired' };
    if (
      claims.purpose !== expected.purpose ||
      claims.method !== expected.method ||
      claims.platform !== expected.platform ||
      claims.url !== normalize(expected.url) ||
      (expected.nonce !== undefined && claims.nonce !== expected.nonce)
    )
      return { ok: false, error: 'mismatch' };
    try {
      if (consume && !(await consume(claims.jti, claims.exp, claims.nonce)))
        return { ok: false, error: 'replay' };
    } catch {
      return { ok: false, error: 'unavailable' };
    }
    if (claims.exp <= Date.now() / 1000) return { ok: false, error: 'expired' };
    return { ok: true, claims };
  };
}
