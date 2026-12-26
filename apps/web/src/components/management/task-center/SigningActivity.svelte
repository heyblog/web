<script lang="ts">
  import type { SigningStatus } from '@/api/task-center/signing.types';
  import { date, platformNames, purposeLabels } from '@/application/task-center/model';

  import { panelClass } from './styles';
  let { status }: { status: SigningStatus } = $props();
</script>

<section class="grid min-w-0 gap-4">
  <h2 class="text-xl font-semibold">最近 24 小时签发情况</h2>
  <div class="overflow-x-auto">
    <table class="w-full text-left text-sm whitespace-nowrap">
      <thead>
        <tr>
          {#each ['用途', '平台', '签发成功', '签发失败', '最近签发'] as label (label)}
            <th class="border-b border-line p-3 font-medium text-fg-muted">{label}</th>
          {/each}
        </tr>
      </thead>
      <tbody>
        {#each status.stats as row (row.purpose + row.platform)}
          <tr class="border-b border-line">
            <th class="p-3 font-medium">{purposeLabels[row.purpose]}</th>
            <td class="p-3">{platformNames[row.platform]}</td>
            <td class="p-3 tabular-nums">{row.issued}</td>
            <td class="p-3 tabular-nums" class:text-warning-fg={row.failed > 0}>{row.failed}</td>
            <td class="p-3">{date(row.last_issued_at)}</td>
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
  <details class={panelClass}>
    <summary class="min-h-11 cursor-pointer py-3 font-medium">自动生成的 User-Agent 预览</summary>
    <p class="text-sm text-fg-muted">
      每次请求会在 User-Agent 和 X-HeyBlog-Proof 请求头中携带同一份签名。下方以 &lt;signature&gt;
      代替实际签名。
    </p>
    {#each status.previews as row (row.purpose + row.platform)}
      <div class="mt-4 grid gap-2 text-sm">
        <p>{purposeLabels[row.purpose]} · {platformNames[row.platform]}</p>
        <code class="rounded-md bg-subtle p-3 text-xs wrap-anywhere">{row.user_agent}</code>
      </div>
    {/each}
  </details>
</section>
