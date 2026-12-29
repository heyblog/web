import { z } from 'zod';

import { type ApiFetch, apiRequest, KeyReadError } from './api-request.ts';
import { base64url, decodeBase64url } from './base64url.ts';
import { Deadline } from './deadline.ts';
import { readJSON } from './response.ts';

const ttl = 300_000;
const staleGrace = 60_000;
const maxBytes = 64 * 1024;
export const keyID = z.uuid();
const publicKey = z.strictObject({
  kty: z.literal('EC'),
  crv: z.literal('P-256'),
  alg: z.literal('ES256'),
  use: z.literal('sig'),
  kid: keyID,
  x: z.string(),
  y: z.string(),
});
export type TrustedPublicKey = z.infer<typeof publicKey>;
type Audience = 'edge' | 'proof';

function validURL(value: string, audience: Audience) {
  try {
    const url = new URL(value);
    return (
      url.protocol === 'https:' &&
      value === url.origin + '/.well-known/heyblog-' + audience + '-jwks.json'
    );
  } catch {
    return false;
  }
}

export const edgeJWKSURL = z.string().refine((value) => validURL(value, 'edge'), {
  message:
    'must be an HTTPS URL ending in /.well-known/heyblog-edge-jwks.json without credentials, query or fragment',
});

export type ES256Verifier = (
  signature: Uint8Array<ArrayBuffer>,
  message: Uint8Array<ArrayBuffer>,
) => boolean | Promise<boolean>;

export type KeyOptions = {
  readonly send?: ApiFetch | undefined;
  readonly importPoint: (point: Uint8Array<ArrayBuffer>) => ES256Verifier | Promise<ES256Verifier>;
};

type Snapshot = {
  readonly keys: Map<string, ES256Verifier>;
  readonly etag: string;
  readonly refreshed: number;
  readonly cache: 'refreshed' | 'revalidated';
};

type Lookup =
  | { error: 'unknown_kid' | 'unavailable' }
  | {
      key: ES256Verifier;
      jwks: {
        etag: string;
        refreshed_at: string;
        cache: 'refreshed' | 'revalidated' | 'hit' | 'stale';
      };
    };
export type KeyProvider = (kid: string, force: boolean, signal?: AbortSignal) => Promise<Lookup>;

function coordinate(value: string) {
  const bytes = value.length === 43 ? decodeBase64url(value) : null;
  if (bytes?.length !== 32 || base64url(bytes) !== value) throw new KeyReadError('invalid_key');
  return bytes;
}

export async function importPublicKey(
  jwk: Pick<TrustedPublicKey, 'x' | 'y'>,
  { importPoint }: KeyOptions,
) {
  // SEC 1 uncompressed P-256 point for runtimes that require a binary key.
  const point = new Uint8Array(65);
  point[0] = 0x04;
  point.set(coordinate(jwk.x), 1);
  point.set(coordinate(jwk.y), 33);
  try {
    return await importPoint(point);
  } catch {
    throw new KeyReadError('key_import_failed');
  }
}

async function readKeys(
  response: Response,
  audience: Audience,
  deadline: Deadline,
  options: KeyOptions,
) {
  const schema = z.strictObject({ keys: z.array(publicKey).max(audience === 'edge' ? 6 : 256) });
  const keys = new Map<string, ES256Verifier>();
  for (const jwk of schema.parse(await readJSON(response, maxBytes, deadline)).keys) {
    if (keys.has(jwk.kid)) throw new Error('Duplicate JWKS key ID');
    keys.set(jwk.kid, await importPublicKey(jwk, options));
  }
  return keys;
}

