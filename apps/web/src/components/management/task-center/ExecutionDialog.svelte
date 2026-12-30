<script lang="ts">
  import { IconX } from '@tabler/icons-svelte';
  import { tick } from 'svelte';

  import { TaskEnvironment } from '@/application/task-center/environment.svelte';
  import {
    type ExecutionDraft,
    executionDraft,
    type ExecutionSource,
    selectionLabels,
  } from '@/application/task-center/execution';
  import { kindLabels, message, scopeLabel } from '@/application/task-center/model';
  import { retrySummary } from '@/application/task-center/retry';

  import ExecutionMode from './ExecutionMode.svelte';
  import MonitorOptions from './MonitorOptions.svelte';
  import { buttonClass, fieldClass, inputClass, primaryClass } from './styles';

  let {
    environment,
    changed,
  }: {
    environment?: TaskEnvironment;
    changed?: (source: ExecutionSource) => boolean;
  } = $props();

  const id = $props.id();
  const mode = $derived(environment ?? new TaskEnvironment());
  const titles = { retry: '重试运行', schedule: '立即运行', site: '立即检测' };
  let dialog: HTMLDialogElement;
  let source = $state.raw<ExecutionSource>();
  let draft = $state<ExecutionDraft>();
  let busy = $state(false);
  let error = $state('');
  let confirm: ((draft: ExecutionDraft) => Promise<string>) | undefined;
  const stale = $derived(source && changed?.(source));

  export async function open(
    value: ExecutionSource,
    submit: (draft: ExecutionDraft) => Promise<string>,
  ) {
    if (busy || dialog.open) return;
    source = value;
    draft = executionDraft(value);
    confirm = submit;
    error = '';
    void mode.refresh();
    await tick();
    if (dialog?.isConnected) dialog.showModal();
  }
  function cancel() {
    if (!busy) dialog.close();
  }
  async function reset() {
    await Promise.allSettled(dialog.getAnimations().map((animation) => animation.finished));
    if (dialog?.open) return;
    source = undefined;
    draft = undefined;
    confirm = undefined;
  }
  async function submit(event: SubmitEvent) {
    event.preventDefault();
    if (!dialog.open || busy || stale || !draft || !confirm) return;
    busy = true;
    error = '';
    try {
      error = await confirm(draft);
      if (!error) dialog?.close();
    } catch (cause) {
      error = message(cause);
    } finally {
      busy = false;
    }
  }
</script>

<dialog
  bind:this={dialog}
  class="fixed inset-0 m-auto max-h-[calc(100dvh-2rem)] w-[min(calc(100%-2rem),30rem)] overflow-y-auto rounded-md border border-line bg-surface p-0 text-fg shadow-md backdrop:bg-overlay"
  aria-modal="true"
  aria-labelledby={id + '-title'}
  aria-describedby={id + '-note'}
  onclose={reset}
  oncancel={(event) => {
    event.preventDefault();
    cancel();
  }}
  onclick={(event) => {
    if (event.target === dialog) cancel();
  }}
