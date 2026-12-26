<script lang="ts">
  import type { parsePath } from '@/api/task-center/tasks.types';
  import { date, outcomeLabels, platformNames, reason } from '@/application/task-center/model';
  let { path }: { path: ReturnType<typeof parsePath> } = $props();
</script>

<div class="grid gap-2 border-l border-line pl-3 text-sm">
  <p>
    {path.platform === 'EO' ? '大陆' : '境外'} · {platformNames[path.platform]} · {outcomeLabels[
      path.outcome
    ]}
  </p>
  <p class="text-xs text-fg-muted">
    目标 HTTP {path.http_status || '—'} · 平台 HTTP {path.platform_status || '—'} · {path.duration_ms}
    毫秒 · {path.requests} 次请求
  </p>
  <p class="text-xs text-fg-muted">
    {date(path.observed_at)}{#if path.node.colo}
      · 节点 {path.node.colo}{/if}
  </p>
  {#if path.user_agent}<p class="text-xs break-all text-fg-muted">
      User-Agent（签名已隐藏）：{path.user_agent}
    </p>{/if}
  {#if path.error_kind}<p class="text-warning-fg">{reason(path.error_kind)}</p>{/if}
  {#if path.redirects.length}<details>
      <summary class="cursor-pointer">重定向（{path.redirects.length}）</summary>
      <ol class="mt-2 grid gap-1 break-all">
        {#each path.redirects as address, i (i)}<li>{address}</li>{/each}
      </ol>
    </details>{/if}
</div>
