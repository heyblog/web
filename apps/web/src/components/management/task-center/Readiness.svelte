<script lang="ts">
  import type { Readiness } from '@/api/task-center/edge.types';
  import { date, platformNames, reason } from '@/application/task-center/model';
  let { data }: { data: Readiness | null } = $props();
</script>

<section class="grid gap-4">
  <h2 class="text-lg font-semibold">Edge 执行条件</h2>
  {#if data}
    <p class="text-sm">
      可领取双路任务的 Worker：{data.dual_workers} · 双路检测需要同一 Worker 支持两个平台。受阻的运行已结束，修复后可手动重跑或等待下次调度。
    </p>
    <div class="grid gap-4 md:grid-cols-2">
      {#each data.platforms as item (item.platform)}
        <article class="grid content-start gap-2 rounded-md border border-line p-4 text-sm">
          <h3 class="font-medium">
            {platformNames[item.platform]} · {item.configured ? '已配置' : '未配置'}
          </h3>
          <p>Worker {item.workers} · 签名{item.signing_ready ? '可用' : '不可用'}</p>
          {#each item.reasons as code (code)}<p class="text-warning-fg">{reason(code)}</p>{/each}
          {#if item.retry_at}<p>预计恢复：{date(item.retry_at)}</p>{/if}
          <p class="text-fg-muted">最近成功：{date(item.last_success_at)}</p>
          <p class="text-fg-muted">最近失败：{date(item.last_failure_at)}</p>
        </article>
      {/each}
    </div>
  {:else}<p class="text-sm text-fg-muted">暂未取得平台状态。</p>{/if}
</section>
