import { type createProofVerifier } from '../src/proof.ts';

type Consume = NonNullable<Parameters<typeof createProofVerifier>[1]>;
export function memory(capacity: number): Consume {
  if (!Number.isSafeInteger(capacity) || capacity < 1) throw new RangeError('Invalid capacity');
  const used = new Map<string, number>();
  return async (id, exp) => {
    const now = Date.now() / 1000;
    for (const [key, until] of used) if (until <= now) used.delete(key);
    if (exp <= now || used.has(id)) return false;
    if (used.size >= capacity) throw new Error('Replay store full');
    used.set(id, exp);
    return true;
  };
}

export type Command = (args: string[]) => Promise<unknown>;
const challengeScript = `
if redis.call('GET',KEYS[2]) ~= ARGV[2] then return 0 end
if not redis.call('SET',KEYS[1],'1','NX','EXAT',ARGV[1]) then return 0 end
redis.call('DEL',KEYS[2])
return 1`;
const identifier = /^[a-zA-Z0-9_-]{1,128}$/u;

// Store expected challenges under the site/session/request ID on the server.
export function redis(command: Command, site: string, challengeID?: string): Consume {
  if (!identifier.test(site) || (challengeID !== undefined && !identifier.test(challengeID)))
    throw new Error('Invalid replay configuration');
  const prefix = 'heyblog:proof:{' + site + '}:';
  return async (id, exp, nonce) => {
    if (exp <= Date.now() / 1000) return false;
    if (challengeID === undefined)
      return (await command(['SET', prefix + id, '1', 'NX', 'EXAT', String(exp)])) === 'OK';
    if (!nonce) return false;
    return (
      (await command([
        'EVAL',
        challengeScript,
        '2',
        prefix + id,
        prefix + 'challenge:' + challengeID,
        String(exp),
        nonce,
      ])) === 1
    );
  };
}

type Handler = (request: Request) => Promise<Response>;
type Policy = { origin: string; purpose: 'monitor' | 'rss'; platform: 'CF' | 'EO' };

// Attach only to the public route eligible for this exception.
export function intercept(
  verify: ReturnType<typeof createProofVerifier>,
  policy: Policy,
  normal: Handler,
  special: Handler,
): Handler {
  return async (request) => {
    const token = request.headers.get('X-HeyBlog-Proof');
    if (
      !token ||
      new URL(request.url).origin !== policy.origin ||
      (request.method !== 'GET' && request.method !== 'HEAD') ||
      (policy.purpose !== 'monitor' && policy.purpose !== 'rss')
    )
      return normal(request);
    const result = await verify(token, {
      purpose: policy.purpose,
      platform: policy.platform,
      method: request.method,
      url: request.url,
    });
    return result.ok ? special(request) : normal(request);
  };
}
