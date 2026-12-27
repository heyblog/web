<script lang="ts">
  import { onMount } from 'svelte';

  import { TaskEnvironment } from '@/application/task-center/environment.svelte';
  import { executionModes } from '@/application/task-center/model';

  import { badgeClass } from './styles';

  let { environment }: { environment?: TaskEnvironment } = $props();
  const source = $derived(environment ?? new TaskEnvironment());
  const mode = $derived(source.readiness?.mode);

  onMount(() => {
    if (!environment) void source.refresh();
  });
</script>

<div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-fg-muted" role="status">
  {#if mode}
    <span class={badgeClass(mode === 'live' ? 'warning' : mode === 'mock' ? 'info' : 'neutral')}>
      {executionModes[mode].label}
    </span>
    <span>{executionModes[mode].description}</span>
  {:else if source.loading}
    正在读取执行环境…
  {:else}
    <span class={badgeClass('warning')}>环境未知</span>
    <button
      type="button"
      class="min-h-11 font-medium text-tint-fg underline underline-offset-4 sm:min-h-10"
      onclick={() => source.refresh()}
    >
      重新读取执行环境
    </button>
  {/if}
</div>
