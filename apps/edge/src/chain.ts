import { Deadline } from './deadline.ts';
import { resolveTarget } from './dns.ts';
import { execute } from './execute.ts';
import { requestBinding, verifyJWT } from './jwt.ts';
import { type Adapter, type ChainRequest, type EdgeResult, failure } from './protocol.ts';
import { safeTarget, targetHeaders } from './target.ts';

type Hop = {
  url: string;
  status: number;
  durationMs: number;
  location?: string;
  error?: string;
  challenge?: boolean;
  retryAfter?: string;
};

function redirectLocation(
  result: EdgeResult,
  current: URL,
  sameOrigin: boolean,
  seen: Set<string>,
) {
  const location = result.headers['location'];
  if (!location || location.includes('\\')) return null;
  try {
    const next = new URL(location, current);
    next.hash = '';
    if (
      (sameOrigin && next.origin !== current.origin) ||
      seen.has(next.href) ||
      next.href.length > 8192 ||
      next.username ||
      next.password ||
      !['http:', 'https:'].includes(next.protocol) ||
      (next.port && !['80', '443'].includes(next.port))
    )
      return null;
    return next;
  } catch {
    return null;
  }
}

// Each fetch is manual. Only the configured authority can sign and release
// another hop. The continuation and service tokens never enter the response.
export async function executeChain(
  input: ChainRequest,
  adapter: Adapter,
  aud: string,
  initialKey: string,
  signal?: AbortSignal,
) {
  const auth = adapter.auth;
  const seen = new Set<string>();
  const hops: Hop[] = [];
  const expires = Date.now() + input.timeoutMs;
  let current = input;
  let key = initialKey;
  let attempt = '';
  const max = input.maxRedirects ?? 0;
  const finish = (result: EdgeResult) =>
    input.maxRedirects === undefined ? result : { ...result, attempt, hops, finalUrl: current.url };
  for (;;) {
    const start = Date.now();
    const url = new URL(current.url);
    const hop: Hop = { url: current.url, status: 0, durationMs: 0 };
    hops.push(hop);
    const stop = (reason: NonNullable<EdgeResult['error']>) => {
      hop.error = reason;
      hop.durationMs = Date.now() - start;
      return finish(failure(reason, adapter.node));
    };
    if (!auth || signal?.aborted || start >= expires) return stop('platform');
    if (
      current.platform !== adapter.platform ||
      !safeTarget(current) ||
      !targetHeaders(current.headers, current.headerEncoding) ||
      (adapter.platform === 'EO' &&
        url.hostname.replace(/\.$/u, '') === new URL(aud).hostname.replace(/\.$/u, ''))
    )
      return stop('unsafe_target');
    seen.add(current.url);
    const dns = new Deadline();
    const resolution = await dns
      .run(expires - start, signal, () =>
        (adapter.resolve ?? resolveTarget)(url.hostname, adapter.platform, dns.signal ?? signal),
      )
      .catch(() => ({ error: dns.aborted ? ('dns_timeout' as const) : ('resolver' as const) }));

    if ('error' in resolution) {
      const result = stop(resolution.error);
      return 'dnsStage' in resolution ? { ...result, dnsStage: resolution.dnsStage } : result;
    }
    const remaining = expires - Date.now();
    if (remaining <= 0 || signal?.aborted) return stop('dns_timeout');
    const result = await execute(
      { ...current, resolvedIP: resolution.ip, timeoutMs: remaining },
      adapter,
      signal,
    );
    hop.durationMs = Date.now() - start;
    hop.status = result.status;
    if (result.error) hop.error = result.error;
    const location = result.headers['location'];
    if (location) hop.location = location;
    if (result.headers['cf-mitigated'] === 'challenge') hop.challenge = true;
    const retry = result.headers['retry-after'];
    if (retry) hop.retryAfter = retry;
    if (
      result.error ||
      hop.challenge ||
      ![301, 302, 303, 307, 308].includes(result.status) ||
      input.maxRedirects === undefined
    )
      return finish(result);
    const next = redirectLocation(result, url, !!input.sameOrigin, seen);
    if (!location || hops.length > max) return stop('incomplete_redirect');
    if (!next) return stop('redirect');
    if (!key || Date.now() >= expires || signal?.aborted) return stop('platform');
    try {
      const budget = new Deadline();
      const granted = await budget.run(expires - Date.now(), signal, async () => {
        const nextSignal = budget.signal ?? signal;
        const permit = await auth.advance(
          {
            url: current.url,
            continuation: key,
            status: result.status,
            location,
            durationMs: hop.durationMs,
          },
          nextSignal,
        );
        if (permit.url !== next.href || Date.now() >= expires || budget.aborted) return null;
        const claims = await verifyJWT(permit.token, auth.lookup, {
          aud,
          platform: adapter.platform,
          purpose: 'execute',
          signal: nextSignal,
        });
        const request = {
          ...current,
          url: permit.url,
          headers: permit.headers,
          headerEncoding: 'latin1' as const,
        };
        if (!claims || claims.binding !== (await requestBinding(request))) return null;
        let nextKey = '';
        if (
          (await auth.consume(permit.token, nextSignal, (value) => {
            nextKey = value;
          })) !== 204 ||
          claims.exp <= Date.now() / 1000
        )
          return null;
        return { request, nextKey, attempt: permit.attempt };
      });
      if (!granted) return stop('platform');
      key = granted.nextKey;
      attempt = granted.attempt;
      current = granted.request;
    } catch {
      return stop('platform');
    }
  }
}
