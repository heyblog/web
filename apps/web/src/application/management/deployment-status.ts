import type {
  DeploymentState,
  DeploymentStatus,
} from '../../api/deployment-status/deployment-status.types.ts';
import type { Readiness } from '../../api/task-center/edge.types.ts';
import { edgeNodes } from '../task-center/edge-health.ts';
import { date } from '../task-center/model.ts';

const states = {
  healthy: { label: '正常', badgeClass: 'bg-success-bg text-success-fg' },
  degraded: { label: '需关注', badgeClass: 'bg-warning-bg text-warning-fg' },
  unavailable: { label: '不可用', badgeClass: 'bg-danger-bg text-danger-fg' },
  unknown: { label: '未知', badgeClass: 'bg-subtle text-fg' },
};

function differentVersions(web: string, status: DeploymentStatus | null) {
  if (!status) return false;
  if (status.worker.mixed_commits) return true;
  const versions = [web, status.api.commit, status.worker.online_count ? status.worker.commit : '']
    .filter((value) => /^[a-f0-9]{7,64}$/iu.test(value))
    .map((value) => value.toLowerCase())
    .sort((a, b) => b.length - a.length);
  return versions.some((version) => !versions[0]?.startsWith(version));
}

function service(name: string, state?: DeploymentState, detail = '') {
  return { name, detail, href: undefined, ...states[state ?? 'unknown'] };
}

export function deploymentPanel(
  status: DeploymentStatus | null,
  readiness: Readiness | null,
  webCommit: string,
) {
  const nodes = edgeNodes(readiness);
  const enabled = nodes.filter((node) => node.state !== 'disabled');
  const services = status ? [status.api, status.worker, status.database, status.redis] : [];
  const mismatch = differentVersions(webCommit, status);
  const unavailable =
    services.some(({ state }) => state === 'unavailable') ||
    (enabled.length > 0 && enabled.every(({ state }) => state === 'unavailable'));
  const attention =
    !status ||
    mismatch ||
    services.some(({ state }) => state === 'degraded') ||
    enabled.some(({ state }) => state !== 'ready');
  const overall = unavailable
    ? states.unavailable
    : attention
      ? states.degraded
      : { ...states.healthy, label: '整体运行正常' };
  const worker = status?.worker;
  const backup = status?.database.last_backup_at;
  const groups = [
    {
      title: '应用服务',
      rows: [
        service('Web', 'healthy'),
        service('API', status?.api.state, status ? `启动时间 ${date(status.api.started_at)}` : ''),
        service(
          'Worker',
          worker?.state,
          worker
            ? [
                `${worker.online_count}/${worker.known_count} 在线`,
                worker.latest_heartbeat_at ? `最近心跳 ${date(worker.latest_heartbeat_at)}` : '',
                worker.draining ? '有实例已停止领取' : '',
              ]
                .filter(Boolean)
                .join(' · ')
            : '',
        ),
      ],
    },
    {
      title: '基础设施',
      rows: [
        service(
          'PostgreSQL',
          status?.database.state,
          backup ? `上次验证备份 ${date(backup)}` : status ? '暂无已验证的异地备份记录' : '',
        ),
        service('Redis', status?.redis.state),
      ],
    },
    {
      title: 'Edge 节点',
      rows: nodes.map(({ name, item, href, label, badgeClass }) => ({
        name,
        href,
        label,
        badgeClass,
        detail: item
          ? `${item.workers} 个可用 Worker · ${item.verified_at ? '最近检查 ' + date(item.verified_at) : '暂无检查记录'}`
          : '',
      })),
    },
  ];
  return { overall, mismatch, groups };
}
