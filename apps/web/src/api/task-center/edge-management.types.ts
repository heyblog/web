import { bool, choice, list, nullable, number, ProtocolError, record, text } from './parse.ts';

export const edgePlatforms = ['CF', 'EO'] as const;
export type EdgePlatform = (typeof edgePlatforms)[number];
export type EdgeJWK = {
  readonly kty: 'EC';
  readonly crv: 'P-256';
  readonly alg: 'ES256';
  readonly use: 'sig';
  readonly kid: string;
  readonly x: string;
  readonly y: string;
};
export type EdgeKey = { readonly jwk: EdgeJWK; readonly fingerprint: string };
export type EdgeConnection = {
  readonly platform: EdgePlatform;
  readonly revision: number;
  readonly url: string;
  readonly enabled: boolean;
  readonly active: EdgeKey | null;
  readonly pending: EdgeKey | null;
  readonly verifiedUrl: string;
  readonly verifiedUntil: string | null;
  readonly lastCheckAt: string | null;
  readonly lastCheckOk: boolean;
};
export type EdgeEvent = {
  readonly platform: EdgePlatform;
  readonly action: string;
  readonly actorId: string;
  readonly at: string;
  readonly success: boolean;
};
function parseJwk(value: unknown): EdgeJWK {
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
function parseKey(value: unknown): EdgeKey {
  const v = record(value);
  return { jwk: parseJwk(v.jwk), fingerprint: text(v.fingerprint) };
}
export function parseEdgeConnection(value: unknown): EdgeConnection {
  const v = record(value);
  return {
    platform: choice(v.platform, edgePlatforms),
    revision: number(v.revision),
    url: text(v.url),
    enabled: bool(v.enabled),
    active: v.active === null ? null : parseKey(v.active),
    pending: v.pending === null ? null : parseKey(v.pending),
    verifiedUrl: text(v.verified_url),
    verifiedUntil: nullable(v.verified_until),
    lastCheckAt: nullable(v.last_check_at),
    lastCheckOk: bool(v.last_check_ok),
  };
}
export function parseEdgeConnections(value: unknown): EdgeConnection[] {
  return list(value, parseEdgeConnection);
}
export function parseEdgeEvent(value: unknown): EdgeEvent {
  const v = record(value);
  return {
    platform: choice(v.platform, edgePlatforms),
    action: text(v.action),
    actorId: text(v.actor_id),
    at: text(v.at),
    success: bool(v.success),
  };
}
export function parseEdgeEvents(value: unknown): EdgeEvent[] {
  return list(value, parseEdgeEvent);
}
export function parseEdgeRevision(value: unknown): { readonly revision: number } {
  const v = record(value);
  return { revision: number(v.revision) };
}