async function refresh(
  url: string,
  audience: Audience,
  current: Snapshot | undefined,
  deadline: Deadline,
  options: KeyOptions,
  timeoutMs?: number,
): Promise<Snapshot> {
  const headers = new Headers({ Accept: 'application/jwk-set+json', 'Cache-Control': 'no-cache' });
  if (current?.etag) headers.set('If-None-Match', current.etag);
  return apiRequest<Snapshot>(
    'jwks',
    url,
    { headers },
    deadline,
    undefined,
    async (response) => {
      const etag = response.headers.get('ETag') ?? '';
      if (response.status === 304 && current?.etag && (!etag || etag === current.etag))
        return { ...current, refreshed: Date.now(), cache: 'revalidated' };
      if (response.status !== 200 || etag.length > 256) throw new Error('Invalid JWKS response');
      const keys = await readKeys(response, audience, deadline, options);
      return { keys, etag, refreshed: Date.now(), cache: 'refreshed' };
    },
    options.send,
    timeoutMs,
  );
}

// A new installation can publish an empty set until the first pairing key is issued.
export async function checkEdgeJWKS(
  url: string,
  options: KeyOptions,
  timeoutMs?: number,
): Promise<number> {
  const snapshot = await refresh(
    edgeJWKSURL.parse(url),
    'edge',
    undefined,
    new Deadline(),
    options,
    timeoutMs,
  );
  return snapshot.keys.size;
}

export function createKeyProvider(
  url: string,
  audience: Audience,
  options: KeyOptions,
): KeyProvider {
  if (!validURL(url, audience)) throw new Error('Invalid JWKS URL');
  let current: Snapshot | undefined;
  type Flight = { deadline: Deadline; result: Promise<Snapshot>; waiters: number };
  let pending: Flight | undefined;
  let failedUntil = 0;
  let missingUntil = 0;
  let reportAt = Date.now() + 60_000;
  const counts = { hits: 0, refreshes: 0, revalidated: 0, failures: 0 };
  function start(): Flight {
    const deadline = new Deadline();
    counts.refreshes++;
    const result = refresh(url, audience, current, deadline, options)
      .then(
        (snapshot) => {
          if (deadline.aborted) throw new Error('Refresh cancelled');
          if (snapshot.cache === 'revalidated') counts.revalidated++;
          current = snapshot;
          failedUntil = missingUntil = 0;
          return snapshot;
        },
        (error: unknown) => {
          counts.failures++;
          if (pending?.deadline === deadline) failedUntil = Date.now() + 1000;
          throw error;
        },
      )
      .finally(() => {
        if (pending?.deadline === deadline) pending = undefined;
      });
    return { deadline, result, waiters: 0 };
  }
  async function join(signal?: AbortSignal) {
    const flight = (pending ??= start());
    flight.waiters++;
    const release = () => {
      signal?.removeEventListener('abort', release);
      if (--flight.waiters === 0 && pending === flight) {
        pending = undefined;
        flight.deadline.abort();
      }
    };
    signal?.addEventListener('abort', release, { once: true });
    try {
      return await flight.result;
    } finally {
      if (!signal?.aborted) release();
    }
  }
  return async (kid, force, signal) => {
    if (signal?.aborted) return { error: 'unavailable' };
    const now = Date.now();
    if (now >= reportAt) {
      console.info(JSON.stringify({ event: 'jwks_cache', audience, ...counts }));
      counts.hits = counts.refreshes = counts.revalidated = counts.failures = 0;
      reportAt = now + 60_000;
    }
    let cache: 'hit' | 'stale' | Snapshot['cache'] = 'hit';
    if (force || !current?.keys.has(kid) || now - current.refreshed >= ttl) {
      if (!force && !pending && now < missingUntil && !current?.keys.has(kid))
        return { error: 'unknown_kid' };
      if (force || pending || now >= failedUntil) {
        try {
          cache = (await join(signal)).cache;
        } catch {
          cache = 'stale';
        }
      } else cache = 'stale';
      if (
        cache === 'stale' &&
        (force || !current?.keys.has(kid) || Date.now() - current.refreshed >= ttl + staleGrace)
      )
        return { error: 'unavailable' };
    } else counts.hits++;
    if (!current || signal?.aborted) return { error: 'unavailable' };
    const key = current.keys.get(kid);
    if (!key) {
      missingUntil = Date.now() + 1000;
      return { error: 'unknown_kid' };
    }
    return {
      key,
      jwks: { etag: current.etag, refreshed_at: new Date(current.refreshed).toISOString(), cache },
    };
  };
}
