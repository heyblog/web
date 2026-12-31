import { z } from 'zod';

import type { Challenge } from './challenge.ts';

export const requestSchema = z
  .strictObject({
    url: z.string().url().max(8192),
    method: z.enum(['GET', 'HEAD']),
    platform: z.enum(['CF', 'EO']),
    headers: z
      .record(z.string().max(128), z.string().max(8192))
      .refine((headers) => Object.keys(headers).length <= 32),
    headerEncoding: z.enum(['utf8', 'latin1']).optional(),
    statusOnly: z.boolean().optional(),
    maxBytes: z
      .number()
      .int()
      .min(1)
      .max(4 << 20),
    timeoutMs: z.number().int().min(1).max(60000),
    // Accepted only for compatibility with single-hop callers. Never used for dialing.
    resolvedIP: z.string().max(64).optional(),
    maxRedirects: z.int().min(0).max(10).optional(),
    sameOrigin: z.boolean().optional(),
  })
  .refine((r) => r.maxRedirects === undefined || r.resolvedIP === undefined);
export type ChainRequest = z.infer<typeof requestSchema>;
export type EdgeRequest = ChainRequest & { resolvedIP: string };
export type Platform = EdgeRequest['platform'];
export type EdgeResult = {
  readonly mitigation?: Challenge;
  readonly status: number;
  readonly headers: Readonly<Record<string, string>>;
  readonly body: string;
  readonly node: Readonly<Record<string, string>>;
  readonly error?:
    | 'unsafe_target'
    | 'target_network'
    | 'target_timeout'
    | 'response_limit'
    | 'platform'
    | 'redirect'
    | 'incomplete_redirect'
    | 'resolver'
    | 'dns_not_found'
    | 'dns_nonpublic'
    | 'dns_timeout';
};
export type Adapter = {
  readonly platform: Platform;
  readonly token?: unknown;
  readonly resolve?: typeof import('./dns.ts').resolveTarget;
  readonly auth?: import('./auth.ts').EdgeAuth | undefined;
  readonly node: Readonly<Record<string, string>>;
  // A platform can decline an unsafe target before calling native Fetch.
  readonly fetch: (request: EdgeRequest, init: RequestInit) => Promise<Response | null>;
};
export const failure = (
  error: NonNullable<EdgeResult['error']>,
  node: Adapter['node'],
): EdgeResult => ({ status: 0, headers: {}, body: '', node, error });
