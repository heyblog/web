<script lang="ts">
  import type { parsePath } from '@/api/task-center/tasks.types';
  import {
    date,
    nodeLabel,
    outcomeLabels,
    platformNames,
    reason,
    visibleRedirects,
  } from '@/application/task-center/model';
  let { path }: { path: ReturnType<typeof parsePath> } = $props();
  import Diagnostics from './Diagnostics.svelte';
  const redirects = $derived(visibleRedirects(path));
</script>

<div class="grid gap-2 border-l border-line pl-3 text-sm">
  <Diagnostics info={path.diagnostics} />
  <p>
    {platformNames[path.platform]} · {outcomeLabels[path.outcome]}
  </p>
  <p class="text-xs text-fg-muted">
    目标 HTTP {path.http_status || '—'} · 平台 HTTP {path.platform_status || '—'} · {path.duration_ms}
    毫秒 · {path.requests} 次请求
  </p>
  <p class="text-xs text-fg-muted">
    {date(path.observed_at)}{#if nodeLabel(path.node)}
      · {nodeLabel(path.node)}{/if}
  </p>
  {#if path.user_agent}<p class="text-xs break-all text-fg-muted">
      User-Agent（签名已隐藏）：{path.user_agent}
    </p>{/if}
  {#if path.error_kind}<p class="text-warning-fg">{reason(path.error_kind)}</p>{/if}
  {#if redirects.length}<details>
      <summary class="cursor-pointer">重定向（{redirects.length}）</summary>
      <ol class="mt-2 grid gap-1 break-all">
        {#each redirects as address, i (i)}<li>{address}</li>{/each}
      </ol>
    </details>{/if}
</div>
