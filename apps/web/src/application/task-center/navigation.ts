import type { SessionUser } from '../../api/auth/auth.types.ts';
import { canManageTasks } from '../management/navigation.ts';

const pages = [
  { section: 'overview', group: '首页', label: '任务概览' },
  { section: 'runs', group: '任务运行', label: '运行记录' },
  { section: 'schedules', group: '任务运行', label: '调度计划' },
  { section: 'stats', group: '任务运行', label: '运行统计' },
  { section: 'workers', group: '执行环境', label: 'Worker 实例' },
  { section: 'edge', group: '执行环境', label: 'Edge 节点' },
  { section: 'probes', group: '执行环境', label: '试请求' },
  { section: 'configs', group: '配置管理', label: '请求配置' },
  { section: 'signing', group: '配置管理', label: '请求签名' },
] as const;
type Actor = Pick<SessionUser, 'role' | 'permissions'>;
export function taskNavigation(user: Actor) {
  if (!canManageTasks(user)) return [];
  return pages
    .filter((item) => item.section !== 'signing' || user.role === 'SYS_ADMIN')
    .map((item) => ({
      ...item,
      href: item.section === 'overview' ? '/tasks' : '/tasks/' + item.section,
    }));
}

const uuid = /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/iu;
export function taskRoute(user: Actor, path: string) {
  const [name, id, action, ...extra] = path.replace(/\/$/u, '').split('/');
  const page = taskNavigation(user).find(
    (item) => item.href === (name ? '/tasks/' + name : '/tasks'),
  );
  if (!page || extra.length || (action !== undefined && action !== 'edit')) return null;
  const { section } = page;
  const edit = action === 'edit';
  let heading: string = page.label;
  if (id !== undefined) {
    if (edit && (id === 'new' || (section !== 'configs' && section !== 'schedules'))) return null;
    if (section === 'edge') {
      if (id !== 'cf' && id !== 'eo') return null;
      heading = id === 'cf' ? 'Cloudflare' : 'EdgeOne';
    } else if (id === 'new') {
      if (section !== 'runs' && section !== 'schedules' && section !== 'configs') return null;
      heading = { runs: '新建手动任务', schedules: '新建调度', configs: '新建请求配置' }[section];
    } else {
      if (!uuid.test(id) || section === 'overview' || section === 'stats' || section === 'signing')
        return null;
      heading = {
        runs: '运行详情',
        schedules: edit ? '编辑调度' : '调度详情',
        configs: edit ? '编辑请求配置' : '请求配置详情',
        workers: 'Worker 实例详情',
        probes: '试请求结果',
      }[section];
    }
  }
  return { section, id, edit, heading };
}

export function legacyTaskPath(url: URL) {
  const run = url.searchParams.get('run');
  if (run && uuid.test(run)) return '/tasks/runs/' + run;
  if (
    url.pathname.replace(/\/$/u, '').endsWith('/request-signing') ||
    url.searchParams.get('view') === 'signing'
  )
    return '/tasks/signing';
  return url.pathname.replace(/\/$/u, '').endsWith('/edge') ? '/tasks/edge' : '/tasks';
}
