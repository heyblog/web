<script lang="ts">
  import { IconActivityHeartbeat } from '@tabler/icons-svelte';
  import { onDestroy } from 'svelte';

  import {
    type CheckOutcome,
    requestSiteChecks,
    type SiteCheck,
  } from '@/api/sites/site-checks.browser';

  let { shortId, active }: { shortId: string; active: boolean } = $props();
  const controller = new AbortController();
  let request = $state.raw<Promise<readonly SiteCheck[]>>();

  function load() {
    request = requestSiteChecks(shortId, controller.signal);
  }

  $effect(() => {
    if (active && !request) load();
  });
  onDestroy(() => controller.abort());

  const labels = { OK: '可访问', FAIL: '访问失败', UNKNOWN: '无法判定', SKIPPED: '未检测' };
  const outcomeClasses = {
    OK: 'bg-success-bg text-success-fg',
    FAIL: 'bg-danger-bg text-danger-fg',
    UNKNOWN: 'bg-warning-bg text-warning-fg',
    SKIPPED: 'bg-subtle text-fg-muted',
  };
  const formatter = new Intl.DateTimeFormat('sv-SE', {
    dateStyle: 'short',
    timeStyle: 'medium',
    timeZone: 'Asia/Shanghai',
  });
</script>

{#snippet result(outcome: CheckOutcome)}
  <span
    class={[
      'inline-flex items-center gap-1.5 rounded-full px-2 py-1 text-xs font-medium whitespace-nowrap',
      outcomeClasses[outcome],
    ]}
  >
    <span class="size-1.5 rounded-full bg-current" aria-hidden="true"></span>
    {labels[outcome]}
  </span>
{/snippet}

{#if request}
  {#await request}
    <p role="status" class="text-center text-sm text-fg-muted">正在加载检测记录…</p>
  {:then rounds}
    {#if rounds.length}
      <table class="w-full text-left text-sm">
        <caption class="sr-only">最近 {rounds.length} 轮检测记录</caption>
        <thead class="border-b border-line text-xs text-fg-muted">
          <tr>
            <th scope="col" class="h-12 min-w-30 px-4 font-medium">
              检测时间<span class="inline-block">（北京时间）</span>
            </th>
            <th scope="col" class="h-12 px-4 font-medium">EdgeOne</th>
            <th scope="col" class="h-12 px-4 font-medium">Cloudflare</th>
          </tr>
        </thead>
        <tbody>
          {#each rounds as round (round)}
            <tr class="h-12 even:bg-subtle/50 hover:bg-subtle">
              <td class="px-4 tabular-nums">
                <time datetime={round.roundAt}>{formatter.format(new Date(round.roundAt))}</time>
              </td>
              <td class="px-4">{@render result(round.edgeOne)}</td>
              <td class="px-4">{@render result(round.cloudflare)}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    {:else}
      <p role="status" class="flex flex-col items-center gap-3 text-sm text-fg-muted">
        <IconActivityHeartbeat size={22} aria-hidden="true" />
        暂无检测记录
      </p>
    {/if}
  {:catch}
    <div class="text-center text-sm">
      <p role="alert" class="text-danger-fg">检测记录加载失败</p>
      <button
        type="button"
        class="min-h-11 rounded-sm px-4 text-tint-fg sm:min-h-10"
        onclick={load}
      >
        重新加载
      </button>
    </div>
  {/await}
{/if}
