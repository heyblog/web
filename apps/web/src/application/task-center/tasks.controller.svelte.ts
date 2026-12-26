import type {
  ManualInput,
  MonitorOptions,
  RequestConfig,
  RequestConfigInput,
} from '../../api/task-center/configuration.types.ts';
import type { Readiness } from '../../api/task-center/edge.types.ts';
import type { Overview, Statistics, Worker } from '../../api/task-center/observability.types.ts';
import {
  createTaskMutations,
  taskAPI,
  TaskTransportError,
} from '../../api/task-center/task-center.browser.ts';
import type {
  BatchItem,
  Control,
  Page,
  RetrySelection,
  Run,
  Schedule,
  ScheduleInput,
  TaskQuery,
} from '../../api/task-center/tasks.types.ts';

import { active, message } from './model.ts';
import { emptyPage, RunDetailsState } from './run-details.svelte.ts';

export class TasksController {
  view = $state<'overview' | 'schedules' | 'configs' | 'runs' | 'stats' | 'workers' | 'signing'>(
    'overview',
  );
  readiness = $state<Readiness | null>(null);
  schedules = $state<Schedule[]>([]);
  configs = $state<RequestConfig[]>([]);
  runs = $state<Run[]>([]);
  workers = $state<Worker[]>([]);
  stats = $state<Statistics[]>([]);
  overview = $state<Overview | null>(null);
  runPage = $state<Page<Run>>(emptyPage());
  readonly details = new RunDetailsState();
  checked = $state<string[]>([]);
  batchResults = $state<BatchItem[]>([]);
  query = $state<TaskQuery>({ page: 1, page_size: 20, archived: 'false' });
  statsQuery = $state<TaskQuery>({});
  busy = $state(false);
  error = $state('');
  refreshError = $state('');
  notice = $state('');
  loaded = $state(false);
  private readonly mutations = createTaskMutations();
  private disposed = false;
  private polling: Promise<void> | null = null;
  get shouldPoll() {
    return (
      this.view !== 'signing' &&
      (this.workers.some((w) => w.online) ||
        this.runs.some((r) => active(r.state)) ||
        (this.details.selected !== null && active(this.details.selected.state)))
    );
  }
  async refresh() {
    return this.perform();
  }
  private async load(polling = false) {
    const current = (view: TasksController['view']) => !polling || this.view === view;
    const [schedules, runs, configs, overview, workers, stats, readiness] =
      await Promise.allSettled([
        current('schedules') ? taskAPI.schedules() : undefined,
        current('runs') ? taskAPI.runs(this.query) : undefined,
        current('configs') ? taskAPI.configs() : undefined,
        current('overview') ? taskAPI.overview() : undefined,
        current('workers') || current('overview') ? taskAPI.workers() : undefined,
        current('stats') ? taskAPI.stats(this.statsQuery) : undefined,
        current('overview') ? taskAPI.readiness() : undefined,
      ]);
    if (this.disposed) return;
    if (schedules.status === 'fulfilled' && schedules.value) this.schedules = schedules.value;
    if (runs.status === 'fulfilled' && runs.value) {
      this.runPage = runs.value;
      this.runs = runs.value.items;
    }
    if (configs.status === 'fulfilled' && configs.value) this.configs = configs.value;
    if (overview.status === 'fulfilled' && overview.value) this.overview = overview.value;
    if (workers.status === 'fulfilled' && workers.value) this.workers = workers.value;
    if (stats.status === 'fulfilled' && stats.value) this.stats = stats.value;
    if (readiness.status === 'fulfilled' && readiness.value) this.readiness = readiness.value;
    if (readiness.status === 'rejected') this.readiness = null;
    this.loaded = true;
    if (this.details.selected && (!polling || active(this.details.selected.state)))
      await this.details.load();
    const failure = [schedules, runs, configs, overview, workers, stats, readiness].find(
      (v) => v.status === 'rejected',
    );
    if (failure) throw failure.reason;
    this.refreshError = '';
  }
  private async perform(action?: () => Promise<void | string>, notice = ''): Promise<boolean> {
    if (this.busy || this.disposed) return false;
    this.busy = true;
    try {
      // Finish the old read before a mutation can replace its state.
      await this.polling;
      if (this.disposed) return false;
      this.error = '';
      this.refreshError = '';
      if (action) this.notice = '';
      const receipt = await (action ? action() : this.load());
      this.notice = receipt ?? notice;
      return true;
    } catch (error) {
      if (!action && this.notice) this.refreshError = message(error);
      else this.error = message(error);
      return false;
    } finally {
      this.busy = false;
    }
  }
  private async acceptedRefresh(selectID?: string) {
    try {
      await this.load();
    } catch (error) {
      this.refreshError = message(error);
    }
    if (selectID && !this.disposed) {
      try {
        await this.details.select(await taskAPI.detail(selectID));
      } catch (error) {
        this.refreshError = message(error);
      }
    }
  }
  async save(value: ScheduleInput, id?: string) {
    return this.perform(
      async () => {
        const saved = await this.mutations.save(value, id);
        this.schedules = [...this.schedules.filter((s) => s.id !== saved.id), saved];
        await this.acceptedRefresh();
      },
      id ? '调度已保存。' : '调度已创建，启用后才会定时运行。',
    );
  }
  async saveConfig(value: RequestConfigInput, id?: string) {
    return this.perform(async () => {
      const saved = await this.mutations.saveConfig(value, id);
      const previous = this.configs.find((c) => c.id === saved.id);
      this.configs = [
        ...this.configs.filter((c) => c.id !== saved.id),
        previous
          ? {
              ...saved,
              references: previous.references,
              verification_default: previous.verification_default,
            }
          : saved,
      ];
      await this.acceptedRefresh();
    }, '请求配置已保存。');
  }
  async toggle(value: Schedule) {
    return this.save({ ...value, enabled: !value.enabled }, value.id);
  }
  async archiveSchedule(value: Schedule) {
    return this.save({ ...value, enabled: false, archived: !value.archived }, value.id);
  }
  async run(value: Schedule, includeHidden?: boolean, options?: MonitorOptions) {
    return this.perform(async () => {
      const id = await this.mutations.run(value.id, includeHidden, options);
      await this.acceptedRefresh(id);
      return `运行已创建：${id}`;
    });
  }
  async create(value: ManualInput) {
    return this.perform(async () => {
      const id = await this.mutations.create(value);
      await this.acceptedRefresh(id);
      return `手动任务已创建：${id}`;
    });
  }
  async select(value: Run) {
    return this.perform(() => this.details.select(value), '');
  }
  async selectID(id: string) {
    return this.perform(async () => {
      await this.details.select(await taskAPI.detail(id));
    }, '');
  }
  async control(value: Run, action: Control) {
    return this.perform(async () => {
      let saved: Run;
      try {
        saved = await this.mutations.control(value.id, action);
      } catch (error) {
        if (error instanceof TaskTransportError && error.status === 409)
          await this.acceptedRefresh();
        throw error;
      }
      if (this.details.selected?.id === saved.id) this.details.selected = saved;
      this.runs = this.runs.map((r) => (r.id === saved.id ? saved : r));
      await this.acceptedRefresh();
    }, '操作已受理，当前状态已更新。');
  }
  async retry(value: Run, selection: RetrySelection, options?: MonitorOptions) {
    return this.perform(async () => {
      const id = await this.mutations.retry(value.id, selection, options);
      await this.acceptedRefresh(id);
      return `已创建新运行：${id}`;
    });
  }
  async batch(action: Control) {
    return this.perform(async () => {
      this.batchResults = await this.mutations.batch(this.checked, action);
      this.checked = this.batchResults.filter((r) => r.code !== 'accepted').map((r) => r.id);
      await this.acceptedRefresh();
    }, '批量操作已处理，请查看逐项结果。');
  }
  async cleanup(value: Run, confirmation: string) {
    return this.perform(async () => {
      this.details.selected = await this.mutations.cleanup(value.id, confirmation);
      await this.acceptedRefresh();
    }, '运行详情已清理。');
  }
  async worker(id: string, action: 'drain' | 'resume') {
    return this.perform(async () => {
      await this.mutations.worker(id, action);
      await this.acceptedRefresh();
    }, '实例操作已受理。');
  }
  async bindVerification(id: string) {
    return this.perform(async () => {
      await this.mutations.bindVerification(id);
      this.configs = this.configs.map((config) => ({
        ...config,
        verification_default: config.id === id,
      }));
      await this.acceptedRefresh();
    }, '认证默认配置已更新。');
  }
  async filter(query: TaskQuery) {
    return this.perform(async () => {
      this.query = { ...query, page: 1, page_size: 20 };
      this.checked = [];
      await this.load();
    }, '');
  }
  async filterStats(query: Pick<TaskQuery, 'kind' | 'from' | 'to'>) {
    return this.perform(async () => {
      const stats = await taskAPI.stats(query);
      this.statsQuery = query;
      this.stats = stats;
    }, '');
  }
  async page(page: number) {
    return this.perform(async () => {
      this.query = { ...this.query, page };
      this.checked = [];
      await this.load();
    }, '');
  }
  async filterDetails(query: TaskQuery) {
    return this.perform(() => this.details.filter(query));
  }
  async detailPage(kind: 'targets' | 'attempts' | 'events', page: number) {
    return this.perform(() => this.details.page(kind, page), '');
  }
  async download(format: 'csv' | 'json') {
    return this.perform(() => this.details.download(format), '导出已准备。');
  }
  startPolling() {
    const poll = () => {
      if (document.hidden || !this.shouldPoll || this.busy || this.polling || this.disposed) return;
      this.polling = this.load(true)
        .catch((error: unknown) => {
          if (!this.disposed) this.refreshError = message(error);
        })
        .finally(() => {
          this.polling = null;
        });
    };
    const timer = setInterval(() => {
      void poll();
    }, 3000);
    const onVisibility = () => {
      void poll();
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      this.disposed = true;
      this.details.dispose();
      clearInterval(timer);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }
}
