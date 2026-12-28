import { SvelteURLSearchParams } from 'svelte/reactivity';

import type { ExecutionOptions } from '../../api/task-center/configuration.types.ts';
import {
  createTaskMutations,
  taskAPI,
  TaskTransportError,
} from '../../api/task-center/task-center.browser.ts';
import type {
  BatchItem,
  Control,
  RetrySelection,
  Run,
  Schedule,
  TaskQuery,
} from '../../api/task-center/tasks.types.ts';

import { active } from './model.ts';
import { TaskPage } from './page.svelte.ts';
import { emptyPage, RunDetailsState } from './run-details.svelte.ts';
import { readRunQuery, runSearch } from './run-query.ts';

export class RunsController extends TaskPage {
  runPage = $state.raw(emptyPage<Run>());
  details = new RunDetailsState();
  schedules = $state.raw<Schedule[]>([]);
  scheduleError = $state(false);
  checked = $state<string[]>([]);
  batchResults = $state<BatchItem[]>([]);
  private readonly mutations = createTaskMutations();
  readonly id?: string;
  readonly query: ReturnType<typeof readRunQuery>;
  private readonly listQuery: ReturnType<typeof readRunQuery>;
  constructor(id: string | undefined, search: string) {
    super((polling) => this.readRuns(polling));
    this.id = id;
    const params = new SvelteURLSearchParams(search);
    this.query = readRunQuery(params, !!id);
    this.listQuery = id
      ? readRunQuery(new SvelteURLSearchParams(params.get('back') ?? ''), false)
      : this.query;
    this.details.filters = this.query.filters;
  }
  get back() {
    return runSearch(this.listQuery.filters, this.listQuery.page);
  }
  get runs() {
    return this.runPage.items;
  }
  get shouldPoll() {
    if (this.id) return !!this.details.selected && active(this.details.selected.state);
    return this.runs.some((run) => active(run.state));
  }

  private async readRuns(polling: boolean) {
    const { section, filters, page } = this.query;
    if (this.id) {
      await this.details.load(this.id, section, page);
      return;
    }
    const [runs, schedules] = await Promise.allSettled([
      taskAPI.runs({ ...filters, page, page_size: 20 }),
      polling ? undefined : taskAPI.schedules(),
    ]);
    if (this.disposed) return;
    if (schedules.status === 'fulfilled' && schedules.value) {
      this.schedules = schedules.value;
      this.scheduleError = false;
    } else if (schedules.status === 'rejected') this.scheduleError = true;
    if (runs.status === 'rejected') throw runs.reason;
    const lastPage = Math.max(1, Math.ceil(runs.value.total / 20));
    if (!this.loaded && page > lastPage) {
      this.runPage = runs.value.total
        ? await taskAPI.runs({ ...filters, page: lastPage, page_size: 20 })
        : { ...runs.value, page: lastPage };
      this.query.page = lastPage;
    } else this.runPage = runs.value;
    this.checked = this.checked.filter((id) => this.runs.some((run) => run.id === id));
  }
  listHref(filters: TaskQuery, page = 1) {
    return '/tasks/runs?' + runSearch(filters, page);
  }
  runHref(id: string) {
    return '/tasks/runs/' + id + '?' + new SvelteURLSearchParams({ back: this.back });
  }
  detailHref(section: string, filters = this.query.filters, page = 1) {
    const params = new SvelteURLSearchParams(runSearch(filters, page));
    params.set('section', section);
    params.set('back', this.back);
    return '/tasks/runs/' + this.id + '?' + params + '#run-content';
  }
  detailPage(section: string, page: number) {
    window.location.assign(this.detailHref(section, this.query.filters, page));
  }
  filterDetails(filters: TaskQuery) {
    window.location.assign(this.detailHref(this.query.section, filters));
  }
  async control(value: Run, action: Control) {
    return this.perform(async () => {
      try {
        this.details.selected = await this.mutations.control(value.id, action);
      } catch (error) {
        if (error instanceof TaskTransportError && error.status === 409)
          await this.acceptedRefresh();
        throw error;
      }
      await this.acceptedRefresh();
      return '操作已受理。';
    });
  }
  async retry(value: Run, selection: RetrySelection, options: ExecutionOptions) {
    return this.perform(async () => {
      const id = await this.mutations.retry(value.id, selection, options);
      if (!this.disposed) window.location.assign(this.runHref(id));
      return '已创建新运行：' + id;
    });
  }
  async batch(action: Control) {
    return this.perform(async () => {
      if (!this.checked.length) return;
      this.batchResults = await this.mutations.batch(this.checked, action);
      this.checked = this.batchResults.filter((r) => r.code !== 'accepted').map((r) => r.id);
      await this.acceptedRefresh();
      return '批量操作已处理，请查看逐项结果。';
    });
  }
  async cleanup(value: Run, confirmation: string) {
    return this.perform(async () => {
      this.details.selected = await this.mutations.cleanup(value.id, confirmation);
      await this.acceptedRefresh();
      return '运行详情已清理。';
    });
  }
  async download(format: 'csv' | 'json') {
    return this.perform(async () => {
      await this.details.download(format);
      return '导出已准备。';
    });
  }
}
