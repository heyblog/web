import { type TaskQuery, taskQuery } from '../../api/task-center/tasks.types.ts';

export const sections = [
  { id: 'targets', label: '执行目标' },
  { id: 'attempts', label: '请求尝试' },
  { id: 'events', label: '事件时间线' },
  { id: 'snapshot', label: '参数快照' },
] as const;

export function readRunQuery(params: URLSearchParams, detail: boolean) {
  const page = Number(params.get('page'));
  const get = (key: string) => params.get(key) ?? '';
  const section = sections.find((item) => item.id === get('section'))?.id ?? 'targets';
  const filters: TaskQuery = detail
    ? {
        state: get('state'),
        site: get('site'),
        platform: get('platform'),
        outcome: get('outcome'),
        reason: get('reason'),
      }
    : {
        state: get('state'),
        kind: get('kind'),
        source: get('source'),
        schedule: get('schedule'),
        archived: params.get('archived') ?? 'false',
        from: get('from'),
        to: get('to'),
      };
  return {
    section,
    filters,
    page: Number.isInteger(page) && page >= 1 && page <= 1000000 ? page : 1,
  };
}

export function runSearch(filters: TaskQuery, page = 1) {
  const params = new URLSearchParams(taskQuery(filters));
  if (filters.archived === '') params.set('archived', '');
  if (page > 1) params.set('page', String(page));
  return params.toString();
}
export function localInput(iso?: string) {
  if (!iso || !Number.isFinite(Date.parse(iso))) return '';
  const time = new Date(iso);
  return new Date(time.getTime() - time.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
}
