import { SvelteURLSearchParams } from 'svelte/reactivity';

import type {
  ExecutionOptions,
  ManualInput,
  RequestConfig,
  RequestConfigInput,
  Schedule,
  ScheduleInput,
} from '../../api/task-center/configuration.types.ts';
import {
  createTaskMutations,
  taskAPI,
  TaskTransportError,
} from '../../api/task-center/task-center.browser.ts';

import { TaskEnvironment } from './environment.svelte.ts';
import { canCopyRun } from './execution.ts';
import { copyRequestConfig, message, newSchedule } from './model.ts';

export interface EditorRoute {
  section: 'schedules' | 'configs' | 'runs';
  id?: string;
  edit?: boolean;
}

const pageSize = 20;

function pageOf<T extends { id: string; archived: boolean }>(
  items: T[],
  archived: boolean,
  requested: number,
  detail?: string,
  anchor?: string,
) {
  const matches = items.filter((item) => archived || !item.archived);
  const index = anchor ? matches.findIndex((item) => item.id === anchor) : -1;
  const page =
    index >= 0
      ? Math.floor(index / pageSize) + 1
      : Math.min(requested, Math.max(1, Math.ceil(matches.length / pageSize)));
  return {
    page,
    total: matches.length,
    items: detail
      ? items.filter((item) => item.id === detail)
      : matches.slice((page - 1) * pageSize, page * pageSize),
  };
}

export class TaskEditorController {
  readonly route: EditorRoute;
  readonly editing: boolean;
  readonly environment = new TaskEnvironment();
  schedules = $state<Schedule[]>([]);
  configs = $state<RequestConfig[]>([]);
  siteNames = $state.raw<Record<string, string>>({});
  scheduleDraft = $state<ScheduleInput | null>(null);
  configDraft = $state<RequestConfigInput | null>(null);
  archived = $state(false);
  private requestedPage = $state(1);
  private copy = $state('');
  private anchor = '';
  get copyingRun() {
    return this.route.section === 'runs' && !!this.copy;
  }
  get config() {
    return this.configs.find((item) => item.id === this.route.id);
  }
  get builtin() {
    return this.schedules.find((item) => item.builtin);
  }
  get schedulePage() {
    return pageOf(this.schedules, this.archived, this.requestedPage, this.route.id, this.anchor);
  }
  get configPage() {
    return pageOf(this.configs, this.archived, this.requestedPage, this.route.id, this.anchor);
  }
  busy = $state(false);
  loaded = $state(false);
  error = $state('');
  refreshError = $state('');
  notice = $state('');
  destination = $state('');
  private readonly mutations = createTaskMutations();
  private disposed = false;
  private polling: Promise<void> | null = null;

  constructor(route: EditorRoute) {
    this.route = route;
    this.editing = route.id === 'new' || !!route.edit;
  }
  readQuery(query: URLSearchParams, hash = '') {
    this.archived = query.get('archived') === 'true';
    const page = Number(query.get('page'));
    this.requestedPage = Number.isSafeInteger(page) && page > 0 ? page : 1;
    if (this.route.id === 'new') this.copy = query.get('copy') ?? '';
    const prefix = '#' + this.route.section + '-';
    if (!this.route.id && hash.startsWith(prefix)) this.anchor = hash.slice(prefix.length);
  }
  get backHref() {
    const { id, section } = this.route;
    const target = id === 'new' ? this.copy : id;
    return (
      this.href() +
      (target && section !== 'runs' ? '#' + section + '-' + encodeURIComponent(target) : '')
    );
  }
  href(path = '', page = this.requestedPage, archived = this.archived, copy?: string) {
    const query = new SvelteURLSearchParams({
      ...(archived ? { archived: 'true' } : {}),
      ...(page > 1 ? { page: String(page) } : {}),
      ...(copy ? { copy } : {}),
    }).toString();
    return '/tasks/' + this.route.section + path + (query ? '?' + query : '');
  }
  duplicate(id: string) {
    return this.href('/new', this.requestedPage, this.archived, id);
  }
  protectedConfig(config: RequestConfig) {
    return (
      config.verification_default || this.builtin?.configuration.request_config_id === config.id
    );
  }

