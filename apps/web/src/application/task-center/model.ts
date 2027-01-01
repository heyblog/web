import {
  type RequestConfig,
  type RequestConfigInput,
  retryParameters,
} from '../../api/task-center/configuration.types.ts';
import type { EdgeConnection } from '../../api/task-center/edge-management.types.ts';
import type { parseEventActor } from '../../api/task-center/parse.ts';
import type { ProofCheck } from '../../api/task-center/signing.types.ts';
import { TaskTransportError } from '../../api/task-center/task-center.browser.ts';
import type {
  Configuration,
  parsePath,
  Run,
  ScheduleInput,
} from '../../api/task-center/tasks.types.ts';

import { retrySummary } from './retry.ts';

export function actorLabel(id: string | null, actor: ReturnType<typeof parseEventActor>) {
  if (!id) return '系统';
  return actor ? `${actor.displayName} (@${actor.username})` : '账号已不可用';
}

export function visibleRedirects(path: ReturnType<typeof parsePath>) {
  return path.outcome === 'OK' && Math.floor(path.http_status / 100) === 2
    ? path.redirects.filter((_, i) => !path.ignored_redirects.includes(i))
    : path.redirects;
}

export function newSchedule(): ScheduleInput {
  return {
    name: '',
    kind: 'monitor',
    enabled: false,
    archived: false,
    revision: 0,
    configuration: {
      mode: 'interval',
      interval_seconds: 3600,
      cron: '0 * * * *',
      timezone: 'Asia/Shanghai',
      scope: 'all',
      include_hidden: false,
      site_ids: [],
      request_config_id: '',
      feed_mode: 'default',
      force_dual: false,
      exclude_sample: false,
      headers: {},
      timeout_seconds: 8,
      transport_allowance_seconds: 6,
      interval_ms: 1000,
      concurrency: 2,
      retries: 1,
      ...retryParameters({}),
      max_redirects: 3,
      run_timeout_seconds: 86400,
    },
  };
}
export function applyRequestConfig(draft: Configuration, config: RequestConfig): Configuration {
  return {
    ...draft,
    request_config_id: config.id,
    headers: config.parameters.headers,
    timeout_seconds: config.parameters.timeout_seconds,
    transport_allowance_seconds: config.parameters.transport_allowance_seconds,
    retries: config.parameters.retries,
    ...retryParameters(config.parameters),
    interval_ms: config.parameters.interval_ms,
    max_redirects: config.parameters.max_redirects,
  };
}
export function copyRequestConfig(source: RequestConfigInput): RequestConfigInput {
  return {
    name: `${source.name} 副本`,
    purpose: source.purpose,
    enabled: false,
    archived: false,
    revision: 0,
    parameters: { ...source.parameters, headers: { ...source.parameters.headers } },
  };
}

export function edgeClockOffset(serverDate: string | null, receivedAt: number, rejected: boolean) {
  const offset = Date.parse(serverDate ?? '') - receivedAt;
  if (!Number.isFinite(offset)) return null;
  // HTTP dates have second precision. Preserve local milliseconds on aligned clocks.
  return rejected || Math.abs(offset) >= 1000 ? offset : 0;
}

export function edgeSecondsLeft(start: string | null, end: string | null, now: number) {
  if (!end) return 0;
  // A rounded HTTP date can precede the event that started the countdown.
  const since = Date.parse(start ?? '');
  const effectiveNow = Number.isFinite(since) ? Math.max(now, since) : now;
  return Math.max(0, Math.ceil((Date.parse(end) - effectiveNow) / 1000));
}

export function edgeActivation(c: EdgeConnection, now: number) {
  const verified = !!c.verifiedUntil && Date.parse(c.verifiedUntil) > now;
  const wait = c.pending ? edgeSecondsLeft(c.lastCheckAt, c.activationNotBefore, now) : 0;
  return {
    verified,
    wait,
    ready: verified && (!c.pending || (c.activationNotBefore !== null && wait === 0)),
  };
}

