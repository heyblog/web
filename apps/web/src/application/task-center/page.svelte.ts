import { message } from './model.ts';

// One read at a time. User actions wait for an earlier poll to finish.
export class TaskPage {
  busy = $state(false);
  loaded = $state(false);
  error = $state('');
  refreshError = $state('');
  notice = $state('');
  protected disposed = false;
  private polling: Promise<void> | null = null;
  private readonly read: (polling: boolean) => Promise<void>;
  constructor(read: (polling: boolean) => Promise<void>) {
    this.read = read;
  }

  private async load(polling = false) {
    await this.read(polling);
    this.loaded = true;
    this.refreshError = '';
  }

  async refresh() {
    return this.perform(() => this.load(), false);
  }
  protected async acceptedRefresh() {
    try {
      await this.load();
    } catch (error) {
      this.refreshError = message(error);
    }
  }
  async perform(action: () => Promise<void | string>, write = true) {
    if (this.busy || this.disposed) return false;
    this.busy = true;
    try {
      await this.polling;
      if (this.disposed) return false;
      this.error = '';
      if (write) this.notice = '';
      const result = await action();
      if (result) this.notice = result;
      return true;
    } catch (error) {
      if (!write && (this.loaded || this.notice)) this.refreshError = message(error);
      else this.error = message(error);
      return false;
    } finally {
      this.busy = false;
    }
  }

  mount(interval: number, enabled: () => boolean = () => true) {
    const poll = () => {
      if (this.busy || this.polling || document.hidden || this.disposed || !enabled()) return;
      this.polling = this.load(true)
        .catch((error: unknown) => {
          this.refreshError = message(error);
        })
        .finally(() => {
          this.polling = null;
        });
    };
    const timer = setInterval(poll, interval);
    document.addEventListener('visibilitychange', poll);
    return () => {
      this.disposed = true;
      clearInterval(timer);
      document.removeEventListener('visibilitychange', poll);
    };
  }
}
