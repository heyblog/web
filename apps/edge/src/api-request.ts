import { type Deadline, nativeTimeout } from './deadline.ts';

export const apiTimeoutMs = 3000;
export type ApiFetch = (url: string, init: RequestInit) => Promise<Response>;
type Operation = 'challenge' | 'consume' | 'jwks' | 'advance';

// Only read-only JWKS preflights may retry these failures.
export class TransientJWKSFailure extends Error {}

export class KeyReadError extends Error {
  readonly reason: 'invalid_key' | 'key_import_failed';

  constructor(reason: KeyReadError['reason']) {
    super(reason);
    this.reason = reason;
  }
}

export function authFailure(operation: Operation | 'binding' | 'pair', reason: string) {
  console.warn(JSON.stringify({ event: 'edge_auth_failure', operation, reason }));
}

export async function apiRequest<T>(
  operation: Operation,
  url: string,
  init: RequestInit,
  deadline: Deadline,
  signal: AbortSignal | undefined,
  read: (response: Response) => Promise<T> | T,
  send: ApiFetch = fetch,
  timeoutMs = operation === 'advance' ? 8500 : apiTimeoutMs,
): Promise<T> {
  let response: Response | undefined;
  try {
    return await deadline.run(timeoutMs, signal, async () => {
      response = await send(url, {
        ...init,
        redirect: 'manual',
        credentials: 'omit',
        cache: 'no-store',
        signal: deadline.signal,
      });
      try {
        if (deadline.aborted) throw new Error('Request cancelled');
        return await read(response);
      } finally {
        await response.body?.cancel().catch(() => {});
      }
    });
  } catch (error) {
    if (signal?.aborted) throw error;
    const reason = failureReason(response, deadline, error);
    authFailure(operation, reason);
    if (operation === 'jwks') {
      if (reason === 'timeout' || reason === 'network') throw new TransientJWKSFailure(reason);
      if (response && [408, 500, 502, 503, 504].includes(response.status))
        throw new TransientJWKSFailure('HTTP ' + response.status);
    }
    throw error;
  }
}

function failureReason(response: Response | undefined, deadline: Deadline, error: unknown) {
  if (deadline.aborted || nativeTimeout(error)) return 'timeout';
  if (error instanceof KeyReadError) return error.reason;
  if (!response) return 'network';
  if (response.ok || response.status === 304) return 'invalid_response';
  if (response.status >= 300 && response.status < 400) return 'redirect';
  return 'http_error';
}
