import { z } from 'zod';

import { readJSON } from './response.ts';

const ttl = 300_000;
const staleGrace = 60_000;
const maxBytes = 64 * 1024;
const coordinate = z.string().regex(/^[A-Za-z0-9_-]{43}$/u);
export const keyID = z.uuid();
const publicKey = z.strictObject({
  kty: z.literal('EC'),
  crv: z.literal('P-256'),
  alg: z.literal('ES256'),
  use: z.literal('sig'),
  kid: keyID,
  x: coordinate,
  y: coordinate,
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

type Snapshot = {
  readonly keys: Map<string, CryptoKey>;
  readonly etag: string;
  readonly refreshed: number;
  readonly cache: 'refreshed' | 'revalidated';
};

type Lookup =
  | { error: 'unknown_kid' | 'unavailable' }
  | {
      key: CryptoKey;
      jwks: {
        etag: string;
        refreshed_at: string;
        cache: 'refreshed' | 'revalidated' | 'hit' | 'stale';
      };
    };
export type KeyProvider = (kid: string, force: boolean, signal?: AbortSignal) => Promise<Lookup>;

async function readKeys(response: Response, audience: Audience) {
  const schema = z.strictObject({ keys: z.array(publicKey).max(audience === 'edge' ? 6 : 256) });
  const keys = new Map<string, CryptoKey>();
  for (const jwk of schema.parse(await readJSON(response, maxBytes)).keys) {
    if (keys.has(jwk.kid)) throw new Error('Duplicate JWKS key ID');
    const key = await crypto.subtle.importKey(
      'jwk',
      jwk,
      { name: 'ECDSA', namedCurve: 'P-256' },
      false,
      ['verify'],
    );
    keys.set(jwk.kid, key);
  }
  return keys;
}

async function refresh(
  url: string,
  audience: Audience,
  current: Snapshot | undefined,
  controller: AbortController,
): Promise<Snapshot> {
  const headers = new Headers({ Accept: 'application/jwk-set+json', 'Cache-Control': 'no-cache' });
  if (current?.etag) headers.set('If-None-Match', current.etag);
  const timer = setTimeout(() => controller.abort(), 3000);
  let response: Response | undefined;
  try {
    response = await fetch(url, {
      headers,
      redirect: 'error',
      credentials: 'omit',
      cache: 'no-store',
      signal: controller.signal,
    });
    const etag = response.headers.get('ETag') ?? '';
    if (response.status === 304 && current?.etag && (!etag || etag === current.etag))
      return { ...current, refreshed: Date.now(), cache: 'revalidated' };
    if (response.status !== 200 || etag.length > 256) throw new Error('Invalid JWKS response');
    const keys = await readKeys(response, audience);
    return { keys, etag, refreshed: Date.now(), cache: 'refreshed' };
  } finally {
    clearTimeout(timer);
    await response?.body?.cancel().catch(() => {});
  }
}

// A new installation can publish an empty set until the first pairing key is issued.
export async function checkEdgeJWKS(url: string): Promise<number> {
  const snapshot = await refresh(edgeJWKSURL.parse(url), 'edge', undefined, new AbortController());
  return snapshot.keys.size;
}

export function createKeyProvider(url: string, audience: Audience): KeyProvider {
  if (!validURL(url, audience)) throw new Error('Invalid JWKS URL');
  let current: Snapshot | undefined;
  type Flight = { controller: AbortController; result: Promise<Snapshot>; waiters: number };
  let pending: Flight | undefined;
  let failedUntil = 0;
  let missingUntil = 0;
  let reportAt = Date.now() + 60_000;
  const counts = { hits: 0, refreshes: 0, revalidated: 0, failures: 0 };
  function start(): Flight {
    const controller = new AbortController();
    counts.refreshes++;
    const result = refresh(url, audience, current, controller)
      .then(
        (snapshot) => {
          if (controller.signal.aborted) throw new Error('Refresh cancelled');
          if (snapshot.cache === 'revalidated') counts.revalidated++;
          current = snapshot;
          failedUntil = missingUntil = 0;
          return snapshot;
        },
        (error: unknown) => {
          counts.failures++;
          if (pending?.controller === controller) failedUntil = Date.now() + 1000;
          throw error;
        },
      )
      .finally(() => {
        if (pending?.controller === controller) pending = undefined;
      });
    return { controller, result, waiters: 0 };
  }
  async function join(signal?: AbortSignal) {
    const flight = (pending ??= start());
    flight.waiters++;
    const release = () => {
      signal?.removeEventListener('abort', release);
      if (--flight.waiters === 0 && pending === flight) {
        pending = undefined;
        flight.controller.abort();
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