export function message(error: unknown): string {
  if (!(error instanceof Error)) throw error;
  if (error instanceof TaskTransportError) {
    if (error.status === 401) return '登录已过期，请重新登录。';
    if (error.status === 403) return '你没有执行此操作的权限。';
    if (error.code === 'mock_target' || error.code === 'local_endpoint') return reason(error.code);
    if (error.code === 'no_eligible_targets')
      return '没有符合条件的目标。请检查博客的可见性、上架状态或 RSS 订阅源。';
    if (error.code === 'source_changed') return '配置已更新，请关闭弹窗并刷新后重新确认。';
    if (error.code === 'edge_activation_pending') return '新密钥尚未启用，请在倒计时结束后重试。';
    if (error.code === 'edge_pair_failed')
      return '连接验证未通过，请检查执行器地址和公钥集配置后重新验证。';
    if (error.code === 'edge_unavailable') return '暂时无法连接执行器，请检查连接状态后再试。';
    if (
      error.status === 409 &&
      (error.code.startsWith('signing_') ||
        error.code === 'master_key_missing' ||
        error.code === 'master_key_restore' ||
        error.code === 'request_config_unavailable' ||
        error.code === 'request_config_in_use')
    )
      return reason(error.code);
    if (error.status === 409)
      return error.currentState
        ? `操作未执行，运行当前为「${state(error.currentState)}」。`
        : '状态已变化，请刷新后重新操作。';
    if (error.status === 429) return '操作过于频繁，请稍后重试。';
    if (error.status === 422) return '配置无效，请检查时间表达式、时区和请求参数。';
    if (error.uncertain) return '未能确认操作结果，请先刷新列表。若需重试，请保持提交内容不变。';
  }
  return '操作暂时无法完成，请稍后刷新重试。';
}
export function date(value: string | null): string {
  return value
    ? new Date(value).toLocaleString('sv-SE', { timeZone: 'Asia/Shanghai', hour12: false })
    : '—';
}
export function state(value: string): string {
  const labels: Readonly<Record<string, string>> = {
    pending: '等待执行',
    blocked: '执行受阻',
    queued: '排队中',
    running: '运行中',
    pausing: '暂停中',
    paused: '已暂停',
    cancelling: '取消中',
    succeeded: '执行成功',
    partial_failed: '部分失败',
    timed_out: '已超时',
    skipped: '已跳过',
    retry_wait: '等待自动重试',
    authorized: '已授权',
    sent: 'Worker 已准备发送',
    received: '已收到结果',
    unknown: '发送情况未知',
    cancelled: '已取消',
    failed: '执行失败',
    generated: '待发布',
    published: '已发布',
    active: '使用中',
    retired: '已轮换',
    revoked: '已撤销',
  };
  return labels[value] ?? '状态待确认';
}
export function configurationRows(
  c: Configuration,
  kind: Run['kind'],
  source: Run['source'] = 'scheduled',
): readonly (readonly [string, string])[] {
  const repeated = source === 'retry' || source === 'rerun';
  return [
    ...(source === 'scheduled'
      ? ([
          ['调度', c.mode === 'cron' ? c.cron : `每 ${c.interval_seconds} 秒`],
          ['时区', c.timezone],
        ] as const)
      : []),
    [
      repeated ? '来源配置范围' : '目标范围',
      kind === 'verification'
        ? '按认证申请资格'
        : repeated
          ? c.scope === 'selected'
            ? `指定 ${c.site_ids.length} 个博客`
            : '全部博客'
          : scopeLabel(c),
    ],
    ...(kind === 'monitor'
      ? ([
          ['节点选择', c.force_dual ? '强制双节点' : '按访问范围'],
          ['正式采样', c.exclude_sample ? '不计入' : '计入'],
        ] as const)
      : []),
    ['平台传输余量', `${c.transport_allowance_seconds} 秒`],
    ['检测时限', `${c.timeout_seconds} 秒`],
    ['请求间隔', `${c.interval_ms} 毫秒`],
    ['并发', String(c.concurrency)],
    ['自动重试', retrySummary(c)],
    ['最大重定向', String(c.max_redirects)],
    ['运行时限', `${c.run_timeout_seconds} 秒`],
    ...(kind === 'rss'
      ? [['RSS 范围', c.feed_mode === 'default' ? '默认订阅源' : '全部启用订阅源'] as const]
      : []),
    ['请求签名', 'User-Agent 和 X-HeyBlog-Proof'],
    [
      '请求头',
      Object.entries(c.headers)
        .map(([k, v]) => `${k}: ${v}`)
        .join('\n') || '无',
    ],
  ];
}
export function scopeLabel(c: Configuration) {
  const visibility = c.include_hidden ? '可见和隐藏博客' : '可见博客';
  return c.scope === 'selected'
    ? `指定 ${c.site_ids.length} 个博客（仅限${visibility}）`
    : visibility;
}
export const outcomeLabels = { OK: '可访问', FAIL: '访问失败', UNKNOWN: '无法判定' };
export const platformNames = { EO: 'EdgeOne', CF: 'Cloudflare' };
export const errorLabels: Readonly<Record<string, string>> = {
  authorization_unavailable: '暂时无法获取请求授权',
  authorization_denied: '请求授权被拒绝',
  target: '目标访问失败',
  target_network: '无法连接目标',
  target_timeout: '目标响应超时',
  response_limit: '响应正文超出限制',
  platform_auth: '平台认证失败',
  platform_rate_limited: '平台请求受限',
  platform_exhausted: '平台额度耗尽',
  platform_timeout: '平台响应超时',
  platform_unconfigured: '未配置平台',
  unknown_delivery: '无法确认请求是否送达',
  probe_timeout: '试请求超时',
  unsafe_target: '目标地址不符合公网访问要求',
  proof_mismatch: '验证证明不匹配',
  configuration_changed: '请求配置已变更',
  target_changed: '目标信息已变更',
  interrupted: '执行中断',
  platform: '平台调用异常',
  security: '目标安全检查未通过',
  signature: '签名不可用',
  backoff: '平台退避中',
  challenge: '检测到安全验证页，无法确认页面可用性',
  target_rate_limited: '目标限制了请求频率',
  platform_unavailable: '平台暂不可用，未执行检测',
  dns_timeout: 'DNS 查询超时',
  dns_not_found: 'DNS 未找到目标地址',
  resolver: 'DNS 暂时不可用',
  cancelled: '已取消',
  invalid_feed: 'RSS 内容无效',
  target_http: '目标 HTTP 错误',
  incomplete_redirect: '未取得重定向后的完整结果',
};
export const kindLabels: Readonly<Record<string, string>> = {
  monitor: '站点检测',
  rss: 'RSS 抓取',
  verification: 'HTTP 认证',
};
export const purposeLabels: Readonly<Record<string, string>> = {
  ...kindLabels,
  probe: 'Edge 试请求',
};
export const routeLabels = {
  forced: '强制双节点',
  CN: '仅 EdgeOne 可用',
  GL: '仅 Cloudflare 可用',
  ALL: '双路均可用',
  NONE: '双路均不可用',
  unknown: '范围待判定',
  down: '站点不可用，双节点复查',
};
export const sourceLabels: Readonly<Record<string, string>> = {
  scheduled: '定时',
  manual: '手动',
  event: '业务触发',
  retry: '手动重试',
  rerun: '全部重跑',
};
export const actionLabels: Readonly<Record<string, string>> = {
  pause: '暂停',
  resume: '恢复',
  cancel: '取消运行',
  archive: '归档',
  unarchive: '取消归档',
  cleanup: '清理详情',
  retry: '手动重试',
  rerun: '全部重跑',
};
export function active(state: string): boolean {
  return ['queued', 'running', 'pausing', 'cancelling'].includes(state);
}
export const executionModes = {
  mock: { label: '本地模拟', description: '仅响应已登记的测试站点，不访问公网。' },
  live: { label: '本地公网', description: '通过本机访问公网，测试站点仍使用模拟响应。' },
  cloud: { label: '云端执行', description: '通过 Edge 节点访问公网。' },
};

