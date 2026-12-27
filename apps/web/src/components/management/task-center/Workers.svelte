<script lang="ts">
  import { onMount } from 'svelte';

  import type { Worker } from '@/api/task-center/observability.types';
  import { createTaskMutations, taskAPI } from '@/api/task-center/task-center.browser';
  import { date, platformNames } from '@/application/task-center/model';
  import { TaskPage } from '@/application/task-center/page.svelte';

  import PageFeedback from './PageFeedback.svelte';
  import { badgeClass, buttonClass, panelClass } from './styles';
  let { id, system }: { id?: string; system: boolean } = $props();
  let workers = $state.raw<Worker[]>([]);
  const rows = $derived(workers.filter((worker) => !id || worker.instance_id === id));
  const mutations = createTaskMutations();
  const page = new TaskPage(async () => {
    workers = await taskAPI.workers();
  });
  function toggle(worker: Worker) {
    void page
      .perform(async () => {
        await mutations.worker(worker.instance_id, worker.draining ? 'resume' : 'drain');
        workers = workers.map((item) =>
          item.instance_id === worker.instance_id ? { ...item, draining: !item.draining } : item,
        );
        return worker.draining ? '已受理恢复领取请求。' : '已受理停止领取请求。';
      })
      .then((accepted) => {
        if (accepted) void page.refresh();
      });
  }
  onMount(() => {
    void page.refresh();
    return page.mount(15000);
  });
</script>

<div class="grid min-w-0 gap-6">
  <PageFeedback {page}>
    {#if id}<a class="text-sm text-tint-fg hover:underline" href="/tasks/workers">
        ← 返回 Worker 实例
      </a>{/if}
  </PageFeedback>
  {#if page.loaded}
    <div class="grid min-w-0 gap-4">
      {#each rows as worker (worker.instance_id)}
        <article class={id ? panelClass : 'grid min-w-0 gap-3 border-b border-line py-4 text-sm'}>
          <div class="flex flex-wrap items-center justify-between gap-3">
            <h2 class="min-w-0 font-medium break-all">
              {#if id}{worker.instance_id}{:else}<a
                  class="text-tint-fg hover:underline"
                  href={'/tasks/workers/' + worker.instance_id}
                >
                  {worker.instance_id}
                </a>{/if}
            </h2>
            <div class="flex flex-wrap items-center gap-3">
              <span
                class={badgeClass(
                  !worker.online ? 'neutral' : worker.draining ? 'warning' : 'success',
                )}
              >
                {!worker.online ? '离线' : worker.draining ? '已停止领取' : '在线'}
              </span>
              {#if system}<button
                  class={buttonClass}
                  disabled={page.busy || !worker.online}
                  onclick={() => toggle(worker)}
                >
                  {worker.draining ? '恢复领取' : '停止领取'}
                </button>{/if}
            </div>
          </div>
          <dl class="grid gap-3 text-sm xs:grid-cols-2 md:grid-cols-3">
            <div>
              <dt class="text-fg-muted">最近心跳</dt>
              <dd>{date(worker.heartbeat_at)}</dd>
            </div>
            <div>
              <dt class="text-fg-muted">活动目标</dt>
              <dd>{worker.active}</dd>
            </div>
            <div>
              <dt class="text-fg-muted">支持平台</dt>
              <dd>
                {worker.platforms
                  .map((p) => (p === 'CF' || p === 'EO' ? platformNames[p] : p))
                  .join('、') || '未报告'}
              </dd>
            </div>
            {#if id}
              <div>
                <dt class="text-fg-muted">注册时间</dt>
                <dd>{date(worker.registered_at)}</dd>
              </div>
              <div>
                <dt class="text-fg-muted">版本</dt>
                <dd class="break-all">{worker.version}</dd>
              </div>
              <div>
                <dt class="text-fg-muted">任务协议</dt>
                <dd>v{worker.protocol}</dd>
              </div>
            {/if}
          </dl>
        </article>
      {:else}<p class="text-sm text-fg-muted">
          {id ? '未找到该 Worker 实例。' : '暂无 Worker 实例。'}
        </p>{/each}
    </div>
  {/if}
</div>
