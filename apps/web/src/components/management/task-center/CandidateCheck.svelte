<script lang="ts">
  import { onMount } from 'svelte';

  import { taskAPI } from '@/api/task-center/task-center.browser';
  import { reason, state as stateLabel } from '@/application/task-center/model';

  import PathSummary from './PathSummary.svelte';
  import { buttonClass } from './styles';
  let { auditId }: { auditId: string } = $props();
  let data = $state.raw<Awaited<ReturnType<typeof taskAPI.candidate>> | null>(null);
  let failed = $state(false);
  let loading = $state(false);
  async function refresh() {
    if (loading) return;
    loading = true;
    failed = false;
    try {
      data = await taskAPI.candidate(auditId);
    } catch {
      failed = true;
    } finally {
      loading = false;
    }
  }
  onMount(() => {
    void refresh();
  });
</script>

{#if failed || (data && data.state !== 'none')}
  <section class="mb-6 grid gap-4 rounded-md border border-line bg-surface p-6">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h2 class="text-lg font-semibold">提交地址检测</h2>
      <button class={buttonClass} disabled={loading} aria-busy={loading} onclick={refresh}>
        刷新检测结果
      </button>
    </div>
    {#if failed}<p role="alert" class="text-sm text-warning-fg">
        暂时无法获取检测结果，请稍后刷新。
      </p>
    {:else if data}
      <p class="text-sm text-fg-muted" role="status">
        {stateLabel(data.state)} · 仅供审核，不计入正式采样
      </p>
      {#if data.run_id}<a
          class="w-fit text-sm text-tint-fg underline"
          href={'/tasks/runs/' + data.run_id}
        >
          查看运行详情
        </a>{/if}
      {#if data.reason}<p class="text-sm text-warning-fg">{reason(data.reason)}</p>{/if}
      {#each data.paths as path (path.platform)}<PathSummary {path} />{/each}
    {/if}
  </section>
{/if}
