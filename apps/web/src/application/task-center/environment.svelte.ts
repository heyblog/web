import type { Readiness } from '../../api/task-center/edge.types.ts';
import { taskAPI } from '../../api/task-center/task-center.browser.ts';

export class TaskEnvironment {
  readiness = $state.raw<Readiness | null>(null);
  loading = $state(true);
  private generation = 0;

  async refresh(force = false) {
    if (!force && this.generation && this.loading) return;
    const current = ++this.generation;
    this.loading = true;
    const result = await taskAPI.readiness().catch(() => null);
    // A connection change can request a newer snapshot while a read is pending.
    if (current !== this.generation) return;
    this.readiness = result;
    this.loading = false;
  }
}
