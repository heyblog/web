import type { Readiness } from '../../api/task-center/edge.types.ts';
import { edgePlatforms } from '../../api/task-center/edge-management.types.ts';

import { platformNames } from './model.ts';

type PlatformStatus = Readiness['platforms'][number];

const states = {
  ready: { label: '已就绪', badgeClass: 'bg-success-bg text-success-fg' },
  attention: { label: '需关注', badgeClass: 'bg-warning-bg text-warning-fg' },
  unavailable: { label: '不可用', badgeClass: 'bg-danger-bg text-danger-fg' },
  disabled: { label: '未启用', badgeClass: 'bg-subtle text-fg' },
  unknown: { label: '未知', badgeClass: 'bg-subtle text-fg' },
};

function nodeState(item: PlatformStatus | undefined, backingOff: boolean): keyof typeof states {
  if (
    !item ||
    item.workers < 0 ||
    [item.retry_at, item.verified_at, item.refreshed_at].some(
      (at) => at !== null && !Number.isFinite(Date.parse(at)),
    )
  )
    return 'unknown';
  if (!item.paired) return 'disabled';
  const backoff = item.platform.toLowerCase() + '_backoff';
  if (
    !item.configured ||
    !item.signing_ready ||
    !item.workers ||
    item.reasons.some((code) => code !== backoff)
  )
    return 'unavailable';
  // Connection verification and the JWKS refresh share one check. Request
  // outcomes describe target sites, so they never determine node health.
  if (backingOff || ['timeout', 'rejected', 'unavailable'].includes(item.refresh_status))
    return 'attention';
  return 'ready';
}

export function edgeNodes(readiness: Readiness | null, now = Date.now()) {
  return edgePlatforms.map((platform) => {
    const matches = readiness?.platforms.filter((item) => item.platform === platform);
    const item = matches?.length === 1 ? matches[0] : undefined;
    const backingOff =
      !!item &&
      (item.reasons.includes(platform.toLowerCase() + '_backoff') ||
        (!!item.retry_at && Date.parse(item.retry_at) > now));
    const state = nodeState(item, backingOff);
    return {
      platform,
      name: platformNames[platform],
      href: '/tasks/edge/' + platform.toLowerCase(),
      item: state === 'unknown' ? undefined : item,
      backingOff,
      state,
      ...states[state],
    };
  });
}
