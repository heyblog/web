<script lang="ts">
  import { onMount } from 'svelte';

  import type { Overview } from '@/api/task-center/observability.types';
  import { taskAPI } from '@/api/task-center/task-center.browser';
  import { edgeNodes } from '@/application/task-center/edge-health';
  import { TaskEnvironment } from '@/application/task-center/environment.svelte';
  import { date, kindLabels, reason, state as stateLabel } from '@/application/task-center/model';
  import { blockers, metrics } from '@/application/task-center/overview';
  import { TaskPage } from '@/application/task-center/page.svelte';

  import ExecutionMode from './ExecutionMode.svelte';
  import PageFeedback from './PageFeedback.svelte';
  import { buttonClass, panelClass, primaryClass } from './styles';
  let { system }: { system: boolean } = $props();
  let overview = $state.raw<Overview | null>(null);
  const environment = new TaskEnvironment();
  const readiness = $derived(environment.readiness);
  const page = new TaskPage(async () => {
    void environment.refresh();
    overview = await taskAPI.overview().catch(() => null);
  });
  const issues = $derived(blockers(readiness, system));
  const nodes = $derived(edgeNodes(readiness));
  const signing = $derived(
    nodes.some((node) => !node.item)
      ? '未知'
      : nodes.every((node) => node.item?.signing_ready)
        ? '可用'
        : '受阻',
  );
  onMount(() => {
    void page.refresh();
    return page.mount(15000);
  });
</script>

<div class="grid min-w-0 gap-6">
  <PageFeedback {page}>
    <a class={primaryClass} href="/tasks/runs/new">新建手动任务</a>
    <a class={buttonClass} href="/tasks/schedules/new">新建调度</a>
    <a class={buttonClass} href="/tasks/probes">发起试请求</a>
  </PageFeedback>
  {#if page.loaded}
    {#if issues.length}
      <section class="grid gap-2 rounded-md bg-warning-bg p-4 text-sm text-warning-fg">
        <h2 class="font-semibold">执行受阻</h2>
        {#each issues as issue (issue.label)}
          <a href={issue.href} class="w-fit underline underline-offset-4">{issue.label} →</a>
        {/each}
      </section>
    {/if}
    {#if overview}
      <div class="grid grid-cols-2 gap-4 sm:grid-cols-4">
        {#each metrics(overview.states) as metric (metric.state)}
          <a
            href={'/tasks/runs?state=' + metric.state}
            class="grid gap-2 rounded-md border border-line bg-surface p-4 shadow-2xs hover:border-line-strong sm:p-6"
          >
            <span class="text-sm text-fg-muted">{metric.label}</span>
            <strong
              class="text-2xl font-semibold tabular-nums"
              class:text-danger-fg={metric.state === 'exceptional' && metric.count > 0}
            >
              {metric.count}
            </strong>
          </a>
        {/each}
      </div>
      <section class={panelClass}>
        <h2 class="text-lg font-semibold">近期失败记录</h2>
        <div class="divide-y divide-line">
          {#each overview.recent as run (run.id)}
            <a
              class="grid items-center gap-2 py-3 text-sm hover:bg-subtle sm:grid-cols-[1fr_2fr_auto_auto] sm:gap-4"
              href={'/tasks/runs/' + run.id}
            >
              <strong class="font-medium">{kindLabels[run.kind]}</strong>
              <span class="text-danger-fg">{reason(run.reason) || stateLabel(run.state)}</span>
              <time class="text-fg-muted" datetime={run.created_at}>{date(run.created_at)}</time>
              <span class="text-tint-fg">查看详情 →</span>
            </a>
          {:else}<p class="text-sm text-fg-muted">近期没有失败记录。</p>{/each}
        </div>
      </section>
    {:else}<p role="alert" class="text-sm text-warning-fg">无法读取运行概况，请刷新重试。</p>{/if}
    <section class={panelClass}>
      <h2 class="text-lg font-semibold">执行环境</h2>
      <ExecutionMode {environment} />
      <div class="grid gap-4 text-sm xs:grid-cols-2 sm:grid-cols-5">
        <a href="/tasks/workers" class="grid gap-2 hover:underline">
          <span class="text-fg-muted">Worker 在线</span>
          <strong>
            {overview
              ? overview.workers.filter((w) => w.online).length + ' / ' + overview.workers.length
              : (readiness?.workers ?? '未知')}
          </strong>
        </a>
        <a href="/tasks/workers" class="grid gap-2 hover:underline">
          <span class="text-fg-muted">可执行双路任务</span>
          <strong>{readiness ? readiness.dual_workers + ' 个 Worker' : '未知'}</strong>
        </a>
        {#each nodes as node (node.platform)}
          <a href={node.href} class="grid gap-2 hover:underline">
            <span class="text-fg-muted">{node.name}</span><span
              class={`inline-flex min-h-5 w-fit items-center rounded-full px-2 text-xs font-medium ${node.badgeClass}`}
            >
              {node.label}
            </span>
          </a>
        {/each}
        <div class="grid gap-2">
          <span class="text-fg-muted">请求签名</span>
          {#if system}<a href="/tasks/signing" class="font-medium hover:underline">
              {signing} →
            </a>{:else}<strong>{signing}</strong>{/if}
        </div>
      </div>
    </section>
  {/if}
</div>
