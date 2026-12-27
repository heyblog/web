import { z } from 'zod';

import { keyID, type KeyProvider } from './jwks.ts';
import type { Platform } from './protocol.ts';

const base64urlPattern = /^[A-Za-z0-9_-]+$/u;
const edgeClaims = z.strictObject({
  aud: z.string(),
  platform: z.enum(['CF', 'EO']),
  purpose: z.enum(['execute', 'pair']),
  iat: z.int().positive(),
  exp: z.int().positive(),
  jti: z.uuid(),
  binding: z.string().length(43).regex(base64urlPattern),
});

function decode(value: string): Uint8Array<ArrayBuffer> | null {
  if (!value || !base64urlPattern.test(value)) return null;
  const normalized = value
    .replaceAll('-', '+')
    .replaceAll('_', '/')
    .padEnd(Math.ceil(value.length / 4) * 4, '=');
  try {
    const binary = atob(normalized);
    return Uint8Array.from(binary, (character) => character.charCodeAt(0));
  } catch {
    return null;
  }
}

function decodeJSON(value: string): unknown {
  const bytes = decode(value);
  if (!bytes) return null;
  try {
    return JSON.parse(new TextDecoder('utf-8', { fatal: true }).decode(bytes));
  } catch {
    return null;
  }
}

export function base64url(value: Uint8Array): string {
  return btoa(String.fromCharCode(...value))
    .replaceAll('+', '-')
    .replaceAll('/', '_')
    .replaceAll('=', '');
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

export function parseJWT(token: string, type: 'edge+jwt' | 'JWT') {
  if (token.length > 8192) return null;
  const parts = token.split('.');
  const [header, payload, raw] = parts;
  if (parts.length !== 3 || !header || !payload || !raw) return null;
  const parsed = z
    .strictObject({ typ: z.literal(type), alg: z.literal('ES256'), kid: keyID })
    .safeParse(decodeJSON(header));
  const signature = decode(raw);
  if (!parsed.success || signature?.length !== 64) return null;
  const data = new TextEncoder().encode(header + '.' + payload);
  return {
    kid: parsed.data.kid,
    payload: decodeJSON(payload),
    async valid(key: CryptoKey) {
      try {
        return await crypto.subtle.verify({ name: 'ECDSA', hash: 'SHA-256' }, key, signature, data);
      } catch {
        return false;
      }
    },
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
    readonly signal: AbortSignal;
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
  if ('error' in result && result.error === 'unavailable') throw new KeysUnavailable();
  if ('error' in result || !(await parsed.valid(result.key)) || payload.exp <= Date.now() / 1000)
    return null;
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
    new TextEncoder().encode(`${request.method}\n${request.url}\n${proof}`),
  );
  return base64url(new Uint8Array(digest));
}
