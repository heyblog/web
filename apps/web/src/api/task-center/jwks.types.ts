import { choice, list, number, ProtocolError, record, text } from './parse.ts';

export type PublicJWK = {
  readonly kty: 'EC';
  readonly crv: 'P-256';
  readonly alg: 'ES256';
  readonly use: 'sig';
  readonly kid: string;
  readonly x: string;
  readonly y: string;
};
export function parseJwk(value: unknown): PublicJWK {
  const v = record(value);
  if (v.kty !== 'EC' || v.crv !== 'P-256' || v.alg !== 'ES256' || v.use !== 'sig')
    throw new ProtocolError('invalid_response');
  return {
    kty: 'EC',
    crv: 'P-256',
    alg: 'ES256',
    use: 'sig',
    kid: text(v.kid),
    x: text(v.x),
    y: text(v.y),
  };
}

export function parseJwksUrl(value: unknown, expected?: 'proof' | 'edge') {
  const url = text(value);
  const parsed = URL.parse(url);
  if (!parsed || parsed.protocol !== 'https:' || url !== parsed.origin + parsed.pathname)
    throw new ProtocolError('invalid_response');
  const kind = parsed.pathname === '/.well-known/heyblog-proof-jwks.json' ? 'proof' : 'edge';
  if (
    (expected && kind !== expected) ||
    parsed.pathname !== `/.well-known/heyblog-${kind}-jwks.json`
  )
    throw new ProtocolError('invalid_response');
  return { url, kind };
}

export function parseProofConfig(value: unknown) {
  const v = record(value);
  const { url: jwks_url } = parseJwksUrl(v.jwks_url, 'proof');
  const max_age_seconds = number(v.max_age_seconds);
  const keys = list(v.keys, parseJwk);
  if (
    new Set(keys.map((key) => key.kid)).size !== keys.length ||
    max_age_seconds < 60 ||
    max_age_seconds > 300
  )
    throw new ProtocolError('invalid_response');
  return {
    jwks_url,
    algorithm: choice(v.algorithm, ['ES256']),
    max_age_seconds,
    cache_control: text(v.cache_control),
    keys,
  };
}
export type ProofConfig = ReturnType<typeof parseProofConfig>;