export function nodeLabel(node: Record<string, string>): string {
  if (node.transport === 'mock') return '本地模拟 · 未访问公网';
  if (node.transport === 'live') return '本机发起公网请求';
  return node.colo ? '节点 ' + node.colo : '';
}

export const refreshLabels: Readonly<Record<string, string>> = {
  '': '尚未验证',
  refreshed: '已更新',
  revalidated: '缓存有效（304）',
  timeout: '验证超时',
  rejected: '验证未通过',
  unavailable: '连接不可用',
};

export function isSigningReason(code: string) {
  return code.startsWith('signing_') || code.startsWith('master_key_');
}

export function signingGuidance(codes: readonly string[]): string {
  if (codes.includes('master_key_restore') || codes.includes('signing_key_invalid'))
    return '无法解密已有密钥。请恢复原 API_REQUEST_SIGNING_MASTER_KEY 并重启 API。';
  if (codes.includes('master_key_missing')) {
    if (codes.includes('signing_key_missing'))
      return '缺少签名主密钥。首次配置可用 openssl rand -base64 32 生成，设置 API_REQUEST_SIGNING_MASTER_KEY 后重启 API，系统会自动生成并启用首把签名密钥。已有密钥时请恢复原主密钥。';
    return '缺少签名主密钥。请恢复原 API_REQUEST_SIGNING_MASTER_KEY 并重启 API。';
  }
  const steps = [];
  if (codes.includes('signing_revoked'))
    steps.push('签名密钥已撤销。请立即轮换，或生成并启用新密钥。');
  else if (codes.includes('signing_key_missing'))
    steps.push('缺少活动签名密钥。请立即轮换，或启用已发布的密钥。');
  if (codes.includes('signing_disabled'))
    steps.push('签发已暂停。请在签名策略中勾选「允许签发请求签名」并保存。');
  return steps.join('');
}

