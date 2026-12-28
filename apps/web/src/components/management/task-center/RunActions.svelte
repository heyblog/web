<script lang="ts">
  import {
    IconArchive,
    IconPlayerPause,
    IconPlayerPlay,
    IconPlayerStop,
    IconRepeat,
    IconRestore,
    IconTrash,
  } from '@tabler/icons-svelte';

  import type { ExecutionOptions } from '@/api/task-center/configuration.types';
  import type { Control, RetrySelection, Run } from '@/api/task-center/tasks.types';
  import { canCopyRun, executionOptions, retryChoices } from '@/application/task-center/execution';
  import { actionLabels } from '@/application/task-center/model';

  import ExecutionDialog from './ExecutionDialog.svelte';
  import { buttonClass, inputClass } from './styles';
  let {
    run,
    busy,
    system,
    oncontrol,
    onretry,
    oncleanup,
    danger = false,
  }: {
    run: Run;
    busy: boolean;
    system: boolean;
    oncontrol: (action: Control) => void;
    onretry: (selection: RetrySelection, options: ExecutionOptions) => Promise<string>;
    oncleanup: (confirmation: string) => void;
    danger?: boolean;
  } = $props();
  let dialog = $state<ExecutionDialog>();
  const choices = $derived(retryChoices(run));
  function retry() {
    void dialog?.open({ type: 'retry', run }, (draft) =>
      draft.selection
        ? onretry(draft.selection, executionOptions(run.kind, draft))
        : Promise.resolve('请选择运行范围。'),
    );
  }
  let confirmation = $state('');
  let cleaning = $state(false);
  const icons = {
    pause: IconPlayerPause,
    resume: IconPlayerPlay,

    archive: IconArchive,
    unarchive: IconRestore,
  };
  const actions = ['pause', 'resume', 'archive', 'unarchive'] as const;
  function control(action: Control) {
    if (
      action === 'cancel' &&
      !window.confirm('取消本次运行？已提交的结果会保留，已发出的请求可能仍会完成。')
    )
      return;
    oncontrol(action);
  }
</script>

<div class="grid gap-4">
  {#if !danger}
    <div class="flex flex-wrap gap-2">
      {#if choices.length}
        <button class={buttonClass} disabled={busy} aria-haspopup="dialog" onclick={retry}>
          <IconRepeat size={16} />重试运行
        </button>
        <ExecutionDialog bind:this={dialog} />
      {/if}
      {#if canCopyRun(run)}
        <a class={buttonClass} href={'/tasks/runs/new?copy=' + run.id}>复制为新任务</a>
      {/if}
      {#each actions.filter((a) => run.allowed_actions.includes(a)) as action (action)}
        {@const Icon = icons[action]}
        <button class={buttonClass} disabled={busy} onclick={() => control(action)}>
          <Icon size={16} />{actionLabels[action]}
        </button>
      {/each}
    </div>
  {:else}
    <div class="flex flex-wrap gap-2 text-danger-fg">
      {#if run.allowed_actions.includes('cancel')}<button
          class={buttonClass}
          disabled={busy}
          onclick={() => control('cancel')}
        >
          <IconPlayerStop size={16} />取消运行
        </button>{/if}
      {#if system && !run.cleaned_at && run.allowed_actions.includes('cleanup')}
        <button
          class={buttonClass}
          disabled={busy}
          onclick={() => {
            cleaning = !cleaning;
          }}
        >
          <IconTrash size={16} />清理详情
        </button>
      {/if}
    </div>
    {#if cleaning && !run.cleaned_at}
      <form
        class="grid gap-3 bg-subtle p-4"
        onsubmit={(event) => {
          event.preventDefault();
          oncleanup(confirmation);
        }}
      >
        <p class="text-sm">清理后无法查看详细结果。检测样本、RSS 内容和累计统计会保留。</p>
        <label class="grid gap-2 text-sm">
          输入运行 ID 确认<input
            class={`${inputClass} font-mono text-xs`}
            required
            bind:value={confirmation}
            autocomplete="off"
          />
        </label>
        <div class="flex gap-2">
          <button class={buttonClass} disabled={busy || confirmation !== run.id}>确认清理</button>
          <button
            type="button"
            class={buttonClass}
            onclick={() => {
              cleaning = false;
            }}
          >
            返回
          </button>
        </div>
      </form>
    {/if}
  {/if}
</div>