>
  {#if source && draft}
    {@const kind =
      source.type === 'retry'
        ? source.run.kind
        : source.type === 'schedule'
          ? source.schedule.kind
          : 'monitor'}
    {@const parameters =
      source.type === 'retry'
        ? source.run.snapshot
        : source.type === 'schedule'
          ? source.config.parameters
          : source.configs.find((config) => config.id === draft?.configId)?.parameters}
    <form class="grid min-w-0 gap-4 p-6 text-sm" onsubmit={submit} aria-busy={busy}>
      <header class="flex items-center justify-between gap-3">
        <h2 id={id + '-title'} class="text-xl font-semibold">{titles[source.type]}</h2>
        <button
          class="inline-flex size-11 items-center justify-center rounded-md text-fg-muted hover:bg-subtle sm:size-10"
          type="button"
          aria-label="关闭"
          disabled={busy}
          onclick={cancel}
        >
          <IconX size={18} />
        </button>
      </header>
      <dl class="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-4 gap-y-2 wrap-anywhere">
        {#if source.type === 'retry'}
          <dt class="text-fg-muted">来源任务</dt>
          <dd>{kindLabels[kind]} · {source.run.id.slice(0, 8)}</dd>
        {:else if source.type === 'schedule'}
          <dt class="text-fg-muted">来源计划</dt>
          <dd>{source.schedule.name}</dd>
          <dt class="text-fg-muted">任务类型</dt>
          <dd>{kindLabels[kind]}</dd>
          <dt class="text-fg-muted">目标范围</dt>
          <dd>
            {scopeLabel({ ...source.schedule.configuration, include_hidden: draft.includeHidden })}
            {#if kind === 'rss'}
              · {source.schedule.configuration.feed_mode === 'all'
                ? '全部启用订阅源'
                : '默认订阅源'}{/if}
          </dd>
          <dt class="text-fg-muted">请求配置</dt>
          <dd>{source.config.name}</dd>
        {:else}
          <dt class="text-fg-muted">检测站点</dt>
          <dd>{source.site.name} · {source.site.address}</dd>
        {/if}
        <dt class="text-fg-muted">执行环境</dt>
        <dd><ExecutionMode environment={mode} /></dd>
      </dl>
      {#if source.type === 'retry'}
        <fieldset disabled={busy}>
          <legend class="font-medium">运行范围</legend>
          {#each draft.choices as choice (choice.selection)}
            <label class="flex min-h-11 items-center gap-2 sm:min-h-10">
              <input
                type="radio"
                name="selection"
                value={choice.selection}
                bind:group={draft.selection}
              />
              {selectionLabels[choice.selection]}
              <span class="ml-auto text-fg-muted tabular-nums">{choice.count} 个</span>
            </label>
          {/each}
        </fieldset>
      {/if}
      <fieldset class="min-w-0" disabled={busy}>
        <legend class="font-medium">本次执行参数</legend>
        {#if source.type === 'site'}
          <label class={`${fieldClass} my-3`}>
            请求配置
            <select class={inputClass} required bind:value={draft.configId}>
              {#each source.configs as config (config.id)}<option value={config.id}>
                  {config.name}
                </option>{/each}
            </select>
          </label>
        {:else}
          <label class="flex min-h-11 items-center gap-2 sm:min-h-10">
            <input type="checkbox" bind:checked={draft.includeHidden} />包含隐藏博客
          </label>
        {/if}
        {#if parameters}
          <p class="my-2 text-fg-muted" aria-live="polite">{retrySummary(parameters)}</p>
        {/if}
        {#if kind === 'monitor'}
          <MonitorOptions bind:options={draft.options} {busy} />
        {/if}
      </fieldset>
      <p class="text-fg-muted" id={id + '-note'}>
        {source.type === 'schedule'
          ? '本次运行不会修改调度配置，也不会影响下次定时执行。'
          : source.type === 'retry'
            ? '将创建独立任务，不会修改原任务。'
            : '将为该站点创建独立检测任务。'}
      </p>
      {#if stale || error}
        <p role="alert" class="text-danger-fg">
          {stale ? '配置已更新，请关闭弹窗后重新确认。' : error}
        </p>
      {/if}
      <footer class="flex flex-wrap justify-end gap-3">
        <button class={buttonClass} type="button" disabled={busy} onclick={cancel}>取消</button>
        <button class={primaryClass} disabled={busy || stale}>
          {busy ? '正在创建…' : '创建并运行'}
        </button>
      </footer>
    </form>
  {/if}
</dialog>

<style>
  @media (prefers-reduced-motion: no-preference) {
    dialog,
    dialog::backdrop {
      opacity: 0;
      transition:
        opacity var(--motion-fast) var(--ease-out),
        scale var(--motion-fast) var(--ease-out),
        overlay var(--motion-fast) allow-discrete,
        display var(--motion-fast) allow-discrete;
    }

    dialog {
      scale: 0.96;
    }

    dialog[open],
    dialog[open]::backdrop {
      opacity: 1;
      scale: 1;
      transition-duration: var(--motion-base);
    }

    @starting-style {
      dialog[open],
      dialog[open]::backdrop {
        opacity: 0;
      }

      dialog[open] {
        scale: 0.96;
      }
    }
  }
</style>
