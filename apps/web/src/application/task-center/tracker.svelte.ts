import { TaskTransportError } from '../../api/task-center/task-center.browser.ts';

import { active, message } from './model.ts';

// Follow an accepted operation without resubmitting it if a status read fails.
export class TaskTracker<T extends { state: string }> {
  id = $state('');
  current = $state.raw<T | null>(null);
  busy = $state(false);
  loading = $state(false);
  error = $state('');
  paused = $state(false);
  private disposed = false;
  private readonly read: (id: string) => Promise<T>;
  constructor(read: (id: string) => Promise<T>) {
    this.read = read;
  }
  get following() {
    return this.id !== '' && !this.paused && (!this.current || active(this.current.state));
  }
  async start(create: () => Promise<string>, invalidInput?: string) {
    if (this.busy || this.loading || this.following || this.disposed) return;
    this.busy = true;
    this.error = '';
    try {
      const id = await create();
      if (this.disposed) return;
      this.id = id;
      this.current = null;
      this.paused = false;
      await this.refresh();
      return id;
    } catch (error) {
      this.error =
        invalidInput && error instanceof TaskTransportError && error.status === 422
          ? invalidInput
          : message(error);
    } finally {
      this.busy = false;
    }
  }
  async refresh() {
    if (!this.id || this.disposed || this.loading) return;
    this.loading = true;
    try {
      const value = await this.read(this.id);
      if (this.disposed) return;
      this.current = value;
      this.paused = false;
      this.error = '';
    } catch (error) {
      if (this.disposed) return;
      this.paused = true;
      this.error =
        error instanceof TaskTransportError && error.status === 404
          ? '记录不存在或已过期。'
          : '未能更新执行结果，请刷新结果。';
    } finally {
      this.loading = false;
    }
  }
  mount() {
    const poll = () => {
      if (!document.hidden && this.following) void this.refresh();
    };
    const timer = setInterval(poll, 3000);
    document.addEventListener('visibilitychange', poll);
    return () => {
      this.disposed = true;
      clearInterval(timer);
      document.removeEventListener('visibilitychange', poll);
    };
  }
}
