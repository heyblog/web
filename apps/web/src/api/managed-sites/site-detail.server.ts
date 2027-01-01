import { requestAuthAPI } from '../auth/auth.server.ts';
import { parseOwnership } from '../site-management/claims.types.ts';
import { type EditableSite, parseEditableSite } from '../site-submission/site-snapshot.ts';
import { bool, int, list, oneOf, record, text, timestamp } from '../sites/site-parsing.ts';

export interface ManagedDetail {
  site: EditableSite;
  monitorable: boolean;
  blocker: '' | 'owned' | 'redirected' | 'pending';
  owned: boolean;
  pending_id?: string;
}
interface Change {
  id: string;
  kind: string;
  reason: string;
  revision: number;
  actor?: string;
  actor_name?: string;
  actor_username?: string;
  original_revision?: number;
  at: string;
  audit_id?: string;
  batch_id?: string;
  reverts?: string;
  can_revert: boolean;
  before: string;
  after: string;
}
interface History {
  revision: number;
  items: Change[];
}

export async function readSiteWorkspace(
  request: Request,
  short: string,
  manage: boolean,
  review: boolean,
  headers: Headers,
) {
  async function read<T>(path: string, parse: (value: unknown) => T) {
    const response = await requestAuthAPI(request, `/api/web/management/${path}`);
    for (const cookie of response.headers.getSetCookie()) headers.append('Set-Cookie', cookie);
    if (!response.ok) return { status: response.status, data: null };
    try {
      return { status: 200, data: parse(await response.json()) };
    } catch {
      return { status: 502, data: null };
    }
  }
  const root = 'sites/' + short;
  const detail = manage ? await read(root, (value) => parseManagedDetail(value, short)) : null;
  const history = await read(root + '/changes', parseHistory);
  const ownership = review ? await read('site-ownership/' + short, parseOwnership) : null;
  return { detail, history, ownership };
}

function uuid(value: unknown): string {
  const id = text(value);
  if (!/^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/iu.test(id))
    throw new TypeError('Invalid record identifier');
  return id;
}

export function parseManagedDetail(value: unknown, shortId: string): ManagedDetail {
  const data = record(value);
  const blocker = oneOf(data.blocker, ['', 'owned', 'redirected', 'pending'] as const);
  const owned = bool(data.owned);
  if (
    (blocker !== 'pending' && owned !== (blocker === 'owned')) ||
    (data.pending_id !== undefined && blocker !== 'pending')
  )
    throw new TypeError('Inconsistent site permissions');
  return {
    site: parseEditableSite(data.site, shortId),
    monitorable: data.monitorable === undefined ? false : bool(data.monitorable),
    blocker,
    owned,
    ...(data.pending_id === undefined ? {} : { pending_id: uuid(data.pending_id) }),
  };
}

export function parseHistory(value: unknown): History {
  const data = record(value);
  return {
    revision: int(data.revision, 1),
    items: list(data.items, (value) => {
      const row = record(value);
      return {
        id: uuid(row.id),
        kind: text(row.kind),
        reason: text(row.reason),
        revision: int(row.revision, 1),
        at: timestamp(row.at),
        can_revert: bool(row.can_revert),
        before: text(row.before),
        after: text(row.after),
        ...(row.actor_name === undefined ? {} : { actor_name: text(row.actor_name) }),
        ...(row.actor_username === undefined ? {} : { actor_username: text(row.actor_username) }),
        ...(row.original_revision === undefined
          ? {}
          : { original_revision: int(row.original_revision, 1) }),
        ...(row.actor === undefined ? {} : { actor: uuid(row.actor) }),
        ...(row.audit_id === undefined ? {} : { audit_id: uuid(row.audit_id) }),
        ...(row.batch_id === undefined ? {} : { batch_id: uuid(row.batch_id) }),
        ...(row.reverts === undefined ? {} : { reverts: uuid(row.reverts) }),
      };
    }),
  };
}
