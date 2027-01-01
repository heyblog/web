import { parseConfiguration } from './configuration.types.ts';
import {
  bool,
  choice,
  list,
  maskedUserAgent,
  nullable,
  number,
  ProtocolError,
  record,
  strings,
  text,
} from './parse.ts';

export {
  type Configuration,
  parseConfiguration,
  parseSchedule,
  type Schedule,
  type ScheduleInput,
} from './configuration.types.ts';
export const runStates = [
  'queued',
  'running',
  'pausing',
  'paused',
  'cancelling',
  'succeeded',
  'partial_failed',
  'failed',
  'timed_out',
  'cancelled',
] as const;
export const controls = ['pause', 'resume', 'cancel', 'archive', 'unarchive'] as const;
export type Control = (typeof controls)[number];
export type RetrySelection = 'failed' | 'unfinished' | 'all';
export interface TaskQuery {
  readonly site?: string;
  readonly platform?: string;
  readonly outcome?: string;
  readonly reason?: string;
  readonly page?: number;
  readonly page_size?: number;
  readonly kind?: string;
  readonly state?: string;
  readonly source?: string;
  readonly schedule?: string;
  readonly from?: string;
  readonly to?: string;
  readonly archived?: string;
}
export function taskQuery(query: TaskQuery = {}): string {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query)) {
    if (value !== undefined && value !== '') params.set(key, String(value));
  }
  return params.size ? `?${params}` : '';
}
export function parsePage<T>(value: unknown, parse: (item: unknown) => T) {
  const v = record(value);
  return {
    items: list(v.items, parse),
    total: number(v.total),
    page: number(v.page),
    page_size: number(v.page_size),
  };
}
export type Page<T> = ReturnType<typeof parsePage<T>>;
export function parseCounts(value: unknown) {
  const v = record(value);
  return {
    total: number(v.total),
    succeeded: number(v.succeeded),
    failed: number(v.failed),
    skipped: number(v.skipped),
    cancelled: number(v.cancelled),
    pending: number(v.pending),
    usable: number(v.usable),
  };
}
function parseOrigin(value: unknown) {
  const v = record(value);
  const type = choice(v.type, ['run', 'schedule']);
  const id = parseAccepted(v);
  return type === 'schedule'
    ? { type, id, selection: choice(v.selection, ['configured']) }
    : { type, id, selection: choice(v.selection, ['failed', 'unfinished', 'all']) };
}
export function parseRun(value: unknown) {
  const v = record(value);
  const cleaned = nullable(v.cleaned_at);
  return {
    id: text(v.id),
    schedule_id: nullable(v.schedule_id),
    schedule_name: text(v.schedule_name ?? ''),
    site_names: strings(v.site_names ?? {}),
    ...(v.origin == null ? {} : { origin: parseOrigin(v.origin) }),
    kind: choice(v.kind, ['monitor', 'rss', 'verification']),
    state: choice(v.state, runStates),
    snapshot: cleaned ? null : parseConfiguration(v.snapshot),
    scheduled_at: text(v.scheduled_at),
    created_at: text(v.created_at),
    started_at: nullable(v.started_at),
    finished_at: nullable(v.finished_at),
    paused_at: nullable(v.paused_at),
    paused_ms: number(v.paused_ms),
    timeout_seconds: number(v.timeout_seconds),
    elapsed_ms: number(v.elapsed_ms),
    queue_ms: number(v.queue_ms),
    source: choice(v.source, ['scheduled', 'manual', 'event', 'retry', 'rerun']),
    actor_id: nullable(v.actor_id),
    root_run_id: nullable(v.root_run_id),
    parent_run_id: nullable(v.parent_run_id),
    retry_run_ids: list(v.retry_run_ids ?? [], (id) => parseAccepted({ id })),
    retry_number: number(v.retry_number),
    archived: bool(v.archived),
    cleaned_at: cleaned,
    reason: text(v.reason),
    counts: parseCounts(v.counts),
    allowed_actions: list(v.allowed_actions, text),
  };
}
export type Run = ReturnType<typeof parseRun>;
export function parseDiagnostics(v: Record<string, unknown>) {
  const d = record(v.diagnostics ?? {});
  return {
    consumed: bool(v.consumed ?? false),
    cooldown_until: nullable(v.cooldown_until ?? null),
    retry_at: nullable(v.retry_at ?? null),
    stage: text(d.stage ?? ''),
    transport: text(d.transport_stage ?? ''),
    dns: text(d.dns_stage ?? ''),
    challenge: text(d.challenge ?? ''),
    confidence: text(d.confidence ?? ''),
    authMS: number(d.auth_ms ?? 0),
    dnsMS: number(d.dns_ms ?? 0),
    fetchMS: number(d.fetch_ms ?? 0),
    transportMS: number(d.transport_ms ?? 0),
  };
}
export function parsePath(value: unknown) {
  const v = record(value);
  return {
    platform: choice(v.platform, ['CF', 'EO']),
    outcome: choice(v.outcome, ['OK', 'FAIL', 'UNKNOWN']),
    diagnostics: parseDiagnostics(v),
    http_status: number(v.http_status),
    platform_status: number(v.platform_status ?? 0),
    error_kind: v.error_kind === undefined ? '' : text(v.error_kind),
    requests: number(v.requests),
    duration_ms: number(v.duration_ms),
    user_agent: maskedUserAgent(v.user_agent),
    redirects: v.redirects === null ? [] : list(v.redirects, text),
    ignored_redirects: list(v.ignored_redirects ?? [], number),
    node: v.node === null ? {} : strings(v.node),
    observed_at: v.observed_at == null ? null : text(v.observed_at),
  };
}
export function parseResult(value: unknown) {
  if (value === null) return null;
  const v = record(value);
  return {
    paths: list(v.paths, parsePath),
    fallback: bool(v.fallback),
    business_valid: bool(v.business_valid),
  };
}
export function parseTarget(value: unknown) {
  const v = record(value);
  return {
    id: text(v.id),
    site_id: text(v.site_id),
    short_id: text(v.short_id ?? ''),
    address: text(v.address),
    kind: text(v.kind),
    state: text(v.state),
    sample_started_at: nullable(v.sample_started_at),
    reason: text(v.reason),
    usable: bool(v.usable),
    recoveries: number(v.recoveries),
    route_reason: v.route_reason
      ? choice(v.route_reason, ['forced', 'CN', 'GL', 'ALL', 'NONE', 'unknown', 'down'])
      : null,
    round_id: text(v.round_id),
    result: parseResult(v.result),
  };
}
export type Target = ReturnType<typeof parseTarget>;
export function parseAccepted(value: unknown) {
  const id = text(record(value).id);
  if (!/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/iu.test(id))
    throw new ProtocolError('invalid_response');
  return id;
}
export function parseBatchItem(value: unknown) {
  const v = record(value);
  return { id: text(v.id), state: text(v.state), code: text(v.code) };
}
export type BatchItem = ReturnType<typeof parseBatchItem>;
