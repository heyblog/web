import type { Attempt, TaskEvent } from '../../api/task-center/observability.types.ts';
import { taskAPI } from '../../api/task-center/task-center.browser.ts';
import type { Page, Run, Target, TaskQuery } from '../../api/task-center/tasks.types.ts';

export function emptyPage<T>(): Page<T> {
  return { items: [], page: 1, page_size: 20, total: 0 };
}

export class RunDetailsState {
  selected = $state<Run | null>(null);
  targetPage = $state<Page<Target>>(emptyPage());
  attemptPage = $state<Page<Attempt>>(emptyPage());
  eventPage = $state<Page<TaskEvent>>(emptyPage());
  filters = $state<TaskQuery>({});
  private disposed = false;

  contentError = $state(false);
  async load(id: string, section: 'targets' | 'attempts' | 'events' | 'snapshot', page: number) {
    const run = await taskAPI.detail(id);
    if (this.disposed) return;
    this.selected = run;
    try {
      const { site, platform, outcome, reason } = this.filters;
      if (section === 'targets')
        this.targetPage = await taskAPI.targets(id, { ...this.filters, page });
      if (section === 'attempts')
        this.attemptPage = await taskAPI.attempts(id, { site, platform, outcome, reason, page });
      if (section === 'events') this.eventPage = await taskAPI.events(id, { page });
      this.contentError = false;
    } catch {
      this.contentError = true;
    }
  }

  async download(format: 'csv' | 'json') {
    if (!this.selected) return;
    const id = this.selected.id;
    const blob = await taskAPI.export(id, format, { ...this.filters });
    if (this.disposed) return;
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = url;
    link.download = `task-${id}.${format}`;
    link.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  dispose() {
    this.disposed = true;
    this.selected = null;
  }
}