export function reason(value: string): string {
  const labels: Readonly<Record<string, string>> = {
    no_eligible_targets: '无符合条件目标',
    round_expired: '双路观察已超过五分钟',
    no_worker: '没有可领取任务的 Worker，请检查进程是否已启动并向 API 注册',
    no_dual_worker: '没有同时配置两个平台的可用 Worker',
    missing_cf: '未配置 Cloudflare',
    missing_eo: '未配置 EdgeOne',
    signing_disabled: '请求签名已暂停',
    rotation_failed: '签名密钥轮换失败，请检查签名服务后重试',
    master_key_missing: '缺少签名主密钥',
    signing_key_missing: '缺少活动签名密钥',
    signing_revoked: '活动签名密钥已撤销',
    signing_key_invalid: '签名密钥无法解密，请恢复原主密钥并重启 API',
    master_key_restore: '请恢复原主密钥并重启 API',
    local_endpoint: '执行器地址与本地端口不符，请在 Edge 节点中核对地址并重新验证',
    mock_target: '本地模拟仅支持已登记的测试站点，未访问公网',
    request_config_unavailable: '请求配置不可用',
    request_config_in_use: '此配置正在使用，请先将关联任务切换到其他配置。',
    cf_backoff: 'Cloudflare 等待恢复',
    eo_backoff: 'EdgeOne 等待恢复',
    worker_disabled: 'Worker 接口未启用',
    challenge_changed: '认证申请或验证证明已变更',
    request_interval: '等待下一次请求',
    retry_wait: '等待自动重试',
    run_deadline: '达到运行时限',
    recovery_limit: '故障接管次数已用尽',
    lease_expired: '等待重新领取',
    incomplete_execution: '部分线路未能完成',
    execution_failed: '未取得有效结果',
    run_cancelled: '运行已取消',
    stale_target: '目标信息已变更',
    platform_backoff: '等待平台恢复',
    timeout: '达到运行时限',
    recovery_exhausted: '故障接管次数已用尽',
  };
  if (value.startsWith('blocked:')) {
    const codes = value.slice(8).split(',');
    const blocked = codes.filter(
      (code) => code !== 'signing_key_missing' || !codes.includes('master_key_missing'),
    );
    return (
      '执行受阻，' +
      blocked.map((code) => labels[code] ?? errorLabels[code] ?? '执行条件未满足').join('、')
    );
  }
  return labels[value] ?? errorLabels[value] ?? (value ? '执行未完成，请查看目标结果' : '');
}

export function proofVerdict(result: ProofCheck): string {
  if (result.status === 'valid') {
    return {
      matched: '签名有效且请求匹配',
      unbound: '签名有效，未核对请求',
      mismatch: '请求不匹配',
    }[result.binding];
  }
  return {
    missing: '未提供签名',
    invalid: '签名无效',
    expired: '签名已过期',
    revoked: '密钥已撤销',
  }[result.status];
}
