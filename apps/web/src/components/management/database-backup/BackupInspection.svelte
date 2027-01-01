<script lang="ts">
  import type {
    BackupDataset,
    BackupInspection,
    BackupSourceAdmin,
  } from '../../../api/database-backup/database-backup.types.ts';
  import {
    backupDatasetLabels,
    backupIssueMessage,
  } from '../../../application/database-backup/database-backup.messages.ts';
  import { dangerClass } from '../api-keys/api-keys.styles.ts';

  let {
    currentUsername,
    inspection,
    disabled,
    confirm,
  }: {
    currentUsername: string;
    inspection: BackupInspection;
    disabled: boolean;
    confirm: (admin: BackupSourceAdmin) => void;
  } = $props();
  let selection = $state('');
  const selected = $derived(
    inspection.source_admins.find((admin) => admin.id === selection && !admin.issues.length),
  );
  function total(datasets: readonly BackupDataset[]) {
    return datasets.reduce((sum, dataset) => sum + dataset.count, 0);
  }
  const summary = $derived([
    {
      label: '数据记录',
      source: total(inspection.datasets),
      target: total(inspection.target_datasets),
    },
    {
      label: '图节点',
      source: inspection.graph.vertices,
      target: inspection.target_graph.vertices,
    },
    { label: '图关系', source: inspection.graph.edges, target: inspection.target_graph.edges },
  ]);
  // Migrated tables keep their original names. New split tables have no separate legacy count.
  const sourceCounts = $derived(
    new Map<string, number>(inspection.datasets.map(({ name, count }) => [name, count])),
  );
</script>

<section
  class="mt-6 grid min-w-0 gap-5 border-t border-line pt-6"
  aria-labelledby="backup-check-heading"
