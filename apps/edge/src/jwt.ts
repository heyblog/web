import { z } from 'zod';

import { authFailure } from './api-request.ts';
import { base64url, base64urlPattern, decodeBase64url } from './base64url.ts';
import { type ES256Verifier, keyID, type KeyProvider } from './jwks.ts';
import type { Platform } from './protocol.ts';

const edgeClaims = z.strictObject({
  aud: z.string(),
  platform: z.enum(['CF', 'EO']),
  purpose: z.enum(['execute', 'pair']),
  iat: z.int().positive(),
  exp: z.int().positive(),
  jti: z.uuid(),
  binding: z.string().length(43).regex(base64urlPattern),
});

function decodeJSON(value: string): unknown {
  const bytes = decodeBase64url(value);
  if (!bytes) return null;
  try {
    return JSON.parse(new TextDecoder('utf-8', { fatal: true }).decode(bytes));
  } catch {
    return null;
  }
}

export function canonicalAudience(requestURL: string): string | null {
  try {
    const url = new URL(requestURL);
    if (url.protocol !== 'https:' || url.search || url.hash) return null;
    return `https://${url.host}/v1/execute`;
  } catch {
    return null;
  }
}

export async function verifyES256(verify: ES256Verifier, ...input: Parameters<ES256Verifier>) {
  try {
    return await verify(...input);
  } catch {
    return null;
  }
}

export function parseJWT(token: string, type: 'edge+jwt' | 'JWT') {
  if (token.length > 8192) return null;
  const parts = token.split('.');
  const [header, payload, raw] = parts;
  if (parts.length !== 3 || !header || !payload || !raw) return null;
  const parsed = z
    .strictObject({ typ: z.literal(type), alg: z.literal('ES256'), kid: keyID })
    .safeParse(decodeJSON(header));
  const signature = decodeBase64url(raw);
  if (!parsed.success || signature?.length !== 64) return null;
  const data = new TextEncoder().encode(header + '.' + payload);
  return {
    kid: parsed.data.kid,
    payload: decodeJSON(payload),
    valid: (key: ES256Verifier) => verifyES256(key, signature, data),
  };
}

export class KeysUnavailable extends Error {}

export async function verifyJWT(
  token: string,
  lookup: KeyProvider,
  expected: {
    readonly aud: string;
    readonly platform: Platform;
    readonly purpose: 'execute' | 'pair';
    readonly signal: AbortSignal | undefined;
  },
) {
  const parsed = parseJWT(token, 'edge+jwt');
  if (!parsed) return null;
  const claims = edgeClaims.safeParse(parsed.payload);
  if (!claims.success) return null;
  const payload = claims.data;
  const now = Math.floor(Date.now() / 1000);
  if (
    payload.aud !== expected.aud ||
    payload.platform !== expected.platform ||
    payload.purpose !== expected.purpose ||
    payload.exp <= payload.iat ||
    payload.exp - payload.iat > 60 ||
    payload.iat > now + 5 ||
    payload.exp <= now
  )
    return null;
  const result = await lookup(parsed.kid, expected.purpose === 'pair', expected.signal);
  if ('error' in result) {
    if (result.error === 'unavailable') throw new KeysUnavailable();
    if (expected.purpose === 'pair') authFailure('pair', result.error);
    return null;
  }
  const valid = await parsed.valid(result.key);
  if (!valid) {
    if (expected.purpose === 'pair')
      authFailure('pair', valid === null ? 'verify_failed' : 'invalid_signature');
    return null;
  }
  if (payload.exp <= Date.now() / 1000) {
    if (expected.purpose === 'pair') authFailure('pair', 'expired');
    return null;
  }
  return { ...payload, kid: parsed.kid, jwks: result.jwks };
}

export async function requestBinding(request: {
  method: string;
  url: string;
  headers: Record<string, string>;
}): Promise<string | null> {
  let proof = '';
  let seen = false;
  for (const [name, value] of Object.entries(request.headers)) {
    if (name.toLowerCase() !== 'x-heyblog-proof') continue;
    if (seen) return null;
    seen = true;
    proof = value;
  }
  const digest = await crypto.subtle.digest(
    'SHA-256',
    new TextEncoder().encode(`${request.method}\n${request.url}\n${proof}`).buffer,
  );
  return base64url(new Uint8Array(digest));
}
