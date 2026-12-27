import { z } from 'zod';

import { createKeyProvider, edgeJWKSURL, type KeyProvider } from './jwks.ts';
import type { Platform } from './protocol.ts';
import { readJSON } from './response.ts';

export type EdgeAuth = {
  readonly url: string;
  readonly lookup: KeyProvider;
  readonly challenge: (
    platform: Platform,
    aud: string,
    signal: AbortSignal,
  ) => Promise<string | null>;
  readonly consume: (token: string, signal: AbortSignal) => Promise<204 | 401 | 429 | 503>;
};
const challenge = z.object({ challenge: z.string().regex(/^[A-Za-z0-9_-]{43}$/u) });

async function post<T>(
  origin: string,
  route: 'challenge' | 'consume',
  body: Record<string, string>,
  signal: AbortSignal,
  read: (response: Response) => T | Promise<T>,
): Promise<T | null> {
  if (signal.aborted) return null;
  const controller = new AbortController();
  const cancel = () => controller.abort();
  signal.addEventListener('abort', cancel, { once: true });
  const timer = setTimeout(() => controller.abort(), 3000);
  let response: Response | undefined;
  try {
    response = await fetch(origin + '/api/edge/' + route, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
      cache: 'no-store',
      credentials: 'omit',
      redirect: 'error',
      signal: controller.signal,
    });
    return await read(response);
  } catch {
    return null;
  } finally {
    signal.removeEventListener('abort', cancel);
    clearTimeout(timer);
    await response?.body?.cancel().catch(() => {});
  }
}

// Each adapter instance owns one cache. A changed or invalid binding drops the old trust root.
export function edgeAuth() {
  let current: EdgeAuth | undefined;
  return (setting: unknown) => {
    if (current && current.url === setting) return current;
    const parsed = edgeJWKSURL.safeParse(setting);
    if (!parsed.success) {
      current = undefined;
      return undefined;
    }
    const origin = new URL(parsed.data).origin;
    current = {
      url: parsed.data,
      lookup: createKeyProvider(parsed.data, 'edge'),
      challenge: (platform, aud, signal) =>
        post(origin, 'challenge', { platform, aud }, signal, async (response) => {
          if (response.status !== 200) return null;
          return challenge.parse(await readJSON(response, 1024)).challenge;
        }),
      consume: async (token, signal) =>
        (await post(origin, 'consume', { token }, signal, ({ status }) => {
          switch (status) {
            case 204:
            case 401:
            case 429:
              return status;
            case 409:
              return 401;
            default:
              return 503;
          }
        })) ?? 503,
    };
    return current;
  };
}