  private async load() {
    const { section, id, edit } = this.route;
    const creating = id === 'new';
    const copyingRun = this.copyingRun;
    // The builtin schedule identifies the protected monitoring configuration.
    const needSchedules =
      section !== 'runs' && (!creating || (section === 'schedules' && !!this.copy));
    const needConfigs = section !== 'configs' || !creating || !!this.copy;
    if (copyingRun && !/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/iu.test(this.copy)) {
      this.loaded = true;
      return;
    }
    const [schedules, configs, run] = await Promise.all([
      needSchedules
        ? taskAPI.schedules(section === 'schedules' && this.editing ? this.copy || id : undefined)
        : [],
      needConfigs ? taskAPI.configs() : [],
      copyingRun ? taskAPI.detail(this.copy, true) : null,
    ]);
    if (this.disposed) return;
    this.schedules = schedules;
    this.configs = configs;
    if (!id && !this.loaded) {
      // A saved edit may have moved the row to a different page.
      this.requestedPage = (section === 'configs' ? this.configPage : this.schedulePage).page;
      this.anchor = '';
    }
    this.loaded = true;
    if (!this.editing) return;
    if (section === 'configs') {
      const source = this.configs.find((c) => c.id === (this.copy || id));
      if (!source && (edit || this.copy)) return;
      this.configDraft = source
        ? this.copy
          ? copyRequestConfig(source)
          : source
        : {
            name: '',
            purpose: 'monitor',
            enabled: false,
            archived: false,
            revision: 0,
            parameters: newSchedule().configuration,
          };
    } else if (run) {
      this.siteNames = run.site_names;
      this.scheduleDraft = null;
      if (canCopyRun(run))
        this.scheduleDraft = { ...newSchedule(), kind: run.kind, configuration: run.snapshot };
    } else {
      const source = this.schedules.find((s) => s.id === (this.copy || id));
      if (source?.builtin || (!source && (edit || this.copy))) return;
      this.siteNames = source?.site_names ?? {};
      this.scheduleDraft = source
        ? this.copy
          ? {
              ...newSchedule(),
              name: source.name + ' 副本',
              kind: source.kind,
              configuration: source.configuration,
            }
          : source
        : newSchedule();
    }
  }
  async refresh() {
    if (this.busy || this.disposed) return false;
    if (this.route.section !== 'configs') void this.environment.refresh();
    this.busy = true;
    this.error = '';
    try {
      await this.polling;
      if (this.disposed) return false;
      await this.load();
      this.refreshError = '';
      return true;
    } catch (error) {
      if (this.loaded || this.notice) this.refreshError = message(error);
      else this.error = message(error);
      return false;
    } finally {
      this.busy = false;
    }
  }
  private async mutate(action: () => Promise<{ notice: string; destination?: string }>) {
    if (this.busy || this.disposed || this.destination) return false;
    this.busy = true;
    this.error = '';
    this.notice = '';
    try {
      // A read started before this change must not replace its receipt or revision.
      await this.polling;
      if (this.disposed) return false;
      const receipt = await action();
      this.notice = receipt.notice;
      this.refreshError = '';
      if (receipt.destination) this.destination = receipt.destination;
      else {
        try {
          await this.load();
        } catch (error) {
          this.refreshError = message(error);
        }
      }
      return true;
    } catch (error) {
      this.error = message(error);
      return false;
    } finally {
      this.busy = false;
    }
  }
  save(value: ScheduleInput, id?: string) {
    return this.mutate(async () => {
      const saved = await this.mutations.save(value, id);
      const index = this.schedules.findIndex((s) => s.id === saved.id);
      if (index < 0) this.schedules.push(saved);
      else this.schedules[index] = saved;
      return {
        notice: id ? '调度已保存。' : '调度已创建，启用后才会定时运行。',
        destination: this.editing ? this.href('/' + encodeURIComponent(saved.id)) : undefined,
      };
    });
  }
  saveConfig(value: RequestConfigInput, id?: string) {
    return this.mutate(async () => {
      const saved = await this.mutations.saveConfig(value, id);
      const previous = this.configs.find((c) => c.id === saved.id);
      // Only the list response contains the authoritative bindings.
      if (previous)
        this.configs = this.configs.map((c) =>
          c.id === saved.id
            ? {
                ...saved,
                references: previous.references,
                verification_default: previous.verification_default,
              }
            : c,
        );
      else this.configs.push(saved);
      return {
        notice: '请求配置已保存。',
        destination: this.editing ? this.href('/' + encodeURIComponent(saved.id)) : undefined,
      };
    });
  }
  scheduleChanged(value: Schedule, config: RequestConfig) {
    const current = this.schedules.find((s) => s.id === value.id);
    const request = this.configs.find((c) => c.id === config.id);
    return (
      !current ||
      current.archived ||
      current.builtin ||
      current.revision !== value.revision ||
      current.configuration.request_config_id !== config.id ||
      !request?.enabled ||
      request.archived ||
      request.revision !== config.revision ||
      request.purpose !== current.kind
    );
  }
  run(value: Schedule, config: RequestConfig, options: ExecutionOptions) {
    return this.mutate(async () => {
      if (this.scheduleChanged(value, config)) throw new TaskTransportError(409, 'source_changed');
      const id = await this.mutations.run(value.id, {
        ...options,
        revision: value.revision,
        request_config_revision: config.revision,
      });
      return { notice: '运行已创建：' + id, destination: '/tasks/runs/' + id };
    });
  }
  create(value: ManualInput) {
    return this.mutate(async () => {
      const id = await this.mutations.create(value);
      return { notice: '手动任务已创建：' + id, destination: '/tasks/runs/' + id };
    });
  }
  bindVerification(id: string) {
    return this.mutate(async () => {
      await this.mutations.bindVerification(id);
      this.configs = this.configs.map((config) => ({
        ...config,
        verification_default: config.id === id,
      }));
      return { notice: '认证默认配置已更新。' };
    });
  }
  startPolling() {
    const poll = () => {
      if (
        (this.error && !this.loaded) ||
        document.hidden ||
        this.busy ||
        this.polling ||
        this.disposed ||
        this.destination
      )
        return;
      this.polling = this.load()
        .then(() => {
          this.refreshError = '';
        })
        .catch((error: unknown) => {
          if (!this.disposed) this.refreshError = message(error);
        })
        .finally(() => {
          this.polling = null;
        });
    };
    if (this.editing || this.route.section !== 'schedules')
      return () => {
        this.disposed = true;
      };
    const timer = setInterval(poll, 30000);
    document.addEventListener('visibilitychange', poll);
    return () => {
      this.disposed = true;
      clearInterval(timer);
      document.removeEventListener('visibilitychange', poll);
    };
  }
}
