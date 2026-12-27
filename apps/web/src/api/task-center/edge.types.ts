import { parseJwksUrl } from './jwks.types.ts';
import { bool, choice, list, nullable, number, record, text } from './parse.ts';
import { parseAccepted, parsePath, parseTarget } from './tasks.types.ts';

export function parseTaskSite(value: unknown) {
  const v = record(value);
  return {
    id: parseAccepted(v),
    short_id: text(v.short_id),
    name: text(v.name),
    address: text(v.address),
    visibility: choice(v.visibility, ['VISIBLE', 'HIDDEN']),
  };
}
export type TaskSite = ReturnType<typeof parseTaskSite>;

export function parseMonitoring(value: unknown) {
  const v = record(value);
  return {
    site: parseTaskSite(v.site),
    status: v.status === null ? null : choice(v.status, ['OK', 'WARN', 'DOWN']),
    access_scope:
      v.access_scope === null ? null : choice(v.access_scope, ['CN', 'GL', 'ALL', 'NONE']),
    last_checked_at: nullable(v.last_checked_at),
    health_samples: number(v.health_samples),
    scope_samples: number(v.scope_samples),
    latest: v.latest === null ? null : parseTarget(v.latest),
    rounds: list(v.rounds, (item) => {
      const r = record(item);
      return {
        round_id: text(r.round_id),
        single_platform: r.single_platform ? choice(r.single_platform, ['CF', 'EO']) : null,
        round_at: text(r.round_at),
        cn_outcome: choice(r.cn_outcome, ['OK', 'FAIL', 'UNKNOWN']),
        gl_outcome: choice(r.gl_outcome, ['OK', 'FAIL', 'UNKNOWN']),
        run_id: nullable(r.run_id),
      };
    }),
  };
}
export type Monitoring = ReturnType<typeof parseMonitoring>;

export function parseReadiness(value: unknown) {
  const v = record(value);
  return {
    workers: number(v.workers),
    dual_workers: number(v.dual_workers),
    mode: choice(v.mode, ['mock', 'live', 'cloud']),
    edge_jwks_url: parseJwksUrl(v.edge_jwks_url, 'edge').url,
    proof_jwks_url: parseJwksUrl(v.proof_jwks_url, 'proof').url,
    platforms: list(v.platforms, (item) => {
      const p = record(item);
      return {
        platform: choice(p.platform, ['CF', 'EO']),
        workers: number(p.workers),
        configured: bool(p.configured),
        paired: bool(p.paired),
        verified_at: nullable(p.verified_at),
        refresh_status:
          p.refresh_status === ''
            ? ''
            : choice(p.refresh_status, [
                'refreshed',
                'revalidated',
                'timeout',
                'rejected',
                'unavailable',
              ]),
        refreshed_at: nullable(p.refreshed_at),
        signing_ready: bool(p.signing_ready),
        retry_at: nullable(p.retry_at),
        reasons: list(p.reasons, text),
        last_success_at: nullable(p.last_success_at),
        last_failure_at: nullable(p.last_failure_at),
      };
    }),
  };
}
export type Readiness = ReturnType<typeof parseReadiness>;

export type ProbeInput = {
  platform: 'CF' | 'EO' | 'both';
  method: 'GET' | 'HEAD';
  request_config_id: string;
} & ({ short_id: string; url?: never } | { url: string; short_id?: never });

export function parseProbe(value: unknown) {
  const v = record(value);
  return {
    id: parseAccepted(v),
    state: choice(v.state, ['queued', 'running', 'succeeded', 'failed', 'partial_failed']),
    paths: list(v.paths, parsePath),
  };
}
export type Probe = ReturnType<typeof parseProbe>;
