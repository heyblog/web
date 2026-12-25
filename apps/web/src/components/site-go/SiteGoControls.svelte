<script lang="ts">
  import { IconArrowRight, IconRefresh } from '@tabler/icons-svelte';
  import { onMount } from 'svelte';

  import {
    siteOutboundAttributes,
    siteOutboundPath,
  } from '@/application/site-outbound/site-outbound.shared';

  let { rerollHref, shortId }: { rerollHref: string; shortId: string } = $props();
  let remaining = $state(10);
  let paused = $state(false);
  let ready = $state(false);
  let stopped = $state(false);
  let failed = $state(false);
  let timer: number | undefined;
  function stopCountdown(event?: MouseEvent): void {
    if (event && event.button !== 0 && event.button !== 1) return;
    if (timer !== undefined) window.clearInterval(timer);
    timer = undefined;
    stopped = true;
  }
  onMount(() => {
    ready = true;
    timer = window.setInterval(() => {
      if (paused || document.hidden) return;
      if (remaining <= 1) {
        stopCountdown();
        try {
          window.location.assign(siteOutboundPath(shortId));
        } catch {
          failed = true;
        }
        return;
      }
      remaining -= 1;
    }, 1_000);
    return () => window.clearInterval(timer);
  });
</script>

<svelte:window onpagehide={() => stopCountdown()} />
<div class="mt-6 border-t border-line pt-5">
  {#if failed}
    <p class="text-sm text-danger-fg" role="alert">未能自动跳转，请点击“立即前往”或重新随机。</p>
  {:else}
    <p class="text-sm text-fg-muted">
      {ready
        ? stopped
          ? '已停止自动跳转'
          : paused
            ? '已暂停自动跳转'
            : `${remaining} 秒后自动前往`
        : '点击下方链接前往博客'}
    </p>
  {/if}
  <div class="mt-4 flex flex-wrap items-center gap-2">
    <a
      class="inline-flex min-h-11 items-center gap-1.5 rounded-md bg-primary px-4 text-sm font-semibold text-primary-fg transition-colors duration-(--motion-fast) hover:bg-primary-hover sm:min-h-10"
      {...siteOutboundAttributes({ shortId })}
      onclick={stopCountdown}
      onauxclick={stopCountdown}
      oncontextmenu={() => (paused = true)}
    >
      立即前往 <IconArrowRight aria-hidden="true" size={16} stroke={1.8} />
    </a>
    <a
      class="inline-flex min-h-11 items-center gap-1.5 rounded-md px-4 text-sm font-medium text-fg-muted transition-colors duration-(--motion-fast) hover:bg-subtle hover:text-fg sm:min-h-10"
      href={rerollHref}
      onclick={stopCountdown}
      onauxclick={stopCountdown}
      data-astro-prefetch="false"
    >
      <IconRefresh aria-hidden="true" size={16} stroke={1.8} />重新随机
    </a>
    {#if ready && !stopped}
      <button
        class="inline-flex min-h-11 items-center rounded-md px-4 text-sm font-medium text-fg-muted transition-colors duration-(--motion-fast) hover:bg-subtle hover:text-fg sm:min-h-10"
        type="button"
        onclick={() => (paused = !paused)}
      >
        {paused ? '继续倒计时' : '暂停倒计时'}
      </button>
    {/if}
  </div>
  <p class="sr-only" aria-live="polite">{paused ? '自动跳转已暂停' : ''}</p>
</div>
