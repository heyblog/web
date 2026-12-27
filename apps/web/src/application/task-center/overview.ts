import type { Readiness } from '../../api/task-center/edge.types.ts';

import { isSigningReason, platformNames, reason } from './model.ts';

export function metrics(states: Record<string, number>) {
  return [
    { state: 'queued', label: '排队中', count: states.queued ?? 0 },
    { state: 'running', label: '运行中', count: states.running ?? 0 },
    { state: 'paused', label: '已暂停', count: states.paused ?? 0 },
    {
      state: 'exceptional',
      label: '执行异常',
      count: (states.failed ?? 0) + (states.partial_failed ?? 0) + (states.timed_out ?? 0),
    },
  ];
}

export function blockers(data: Readiness | null, system: boolean) {
  if (!data) return [];
  const issues = new Map<string, string>();
  if (data.workers && !data.dual_workers) issues.set(reason('no_dual_worker'), '/tasks/workers');
  for (const p of data.platforms) {
    const href = '/tasks/edge/' + p.platform.toLowerCase();
    if (!p.paired) issues.set(platformNames[p.platform] + ' 尚未配对或已停用', href);
    for (const code of p.reasons) {
      if (isSigningReason(code))
        issues.set(reason(code), system ? '/tasks/signing' : '/tasks/edge');
      else if (code === 'worker_disabled' || code === 'no_worker')
        issues.set(reason(code), '/tasks/workers');
      else if (code.startsWith('missing_')) {
        if (p.paired)
          issues.set(platformNames[p.platform] + ' 没有可用的 Worker', '/tasks/workers');
      } else issues.set(reason(code), href);
    }
  }
  return Array.from(issues, ([label, href]) => ({ label, href }));
}
