import { z } from 'zod';

import type { Platform } from './protocol.ts';

const base64urlPattern = /^[A-Za-z0-9_-]+$/u;
const uuidPattern = /^[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/iu;

export const trustedPublicKeySchema = z.strictObject({
  kty: z.literal('EC'),
  crv: z.literal('P-256'),
  alg: z.literal('ES256'),
  use: z.literal('sig'),
  kid: z.string().regex(uuidPattern),
  x: z.string().regex(base64urlPattern).length(43),
  y: z.string().regex(base64urlPattern).length(43),
});
export const trustedPublicKeysSchema = z.array(trustedPublicKeySchema).min(1).max(2);
export type TrustedPublicKey = z.infer<typeof trustedPublicKeySchema>;

type Claims = {
  readonly kid: string;
  readonly aud: string;
  readonly platform: Platform;
  readonly purpose: 'execute' | 'pair';
  readonly iat: number;
  readonly exp: number;
  readonly jti: string;
  readonly binding: string;
};

function decode(value: string): Uint8Array | null {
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

function decodeJSON<T>(value: string): T | null {
  const bytes = decode(value);
  if (!bytes) return null;
  try {
    return JSON.parse(new TextDecoder().decode(bytes)) as T;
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

export function randomChallenge(): string {
  const bytes = new Uint8Array(32);
  crypto.getRandomValues(bytes);
  return base64url(bytes);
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

export function parseTrustedPublicKeys(value: unknown): TrustedPublicKey[] {
  if (typeof value !== 'string') return [];
  try {
    const parsed = trustedPublicKeysSchema.safeParse(JSON.parse(value));
    if (!parsed.success || new Set(parsed.data.map((key) => key.kid)).size !== parsed.data.length)
      return [];
    return parsed.data;
  } catch {
    return [];
  }
}

export async function verifyJWT(
  token: string,
  keys: readonly TrustedPublicKey[],
  expected: {
    readonly aud: string;
    readonly platform: Platform;
    readonly purpose: Claims['purpose'];
  },
): Promise<Claims | null> {
  const parts = token.split('.');
  if (parts.length !== 3 || parts.some((part) => !part || part.length > 8192)) return null;
  const [encodedHeader, encodedPayload, encodedSignature] = parts;
  const header = decodeJSON<{ typ?: unknown; alg?: unknown; kid?: unknown }>(encodedHeader ?? '');
  const payload = decodeJSON<Partial<Claims>>(encodedPayload ?? '');
  const signature = decode(encodedSignature ?? '');
  if (!header || !payload || !signature || signature.length !== 64) return null;
  if (header.typ !== 'edge+jwt' || header.alg !== 'ES256' || typeof header.kid !== 'string')
    return null;
  const key = keys.find((candidate) => candidate.kid === header.kid);
  if (!key) return null;
  if (
    payload.aud !== expected.aud ||
    payload.platform !== expected.platform ||
    payload.purpose !== expected.purpose
  )
    return null;
  if (
    typeof payload.iat !== 'number' ||
    !Number.isInteger(payload.iat) ||
    typeof payload.exp !== 'number' ||
    !Number.isInteger(payload.exp) ||
    typeof payload.jti !== 'string' ||
    !uuidPattern.test(payload.jti) ||
    typeof payload.binding !== 'string' ||
    payload.binding.length > 128 ||
    payload.exp <= payload.iat ||
    payload.exp - payload.iat > 60
  )
    return null;
  const now = Math.floor(Date.now() / 1000);
  if (payload.iat > now + 5 || payload.exp <= now) return null;
  const data = new TextEncoder().encode(`${encodedHeader}.${encodedPayload}`);
  try {
    const imported = await crypto.subtle.importKey(
      'jwk',
      key,
      { name: 'ECDSA', namedCurve: 'P-256' },
      false,
      ['verify'],
    );
    const valid = await crypto.subtle.verify(
      { name: 'ECDSA', hash: 'SHA-256' },
      imported,
      signature as BufferSource,
      data as BufferSource,
    );
    if (!valid) return null;
  } catch {
    return null;
  }
  return {
    kid: key.kid,
    aud: payload.aud,
    platform: payload.platform,
    purpose: payload.purpose,
    iat: payload.iat,
    exp: payload.exp,
    jti: payload.jti,
    binding: payload.binding,
  };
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

export function challengeValid(value: string): boolean {
  return value.length === 43 && base64urlPattern.test(value);
}