>
  <div class="flex flex-wrap items-center justify-between gap-3">
    <h3 id="backup-check-heading" class="text-base font-semibold">覆盖前检查</h3>
    <span
      class="rounded-full px-3 py-1 text-xs font-medium {inspection.can_restore
        ? 'bg-success-bg text-success-fg'
        : 'bg-danger-bg text-danger-fg'}"
    >
      {inspection.can_restore ? '可以恢复' : '无法恢复'}
    </span>
  </div>
  <p class="text-sm text-fg-muted">
    备份导出于 <time datetime={inspection.generated_at}>
      {new Date(inspection.generated_at).toLocaleString('zh-CN')}
    </time>
  </p>
  <div class="overflow-x-auto">
    <table class="w-full text-sm whitespace-nowrap">
      <caption class="sr-only">备份文件与当前数据库的记录数量</caption>
      <thead class="text-xs font-medium text-fg-muted">
        <tr>
          <th scope="col" class="px-4 py-3 text-left">概览</th>
          <th scope="col" class="px-4 py-3 text-right">备份文件</th>
          <th scope="col" class="px-4 py-3 text-right">当前数据库</th>
        </tr>
      </thead>
      <tbody>
        {#each summary as row (row.label)}
          <tr class="h-12 border-t border-line">
            <th scope="row" class="px-4 text-left font-normal">{row.label}</th>
            <td class="px-4 text-right font-mono">{row.source.toLocaleString('zh-CN')}</td>
            <td class="px-4 text-right font-mono">{row.target.toLocaleString('zh-CN')}</td>
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
  <details class="min-w-0 rounded-md border border-line">
    <summary class="min-h-11 cursor-pointer px-4 py-3 text-sm font-medium">数据明细</summary>
    {#if inspection.schema_version < 15}
      <p class="px-4 pb-3 text-xs text-fg-muted">“—”表示旧版备份未单独列出该项。</p>
    {/if}
    <div class="max-h-80 overflow-auto border-t border-line">
      <table class="w-full text-sm whitespace-nowrap">
        <caption class="sr-only">备份文件与当前数据库各项记录数量</caption>
        <thead class="sticky top-0 bg-surface text-xs font-medium text-fg-muted">
          <tr>
            <th scope="col" class="px-4 py-3 text-left">数据</th>
            <th scope="col" class="px-4 py-3 text-right">备份文件</th>
            <th scope="col" class="px-4 py-3 text-right">当前数据库</th>
          </tr>
        </thead>
        <tbody>
          {#each inspection.target_datasets as dataset (dataset.name)}
            {@const count =
              sourceCounts.get(dataset.name) ??
              sourceCounts.get(dataset.name.replace(/^[^.]+\./u, 'directory.'))}
            <tr class="h-12 border-t border-line">
              <th scope="row" class="px-4 text-left font-normal">
                {backupDatasetLabels[dataset.name]}
              </th>
              <td class="px-4 text-right font-mono">{count?.toLocaleString('zh-CN') ?? '—'}</td>
              <td class="px-4 text-right font-mono">{dataset.count.toLocaleString('zh-CN')}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  </details>

  <div class="grid gap-2 rounded-md bg-warning-bg p-4 text-sm/relaxed text-warning-fg">
    <p>
      当前业务数据将被覆盖。保留本库全部 {inspection.target_admins} 位系统管理员及其登录资料、数据库迁移记录和异地备份验证状态。
    </p>
    <p>从备份恢复的账号需要重新登录。旧邮箱验证码和密码重置链接将失效，如需使用，请重新申请。</p>
    <p>保留备份中的文章、订阅内容和监测样本，站点健康状态与访问范围将重新检测。</p>
    <p>认领附件只恢复记录。请核对对象存储等外部服务配置，并另行恢复缺失的文件。</p>
    {#if inspection.discards_tasks}
      <p>旧版任务配置、执行历史和签名记录不会导入。</p>
    {:else}
      <p>保留任务执行历史、签名审计记录和已撤销的密钥。未完成的任务将取消，所有签名密钥将撤销。</p>
    {/if}
    <p>
      请重新生成 Edge 密钥并配对，配置签名后再启用任务。在线 Worker 会自动重新注册，手动暂停的
      Worker 将保持暂停。
    </p>
  </div>
  {#if inspection.issues.length > 0}
    <ul class="grid gap-2 text-sm text-danger-fg" role="alert">
      {#each inspection.issues as issue, index (`${issue.code}-${index}`)}
        <li>{backupIssueMessage(issue)}</li>
      {/each}
    </ul>
  {/if}

  <fieldset class="min-w-0 text-sm" disabled={disabled || !inspection.can_restore}>
    <legend class="font-medium">选择由当前账号接替的备份管理员</legend>
    <p class="mt-2 text-sm/relaxed text-fg-muted">
      所选管理员的历史操作和关联将转到当前账号。其余管理员随备份恢复，ID 相同的账号保留本库资料。
    </p>
    <p class="mt-2 break-all text-fg-muted">
      当前账号 @{currentUsername} · ID
      <span class="font-mono text-xs">{inspection.retained_system_admin_id}</span>
    </p>
    {#each inspection.source_admins as admin (admin.id)}
      <label class="mt-2 flex min-h-11 items-center gap-3 sm:min-h-10">
        <input
          type="radio"
          class="size-4 shrink-0 accent-primary disabled:cursor-not-allowed"
          name="source-admin"
          value={admin.id}
          disabled={admin.issues.length > 0}
          bind:group={selection}
        />
        <span class="grid gap-1 break-all">
          <span class="font-medium">{admin.username || '原系统管理员'}</span>
          <span class="font-mono text-xs text-fg-muted">{admin.id}</span>
          {#if admin.issues.length > 0}
            <span class="text-sm text-danger-fg">
              无法选择。{admin.issues.map(backupIssueMessage).join('')}
            </span>
          {/if}
        </span>
      </label>
    {/each}
  </fieldset>
  <button
    type="button"
    class="{dangerClass} w-fit"
    disabled={!selected || !inspection.can_restore || disabled}
    onclick={() => selected && confirm(selected)}
  >
    覆盖恢复
  </button>
</section>
