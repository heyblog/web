<script lang="ts">
  import { onMount } from 'svelte';

  import { rememberTaskPosition } from '@/application/task-center/position.browser';
  import { RunsController } from '@/application/task-center/runs.controller.svelte';

  import PageFeedback from './PageFeedback.svelte';
  import RunDetails from './RunDetails.svelte';
  import RunList from './RunList.svelte';
  import { primaryClass } from './styles';
  let { id, system }: { id?: string; system: boolean } = $props();
  let controller = $state.raw<RunsController | null>(null);
  onMount(() => {
    const page = new RunsController(id, location.search);
    controller = page;
    const position = rememberTaskPosition();
    void page.refresh();
    $effect(() => {
      if (page.loaded) void position.restore(id ? undefined : page.runPage.page);
    });
    const stop = page.mount(3000, () => page.shouldPoll);
    return () => {
      stop();
      page.details.dispose();
      position.dispose();
    };
  });
</script>

<div class="grid min-w-0 gap-6">
  {#if controller}
    <PageFeedback page={controller}>
      {#if id}<a
          class="text-sm font-medium text-tint-fg hover:underline"
          href={'/tasks/runs?' + controller.back + '#run-' + id}
        >
          ← 返回运行记录
        </a>
      {:else}<a class={primaryClass} href="/tasks/runs/new">新建手动任务</a>{/if}
    </PageFeedback>
    {#if controller.loaded && controller.details.selected}
      <RunDetails run={controller.details.selected} {system} {controller} />
    {:else if controller.loaded && !id}
      <RunList {controller} />
    {:else if id && controller.error}<p class="text-sm break-all text-fg-muted">
        运行 ID {id}
      </p>{/if}
  {:else}<p role="status" class="text-sm text-fg-muted">正在加载…</p>{/if}
</div>
