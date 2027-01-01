<script lang="ts">
  import { IconDownload } from '@tabler/icons-svelte';
  import { onDestroy, onMount, untrack } from 'svelte';

  import type { BackupSourceAdmin } from '../../../api/database-backup/database-backup.types.ts';
  import type { CurrentBackupUpload } from '../../../api/database-backup/database-backup.uploads.ts';
  import { createBackupController } from '../../../application/database-backup/database-backup.controller.svelte.ts';
  import { buttonClass, dangerClass, inputClass } from '../api-keys/api-keys.styles.ts';

  import BackupInspection from './BackupInspection.svelte';
  import BackupProgress from './BackupProgress.svelte';
  import BackupUpload from './BackupUpload.svelte';

  let {
    currentUsername,
    initialError = null,
    initialUploads = null,
  }: {
    currentUsername: string;
    initialError?: string | null;
    initialUploads?: CurrentBackupUpload | null;
  } = $props();
  const controller = untrack(() => createBackupController(undefined, initialUploads));
  let hydrated = $state(false);
  let dialog = $state<HTMLDialogElement>();
  let cancelButton = $state<HTMLButtonElement>();
  let overwriteText = $state('');
  let sourceAdmin = $state<BackupSourceAdmin | null>(null);
  let confirmation = $state<'restore' | 'cancel' | 'initialize'>('restore');
  const actions = {
    restore: { title: '覆盖当前数据库？', submit: '确认覆盖并恢复' },
    cancel: { title: '取消恢复？', submit: '确认取消恢复' },
    initialize: { title: '初始化任务系统？', submit: '确认初始化' },
  } as const;
  const loadingLabels = {
    restore: '正在提交恢复任务…',
    cancel: '正在请求取消恢复…',
    initialize: '正在初始化任务系统…',
  } as const;
  onMount(() => {
    hydrated = true;
    void controller.refresh();
    const preventLeaving = (event: BeforeUnloadEvent) => {
      if (controller.busy !== 'restore' && controller.busy !== 'initialize') return;
      event.preventDefault();
      event.returnValue = '';
    };
    window.addEventListener('beforeunload', preventLeaving);
    return () => window.removeEventListener('beforeunload', preventLeaving);
  });
  onDestroy(() => {
    controller.dispose();
    dialog?.close();
  });
  function openConfirmation(action: typeof confirmation, admin: BackupSourceAdmin | null = null) {
    confirmation = action;
    sourceAdmin = admin;
    overwriteText = '';
    dialog?.showModal();
    cancelButton?.focus();
  }
  async function submitConfirmation() {
    if (confirmation === 'restore' && (!sourceAdmin || overwriteText !== '确认覆盖')) return;
    dialog?.close();
    if (confirmation === 'cancel') await controller.cancel();
    else if (confirmation === 'initialize') await controller.initializeTasks();
    else if (sourceAdmin) await controller.restore(sourceAdmin.id, overwriteText);
  }
</script>

