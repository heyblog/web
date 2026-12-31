import { z } from 'zod';

import { type ApiFetch, apiRequest, authFailure } from './api-request.ts';
import { Deadline } from './deadline.ts';
import { diagnoseEdge, type Diagnostics } from './diagnostics.ts';
import { edgeKeys } from './edge-keys.ts';
import { createKeyProvider, edgeJWKSURL, type KeyProvider } from './jwks.ts';
import type { Platform } from './protocol.ts';
import { readJSON } from './response.ts';

const next = z.strictObject({
  url: z.string().url().max(8192),
  attempt: z.uuid(),
  token: z.string().max(8192),
  headers: z.record(z.string().max(128), z.string().max(8192)),
});
export type EdgeAuth = {
  readonly advance: (
    input: {
      url: string;
      continuation: string;
      location: string;
      durationMs: number;
      dnsMs?: number;
      fetchMs?: number;
      authMs?: number;
      status: number;
    },
    signal?: AbortSignal,
  ) => Promise<z.infer<typeof next>>;
  readonly url: string;
  readonly lookup: KeyProvider;
  readonly diagnose: () => Promise<Diagnostics>;
  readonly challenge: (
    platform: Platform,
    aud: string,
    signal?: AbortSignal,
  ) => Promise<string | null>;
  readonly consume: (
    token: string,
    signal?: AbortSignal,
    setContinuation?: (key: string) => void,
  ) => Promise<204 | 401 | 429 | 503>;
};
const challenge = z.object({ challenge: z.string().regex(/^[A-Za-z0-9_-]{43}$/u) });

// Each adapter instance owns one cache. A changed or invalid binding drops the old trust root.
export function edgeAuth(send?: ApiFetch) {
  const options = { ...edgeKeys, send };
  let current: EdgeAuth | undefined;
  return (setting: unknown) => {
    if (current && current.url === setting) return current;
    const parsed = edgeJWKSURL.safeParse(setting);
    if (!parsed.success) {
      current = undefined;
      authFailure('binding', 'invalid_url');
      return undefined;
    }
    const origin = new URL(parsed.data).origin;
    current = {
      url: parsed.data,
      diagnose: () => diagnoseEdge(parsed.data, options),
      lookup: createKeyProvider(parsed.data, 'edge', options),
      challenge: (platform, aud, signal) => {
        const deadline = new Deadline();
        return apiRequest(
          'challenge',
          origin + '/api/edge/challenge',
          jsonPost({ platform, aud }),
          deadline,
          signal,
          async (response) => {
            if (response.status !== 200) throw new Error('Challenge rejected');
            return challenge.parse(await readJSON(response, 1024, deadline)).challenge;
          },
          send,
        ).catch(() => null);
      },
      advance: (input, signal) => {
        const deadline = new Deadline();
        return apiRequest(
          'advance',
          origin + '/api/edge/advance',
          jsonPost(input),
          deadline,
          signal,
          async (response) => {
            if (response.status !== 200) throw new Error('Next hop denied');
            return next.parse(await readJSON(response, 256 * 1024, deadline));
          },
          send,
        );
      },
      consume: (token, signal, setContinuation) =>
        apiRequest<204 | 401 | 429>(
          'consume',
          origin + '/api/edge/consume',
          jsonPost({ token }),
          new Deadline(),
          signal,
          ({ status, headers }) => {
            if (status === 204) setContinuation?.(headers.get('X-HeyBlog-Continuation') ?? '');
            if (status === 204 || status === 401 || status === 429) return status;
            if (status === 409) return 401;
            throw new Error('Consumption failed');
          },
          send,
        ).catch(() => 503 as const),
    };
    return current;
  };
}

function jsonPost(body: Record<string, string | number>): RequestInit {
  return {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  };
}
