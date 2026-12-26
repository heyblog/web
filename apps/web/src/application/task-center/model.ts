import type {
  RequestConfig,
  RequestConfigInput,
} from '../../api/task-center/configuration.types.ts';
import { TaskTransportError } from '../../api/task-center/task-center.browser.ts';
import type { Configuration, Run, ScheduleInput } from '../../api/task-center/tasks.types.ts';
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
      interval_ms: 1000,
      concurrency: 2,
      retries: 0,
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
    retries: config.parameters.retries,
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

export function message(error: unknown): string {
  if (!(error instanceof Error)) throw error;
  if (error instanceof TaskTransportError) {
    if (error.status === 401) return '登录已过期，请重新登录。';
    if (error.status === 403) return '你没有执行此操作的权限。';
    if (
      error.status === 409 &&
      (error.code.startsWith('signing_') ||
        error.code === 'master_key_missing' ||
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
    ? new Date(value).toLocaleString('zh-CN', { timeZone: 'Asia/Shanghai', hour12: false })
    : '—';
}
export function state(value: string): string {
  const labels: Readonly<Record<string, string>> = {
    pending: '等待执行',
    blocked: '执行受阻',
    queued: '排队中',
    running: '执行中',
    pausing: '暂停中',
    paused: '已暂停',
    cancelling: '取消中',
    succeeded: '执行成功',
    partial_failed: '执行不完整',
    timed_out: '已超时',
    skipped: '已跳过',
    retry_wait: '等待重试',
    authorized: '已授权',
    sent: '已报告发送',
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
): readonly (readonly [string, string])[] {
  return [
    ['调度', c.mode === 'cron' ? c.cron : `每 ${c.interval_seconds} 秒`],
    ['时区', c.timezone],
    ['目标范围', kind === 'verification' ? '按认证申请资格' : scopeLabel(c)],
    ...(kind === 'monitor'
      ? ([
          ['节点选择', c.force_dual ? '强制双节点' : '按访问范围'],
          ['正式采样', c.exclude_sample ? '不计入' : '计入'],
        ] as const)
      : []),
    ['超时', `${c.timeout_seconds} 秒`],
    ['请求间隔', `${c.interval_ms} 毫秒`],
    ['并发', String(c.concurrency)],
    ['额外重试', String(c.retries)],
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
  CN: '仅内地可用',
  GL: '仅海外可用',
  ALL: '两地均可用',
  NONE: '两地均不可用',
  unknown: '范围待判定',
  down: '站点不可用，双节点复查',
};
export const sourceLabels: Readonly<Record<string, string>> = {
  scheduled: '定时',
  manual: '手动',
  event: '业务触发',
  retry: '失败重试',
  rerun: '全部重跑',
};
export const actionLabels: Readonly<Record<string, string>> = {
  pause: '暂停',
  resume: '恢复',
  cancel: '取消运行',
  archive: '归档',
  unarchive: '取消归档',
  cleanup: '清理详情',
  retry: '重试失败目标',
  rerun: '全部重新运行',
};
export function active(state: string): boolean {
  return ['queued', 'running', 'pausing', 'cancelling'].includes(state);
}
export function reason(value: string): string {
  const labels: Readonly<Record<string, string>> = {
    no_eligible_targets: '无符合条件目标',
    round_expired: '双路观察已超过五分钟',
    no_worker: '没有可领取任务的 Worker',
    no_dual_worker: '没有同时配置两个平台的可用 Worker',
    missing_cf: '未配置 Cloudflare',
    missing_eo: '未配置 EdgeOne',
    signing_disabled: '请求签名已暂停',
    rotation_failed: '签名密钥轮换失败，请检查签名服务后重试',
    master_key_missing: '缺少签名主密钥',
    signing_key_missing: '缺少活动签名密钥',
    signing_revoked: '活动签名密钥已撤销',
    signing_key_invalid: '签名密钥无法使用，请检查主密钥或轮换密钥',
    request_config_unavailable: '请求配置不可用',
    request_config_in_use: '此配置正在使用，请先将关联任务切换到其他配置。',
    cf_backoff: 'Cloudflare 等待恢复',
    eo_backoff: 'EdgeOne 等待恢复',
    worker_disabled: 'Worker 接口未启用',
    challenge_changed: '认证申请或验证证明已变更',
    request_interval: '等待下一次请求',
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
  if (value.startsWith('blocked:'))
    return (
      '执行受阻，' +
      value
        .slice(8)
        .split(',')
        .map((code) => labels[code] ?? errorLabels[code] ?? '执行条件未满足')
        .join('、')
    );
  return labels[value] ?? errorLabels[value] ?? (value ? '执行未完成，请查看目标结果' : '');
}
