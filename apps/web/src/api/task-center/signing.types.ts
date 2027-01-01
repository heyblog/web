import {
  bool,
  choice,
  list,
  maskedUserAgent,
  nullable,
  number,
  parseEventActor,
  ProtocolError,
  record,
  text,
} from './parse.ts';
export function parsePolicy(value: unknown) {
  const v = record(value);
  return {
    enabled: bool(v.enabled),
    rotation_days: number(v.rotation_days),
    ttl_seconds: number(v.ttl_seconds),
    revision: number(v.revision),
  };
}
export type Policy = ReturnType<typeof parsePolicy>;
export function parseKey(value: unknown) {
  const v = record(value),
    key = record(v.public_key);
  return {
    id: text(v.id),
    activated_at: nullable(v.activated_at),
    state: text(v.state),
    created_at: text(v.created_at),
    published_at: nullable(v.published_at),
    revoked_at: nullable(v.revoked_at),
    public_key: {
      kty: text(key.kty),
      crv: text(key.crv),
      x: text(key.x),
      y: text(key.y),
      kid: text(key.kid),
      alg: text(key.alg),
      use: text(key.use),
    },
  };
}
export type SigningKey = ReturnType<typeof parseKey>;
function parseDetails(value: unknown) {
  const v = record(value);
  return {
    before: v.before == null ? null : parsePolicy(v.before),
    after: v.after == null ? null : parsePolicy(v.after),
    retired_id: nullable(v.retired_id ?? null),
    reason: nullable(v.reason ?? null),
  };
}
export function parseEvent(value: unknown) {
  const v = record(value);
  return {
    id: text(v.id),
    key_id: nullable(v.key_id),
    actor_id: nullable(v.actor_id),
    actor: parseEventActor(v.actor),
    action: text(v.action),
    details: v.details == null ? null : parseDetails(v.details),
    created_at: text(v.created_at),
  };
}
export type SigningEvent = ReturnType<typeof parseEvent>;
export function parseClaims(value: unknown) {
  const v = record(value);
  return {
    method: choice(v.method, ['GET', 'HEAD']),
    purpose: text(v.purpose),
    url: text(v.url),
    platform: choice(v.platform, ['CF', 'EO']),
    iat: number(v.iat),
    exp: number(v.exp),
    jti: text(v.jti),
  };
}
export function parseProof(value: unknown) {
  const v = record(value);
  const status = choice(v.status, ['valid', 'invalid', 'expired', 'revoked', 'missing']);
  if (status === 'invalid' || status === 'missing')
    return {
      status,
      binding: 'unbound' as const,
      claims: null,
      key_id: null,
      key_state: null,
      expired: false,
    };
  const key_state = choice(v.key_state, ['active', 'retired', 'revoked']);
  const expired = bool(v.expired);
  if (
    (status === 'revoked') !== (key_state === 'revoked') ||
    (status !== 'revoked' && expired !== (status === 'expired'))
  )
    throw new ProtocolError('invalid_response');
  return {
    status,
    binding: choice(v.binding, ['unbound', 'matched', 'mismatch']),
    key_id: text(v.key_id),
    key_state,
    expired,
    claims: parseClaims(v.claims),
  };
}
export type ProofCheck = ReturnType<typeof parseProof>;

function signingGroup(v: Record<string, unknown>) {
  return {
    purpose: choice(v.purpose, ['monitor', 'rss', 'verification', 'probe']),
    platform: choice(v.platform, ['CF', 'EO']),
  };
}
export function parseSigningStatus(value: unknown) {
  const v = record(value);
  return {
    reasons: list(v.reasons, text),
    next_rotation_at: nullable(v.next_rotation_at),
    last_attempt_at: nullable(v.last_attempt_at),
    rotation_error: text(v.rotation_error),
    affected_schedules: number(v.affected_schedules),
    active_runs: number(v.active_runs),
    previews: list(v.previews, (item) => {
      const row = record(item);
      return { ...signingGroup(row), user_agent: maskedUserAgent(row.user_agent) };
    }),
    stats: list(v.stats, (item) => {
      const row = record(item);
      return {
        ...signingGroup(row),
        issued: number(row.issued),
        failed: number(row.failed),
        last_issued_at: nullable(row.last_issued_at),
      };
    }),
  };
}
export type SigningStatus = ReturnType<typeof parseSigningStatus>;
