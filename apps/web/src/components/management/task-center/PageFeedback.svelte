<script lang="ts">
  import { IconRefresh } from '@tabler/icons-svelte';
  import type { Snippet } from 'svelte';

  import type { TaskPage } from '@/application/task-center/page.svelte';

  import { buttonClass } from './styles';
  let { page, children }: { page: TaskPage; children?: Snippet } = $props();
</script>

<div class="flex flex-wrap items-center justify-between gap-3">
  <div class="flex flex-wrap items-center gap-2">{@render children?.()}</div>
  <button
    class={buttonClass}
    disabled={page.busy}
    aria-busy={page.busy}
    onclick={() => page.refresh()}
  >
    <IconRefresh size={16} />刷新
  </button>
</div>
{#if page.notice}<p class="text-sm wrap-anywhere text-success-fg" role="status">
    {page.notice}
  </p>{/if}
{#if page.error}<p role="alert" class="rounded-md bg-danger-bg p-4 text-sm text-danger-fg">
    {page.error}
  </p>{/if}
{#if page.refreshError}<p class="text-sm text-warning-fg" role="alert">
    数据暂未更新，请刷新确认最新状态。
  </p>{/if}
{#if !page.loaded && !page.error && !page.refreshError}<p
    class="text-sm text-fg-muted"
    role="status"
  >
    正在加载…
  </p>{/if}
