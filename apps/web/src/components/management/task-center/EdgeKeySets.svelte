<script lang="ts">
  import { onMount } from 'svelte';

  import type { KeySets } from '@/api/task-center/edge-management.types';
  import { taskAPI } from '@/api/task-center/task-center.browser';
  import { date, message, refreshLabels } from '@/application/task-center/model';

  import { buttonClass, panelClass } from './styles';

  let sets = $state.raw<KeySets>([]);
  let loading = $state(true);
  let error = $state('');

  async function refresh(live: boolean) {
    loading = true;
    error = '';
    try {
      sets = await taskAPI.keySets(live);
    } catch (reason) {
      error = message(reason);
    } finally {
      loading = false;
    }
  }
  onMount(() => {
    void refresh(false);
  });
</script>

<section class={panelClass} aria-busy={loading}>
  <div class="flex flex-wrap items-center justify-between gap-3">
    <h2 class="text-lg font-semibold">共享公钥集（JWKS）</h2>
    <button class={buttonClass} disabled={loading} onclick={() => refresh(true)}>
      检查 JWKS 可用性
    </button>
  </div>
  {#if loading}<p role="status">正在读取公钥集…</p>{/if}
  {#if error}<p class="text-danger-fg" role="alert">{error}</p>{/if}
  <div class="grid gap-6 sm:grid-cols-2" aria-live="polite">
    {#each sets as set (set.kind)}
      <article class="grid min-w-0 content-start gap-2 text-sm">
        <h3 class="font-semibold">{set.kind === 'proof' ? '站点验签 JWKS' : 'Edge JWKS'}</h3>
        <code class="break-all">{set.url}</code>
        {#if set.kind === 'edge'}
          <p>将此地址填入两个执行器的 <code>EDGE_JWKS_URL</code>。</p>
        {:else}
          <p>用于验证两个平台发出的请求签名。</p>
        {/if}
        <p class="text-fg-muted">已公开 {set.keyIDs.length} 个密钥 · {set.cache}</p>
        <code class="break-all text-fg-muted">ETag {set.etag}</code>
        {#if set.checkedAt}
          <p class={set.available ? 'text-success-fg' : 'text-danger-fg'}>
            {set.available
              ? '可用'
              : set.errorKind
                ? refreshLabels[set.errorKind]
                : '无法获取最新密钥集'} · {date(set.checkedAt)}
          </p>
        {/if}
      </article>
    {/each}
  </div>
</section>
