<script lang="ts">
  import type { MonitorOptions } from '@/api/task-center/configuration.types';
  let { options = $bindable(), busy = false }: { options: MonitorOptions; busy?: boolean } =
    $props();
</script>

<fieldset class="grid gap-x-4 text-sm sm:col-span-2 sm:grid-cols-2" disabled={busy}>
  <legend class="font-medium">检测方式</legend>
  <label class="flex min-h-11 items-center gap-2">
    <input type="checkbox" bind:checked={options.force_dual} />强制双节点检测
  </label>
  <label class="flex min-h-11 items-center gap-2">
    <input type="checkbox" bind:checked={options.exclude_sample} />不计入检测次数
  </label>
  <p class="text-xs text-fg-muted sm:col-span-2">
    {options.force_dual
      ? '同时使用 Cloudflare 和 EdgeOne 检测。'
      : '按访问范围选节点，范围待判定或站点不可用时双节点复查。'}
    {options.exclude_sample
      ? '只记录本次结果，不更新健康和访问范围。'
      : '计入健康统计，完整双节点结果也用于判定访问范围。'}
  </p>
</fieldset>
