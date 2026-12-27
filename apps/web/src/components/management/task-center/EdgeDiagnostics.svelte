<script lang="ts">
  import { onMount } from 'svelte';

  import type { EdgePlatform } from '@/api/task-center/edge-management.types';
  import { edgeNodes } from '@/application/task-center/edge-health';
  import { TaskEnvironment } from '@/application/task-center/environment.svelte';
  import { date, isSigningReason, reason, refreshLabels } from '@/application/task-center/model';

  import EdgeConnectionManager from './EdgeConnectionManager.svelte';
  import EdgeKeySets from './EdgeKeySets.svelte';
  import ExecutionMode from './ExecutionMode.svelte';
  import { buttonClass, panelClass, primaryClass } from './styles';

  let { system, platform }: { system: boolean; platform?: EdgePlatform } = $props();
  const environment = new TaskEnvironment();
  const readiness = $derived(environment.readiness);
  const loading = $derived(environment.loading);
  const nodes = $derived(
    edgeNodes(readiness).filter((node) => !platform || node.platform === platform),
  );

  const refresh = () => environment.refresh();
  onMount(() => {
    void refresh();
  });
</script>

<div class="grid min-w-0 gap-6">
  <div class="flex flex-wrap items-center gap-2">
    {#if platform}<a class={buttonClass} href="/tasks/edge">返回节点列表</a>{/if}
    <button class={buttonClass} disabled={loading} onclick={refresh}>刷新节点状态</button>
    <a
      class={primaryClass}
      href={platform ? `/tasks/probes?platform=${platform}` : '/tasks/probes'}
    >
      发起试请求
    </a>
  </div>
  <ExecutionMode {environment} />
  {#if !loading || readiness}
    <div class={platform ? 'grid gap-6' : 'grid gap-4 sm:grid-cols-2'}>
      {#each nodes as node (node.platform)}
        {@const item = node.item}
        <section class={panelClass}>
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h2 class="text-lg font-semibold">{platform ? '连接概况' : node.name}</h2>
            <span
              class={`inline-flex min-h-5 items-center rounded-full px-2 text-xs font-medium ${node.badgeClass}`}
            >
              {node.label}
            </span>
          </div>
          {#if item}
            <div class="grid gap-2 text-sm">
              <p>
                {item.paired ? '已配对' : '未启用'} · {item.workers} 个可用 Worker · 请求签名{item.signing_ready
                  ? '可用'
                  : '不可用'}
              </p>
              <p>最近检查 {date(item.verified_at)} · {refreshLabels[item.refresh_status]}</p>
              {#if node.backingOff}
                <p class="text-warning-fg">
                  退避中{#if item.retry_at}，预计 {date(item.retry_at)} 恢复{/if}
                </p>
              {:else}
                <p class="text-fg-muted">当前无退避</p>
              {/if}
              {#if platform}
                <p>最近请求成功 {date(item.last_success_at)}</p>
                <p>最近请求失败 {date(item.last_failure_at)}</p>
                <p>最近公钥刷新成功 {date(item.refreshed_at)}</p>
              {/if}
            </div>
          {:else if readiness}
            <p class="text-warning-fg">缺少此节点的状态数据。</p>
          {/if}
          {#if !platform}
            <a
              href={node.href}
              aria-label={`查看 ${node.name} 详情`}
              class={`${buttonClass} w-fit self-end`}
            >
              查看详情
            </a>
          {/if}
        </section>
        {#if platform && readiness && item}
          <section class={panelClass}>
            <h2 class="text-lg font-semibold">执行条件</h2>
            <div class="grid gap-2 text-sm">
              <p>{readiness.workers} 个 Worker 在线 · {readiness.dual_workers} 个可执行双路任务</p>
              {#if readiness.dual_workers === 0}<p class="text-warning-fg">
                  双路任务需要同一 Worker 支持两个平台。
                </p>{/if}
              {#if !item.paired && !system}
                <p class="text-warning-fg">请联系系统管理员配对并启用此节点。</p>
              {:else if item.paired && !item.workers && readiness.workers && !item.reasons.includes('no_worker')}
                <p class="text-warning-fg">请检查 Worker 是否支持 {node.name} 并允许领取任务。</p>
              {/if}
              {#each item.reasons.filter((code) => !isSigningReason(code) && !code.endsWith('_backoff') && !code.startsWith('missing_')) as code (code)}
                <p class="text-warning-fg">{reason(code)}</p>
              {/each}
              {#if !item.signing_ready}
                <p class="text-warning-fg">
                  {system
                    ? '请求签名不可用，请检查签名策略和密钥。'
                    : '请联系系统管理员检查请求签名。'}
                </p>
              {/if}
            </div>
            <div class="flex flex-wrap gap-2">
              <a class={buttonClass} href="/tasks/workers">查看 Worker</a>
              {#if system}<a class={buttonClass} href="/tasks/signing">管理请求签名</a>{/if}
            </div>
          </section>
        {/if}
      {/each}
    </div>
  {/if}
  {#if system}
    {#if platform}
      <EdgeConnectionManager {platform} onchange={() => environment.refresh(true)} />
    {:else}
      <EdgeKeySets />
    {/if}
  {/if}
</div>