<div class="grid max-w-4xl gap-8">
  {#if initialError}<p class="rounded-md bg-danger-bg p-4 text-sm text-danger-fg" role="alert">
      {initialError}
    </p>{/if}
  <section class="grid gap-4 border-b border-line pb-8" aria-labelledby="backup-export-heading">
    <div>
      <h2 id="backup-export-heading" class="text-xl font-semibold">导出数据</h2>
      <p class="mt-2 text-sm/relaxed text-fg-muted">下载业务数据、历史记录和所有系统管理员账号。</p>
    </div>
    <form method="POST" action="/api/web/management/database-backup/export" data-astro-reload>
      <button type="submit" class={buttonClass} disabled={controller.blocked}>
        <IconDownload size={18} aria-hidden="true" />导出 JSON
      </button>
    </form>
    <p class="text-xs/relaxed text-fg-muted">文件包含个人信息和登录验证资料，请加密保存。</p>
  </section>
  <section
    class="min-w-0"
    aria-labelledby="backup-import-heading"
    aria-busy={controller.busy !== null}
  >
    <h2 id="backup-import-heading" class="text-xl font-semibold">导入数据</h2>
    <p class="mt-2 text-sm/relaxed text-fg-muted">
      上传备份后可核对数据和选择管理员。确认覆盖后才会更改数据库。
    </p>
    <BackupUpload
      upload={controller.upload}
      canDiscard={hydrated &&
        !controller.active &&
        !controller.busy &&
        !controller.checking &&
        !controller.acceptanceUnknown &&
        !controller.upload.busy}
      disabled={!hydrated || controller.blocked}
      start={() => {
        void controller.startUpload();
      }}
    />
    {#if controller.checking}<p class="mt-4 text-sm text-fg-muted" role="status">
        正在查询文件和恢复任务…
      </p>{/if}
    {#if controller.job}<BackupProgress job={controller.job} />{/if}
    {#if controller.job?.status === 'running'}
      <button
        type="button"
        class="{buttonClass} mt-4"
        disabled={controller.busy !== null || controller.job.progress.stage === 'committing'}
        onclick={() => openConfirmation('cancel')}
      >
        取消恢复
      </button>
    {/if}
    {#if controller.acceptanceUnknown}<button
        type="button"
        class="{buttonClass} mt-4"
        disabled={controller.checking}
        onclick={() => void controller.refresh()}
      >
        查询任务状态
      </button>{/if}
    {#if controller.busy}<p class="mt-4 text-sm text-fg-muted" role="status">
        {loadingLabels[controller.busy]}
      </p>{/if}
    {#if controller.error}<p
        class="mt-4 rounded-md bg-danger-bg p-4 text-sm text-danger-fg"
        role="alert"
      >
        {controller.error}
      </p>{/if}
    {#if controller.restoration}
      <div
        class="mt-5 grid gap-3 rounded-md bg-success-bg p-4 text-sm text-success-fg"
        role="status"
      >
        <p class="font-medium">恢复完成。请重新配对 Edge 并检查 Worker 注册状态。</p>
        <p class="break-all">
          当前账号已接替备份管理员{#if sourceAdmin?.id === controller.restoration.admin_mapping.source_id && sourceAdmin.username}
            @{sourceAdmin.username}{/if}。
          <span class="text-xs text-fg-muted">
            原账号 ID {controller.restoration.admin_mapping.source_id}
          </span>
        </p>
        <a
          href="/dashboard"
          class="inline-flex min-h-11 w-fit items-center font-medium underline underline-offset-4"
        >
          返回工作台
        </a>
      </div>
      {#if controller.initialized}
        <p class="mt-4 text-sm" role="status">
          任务系统已初始化。请重新配置签名和任务，再启用调度。
        </p>
      {:else if controller.canInitialize}
        <div class="mt-6 grid gap-3">
          <h3 class="font-semibold">初始化任务系统（可选）</h3>
          <p class="text-sm/relaxed text-fg-muted">
            如需保留已恢复的任务历史和签名记录，请跳过此操作。
          </p>
          <button
            type="button"
            class="{dangerClass} w-fit"
            disabled={controller.blocked}
            onclick={() => openConfirmation('initialize')}
          >
            初始化任务系统
          </button>
        </div>
      {/if}
    {:else if controller.upload.inspection && !controller.active}
      {#key controller.upload.inspection}
        <BackupInspection
          {currentUsername}
          inspection={controller.upload.inspection}
          disabled={controller.blocked}
          confirm={(admin) => openConfirmation('restore', admin)}
        />
      {/key}
    {/if}
  </section>
</div>

<dialog
  bind:this={dialog}
  class="m-auto max-h-[calc(100dvh-2rem)] w-[min(calc(100%-2rem),30rem)] overflow-y-auto rounded-md border border-line bg-surface p-6 text-fg shadow-md backdrop:bg-overlay"
  aria-modal="true"
  closedby="any"
  aria-labelledby="restore-dialog-title"
  aria-describedby="restore-dialog-description"
>
  <h2 id="restore-dialog-title" class="text-xl font-semibold">
    {actions[confirmation].title}
  </h2>
  <p id="restore-dialog-description" class="mt-3 text-sm/relaxed wrap-break-word text-fg-muted">
    {#if confirmation === 'restore'}
      覆盖后，原有业务数据将被替换。当前账号将接替
      <strong class="break-all text-fg">
        {sourceAdmin?.username || '所选备份管理员'}
      </strong>，本库所有系统管理员及其登录资料将保留。
    {:else if confirmation === 'initialize'}
      这会清空任务历史、执行目标、请求记录、统计、幂等记录、签名密钥和签名事件，并重置 Worker 注册。
      系统将重建 3 个默认请求配置和 3
      个默认任务计划，停用任务并暂停签名。站点、用户、文章和订阅数据不受影响。
    {:else}
      取消后将回滚本次恢复。请等待回滚完成。
    {/if}
  </p>
  {#if confirmation === 'restore'}
    <label class="mt-5 grid gap-1.5 text-sm font-medium">
      输入“确认覆盖”以继续
      <input type="text" autocomplete="off" class={inputClass} bind:value={overwriteText} />
    </label>
  {/if}
  <div class="mt-6 flex flex-wrap justify-end gap-3">
    <button
      type="button"
      class={buttonClass}
      bind:this={cancelButton}
      onclick={() => dialog?.close()}
    >
      {confirmation === 'cancel' ? '继续恢复' : '取消'}
    </button>
    <button
      type="button"
      class={dangerClass}
      disabled={controller.busy !== null ||
        (confirmation === 'restore' && overwriteText !== '确认覆盖')}
      onclick={() => void submitConfirmation()}
    >
      {actions[confirmation].submit}
    </button>
  </div>
</dialog>
