import { bool, choice, list, nullable, number, record, strings, text } from './parse.ts';

// Older snapshots used the Worker's built-in exponential delays.
export function retryParameters(v: Record<string, unknown>) {
  return {
    retry_strategy: choice(v.retry_strategy ?? 'exponential', ['fixed', 'exponential']),
    retry_base_delay_ms: number(v.retry_base_delay_ms ?? 1000),
    retry_max_delay_ms: number(v.retry_max_delay_ms ?? 10000),
    backoff_factor: number(v.backoff_factor ?? 2),
    jitter_ratio: number(v.jitter_ratio ?? 0),
  };
}

export function parseConfiguration(value: unknown) {
  const v = record(value);
  return {
    mode: choice(v.mode || 'interval', ['interval', 'cron']),
    interval_seconds: number(v.interval_seconds ?? 3600),
    cron: text(v.cron ?? ''),
    timezone: text(v.timezone || 'Asia/Shanghai'),
    scope: choice(v.scope || 'all', ['all', 'selected']),
    include_hidden: v.include_hidden === undefined ? false : bool(v.include_hidden),
    site_ids: v.site_ids == null ? [] : list(v.site_ids, text),
    request_config_id: text(v.request_config_id ?? ''),
    feed_mode: choice(v.feed_mode || 'default', ['default', 'all']),
    force_dual: bool(v.force_dual ?? false),
    exclude_sample: bool(v.exclude_sample ?? false),
    headers: v.headers === null ? {} : strings(v.headers),
    timeout_seconds: number(v.timeout_seconds),
    transport_allowance_seconds: number(v.transport_allowance_seconds ?? 6),
    interval_ms: number(v.interval_ms),
    concurrency: number(v.concurrency ?? 1),
    retries: number(v.retries),
    ...retryParameters(v),
    max_redirects: number(v.max_redirects ?? 3),
    run_timeout_seconds: number(v.run_timeout_seconds ?? 86400),
  };
}
export type MonitorOptions = Pick<Configuration, 'force_dual' | 'exclude_sample'>;
export type Configuration = ReturnType<typeof parseConfiguration>;
export interface ScheduleInput {
  readonly name: string;
  readonly kind: 'monitor' | 'rss';
  readonly enabled: boolean;
  readonly archived: boolean;
  readonly revision: number;
  readonly configuration: Configuration;
}
export function parseSchedule(value: unknown) {
  const v = record(value);
  return {
    id: text(v.id),
    name: text(v.name),
    kind: choice(v.kind, ['monitor', 'rss']),
    enabled: bool(v.enabled),
    archived: bool(v.archived),
    revision: number(v.revision),
    configuration: parseConfiguration(v.configuration),
    next_at: nullable(v.next_at),
    ...(v.site_names == null ? {} : { site_names: strings(v.site_names) }),
    builtin: bool(v.builtin ?? false),
    blocked_count: number(v.blocked_count ?? 0),
    blocked_reason: text(v.blocked_reason ?? ''),
    blocked_at: nullable(v.blocked_at ?? null),
  };
}
export type Schedule = ReturnType<typeof parseSchedule>;
export interface RequestConfigInput {
  readonly name: string;
  readonly purpose: 'monitor' | 'rss' | 'verification';
  readonly enabled: boolean;
  readonly archived: boolean;
  readonly revision: number;
  readonly parameters: Configuration;
}
export function parseRequestConfig(value: unknown) {
  const v = record(value);
  return {
    id: text(v.id),
    name: text(v.name),
    purpose: choice(v.purpose, ['monitor', 'rss', 'verification']),
    enabled: bool(v.enabled),
    archived: bool(v.archived),
    revision: number(v.revision),
    parameters: parseConfiguration(v.parameters),
    references: list(v.references, text),
    verification_default: bool(v.verification_default),
  };
}
export type RequestConfig = ReturnType<typeof parseRequestConfig>;
export type ExecutionOptions = { include_hidden: boolean } & Partial<MonitorOptions>;
export interface ManualInput {
  readonly request_config_revision?: number;
  readonly kind: 'monitor' | 'rss';
  readonly configuration: Configuration;
}
