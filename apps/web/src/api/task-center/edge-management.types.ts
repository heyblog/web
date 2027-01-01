import { parseJwk, parseJwksUrl, type PublicJWK } from './jwks.types.ts';
import {
  bool,
  choice,
  list,
  nullable,
  number,
  parseEventActor,
  ProtocolError,
  record,
  text,
} from './parse.ts';

export const edgePlatforms = ['CF', 'EO'] as const;
export type EdgePlatform = (typeof edgePlatforms)[number];
export type EdgeKey = { readonly jwk: PublicJWK; readonly fingerprint: string };
const edgeActions = [
  'generate',
  'discard',
  'verify',
  'activate',
  'disable',
  'check',
  'revoke',
] as const;
export type EdgeAction = (typeof edgeActions)[number];
export type EdgeConnection = {
  readonly platform: EdgePlatform;
  readonly revision: number;
  readonly url: string;
  readonly enabled: boolean;
  readonly active: EdgeKey | null;
  readonly pending: EdgeKey | null;
  readonly retired: EdgeKey | null;
  readonly retiredAt: string | null;
  readonly retiredUntil: string | null;
  readonly revokedAt: string | null;
  readonly refresh: EdgeRefresh;
  readonly checkedAt: string | null;
  readonly checkOk: boolean;
  readonly checkError: '' | 'timeout' | 'rejected' | 'unavailable';
  readonly verifiedUrl: string;
  readonly verifiedUntil: string | null;
  readonly activationNotBefore: string | null;
  readonly lastCheckAt: string | null;
  readonly lastCheckOk: boolean;
};
export type EdgeEvent = {
  readonly platform: EdgePlatform;
  readonly action: EdgeAction;
  readonly actorId: string;
  readonly actor: ReturnType<typeof parseEventActor>;
  readonly at: string;
  readonly success: boolean;
};
function parseKey(value: unknown): EdgeKey {
  const v = record(value);
  return { jwk: parseJwk(v.jwk), fingerprint: text(v.fingerprint) };
}
export function parseEdgeConnection(value: unknown): EdgeConnection {
  const v = record(value);
  const activationNotBefore = nullable(v.activation_not_before);
  if (activationNotBefore !== null && !Number.isFinite(Date.parse(activationNotBefore)))
    throw new ProtocolError('invalid_response');
  return {
    platform: choice(v.platform, edgePlatforms),
    ...parseEdgeRevision(v),
    url: text(v.url),
    enabled: bool(v.enabled),
    active: v.active === null ? null : parseKey(v.active),
    pending: v.pending === null ? null : parseKey(v.pending),
    retired: v.retired === null ? null : parseKey(v.retired),
    retiredAt: nullable(v.retired_at),
    retiredUntil: nullable(v.retired_until),
    revokedAt: nullable(v.revoked_at),
    checkedAt: nullable(v.last_jwks_checked_at),
    checkOk: bool(v.last_jwks_check_ok),
    checkError:
      v.last_jwks_error === ''
        ? ''
        : choice(v.last_jwks_error, ['timeout', 'rejected', 'unavailable']),
    verifiedUrl: text(v.verified_url),
    verifiedUntil: nullable(v.verified_until),
    activationNotBefore,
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
    actor: parseEventActor(v.actor),
    action: choice(v.action, edgeActions),
    actorId: text(v.actor_id),
    at: text(v.at),
    success: bool(v.success),
  };
}
export function parseEdgeEvents(value: unknown): EdgeEvent[] {
  return list(value, parseEdgeEvent);
}
export function parseEdgeRevision(value: unknown) {
  const v = record(value);
  const refresh = v.jwks == null ? null : record(v.jwks);
  return {
    revision: number(v.revision),
    refresh: refresh && {
      refreshedAt: text(refresh.refreshed_at),
      keyId: text(refresh.key_id),
      etag: text(refresh.etag),
      cache: choice(refresh.cache, ['refreshed', 'revalidated']),
    },
  };
}

export function parseKeySets(value: unknown) {
  const sets = list(value, (item) => {
    const row = record(item);
    return {
      ...parseJwksUrl(row.url),
      errorKind: row.error_kind
        ? choice(row.error_kind, ['timeout', 'rejected', 'unavailable'])
        : '',
      available: bool(row.available),
      checkedAt: nullable(row.checked_at),
      cache: text(row.cache),
      etag: text(row.etag),
      keyIDs: list(row.key_ids, text),
    };
  });
  if (sets.length !== 2 || new Set(sets.map((set) => set.kind)).size !== 2)
    throw new ProtocolError('invalid_response');
  return sets;
}
export type KeySets = ReturnType<typeof parseKeySets>;
export type EdgeRefresh = ReturnType<typeof parseEdgeRevision>['refresh'];
