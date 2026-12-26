<script lang="ts">
  import { IconPlus, IconRefresh } from '@tabler/icons-svelte';
  import { onMount } from 'svelte';

  import type {
    RequestConfig,
    RequestConfigInput,
    Schedule,
    ScheduleInput,
  } from '@/api/task-center/configuration.types';
  import { protectFormDraft } from '@/application/navigation/form-navigation.browser';
  import { copyRequestConfig, newSchedule } from '@/application/task-center/model';
  import { SigningController } from '@/application/task-center/signing.controller.svelte';
  import { TasksController } from '@/application/task-center/tasks.controller.svelte';

  import ConfigList from './ConfigList.svelte';
  import RequestConfigForm from './RequestConfigForm.svelte';
  import RunDetails from './RunDetails.svelte';
  import RunList from './RunList.svelte';
  import ScheduleForm from './ScheduleForm.svelte';
  import ScheduleList from './ScheduleList.svelte';
  import SigningManager from './SigningManager.svelte';
  import { buttonClass, primaryClass } from './styles';
  import TaskOverview from './TaskOverview.svelte';
  let { system = false }: { system?: boolean } = $props();
  const controller = new TasksController();
  const tabs = [
    { id: 'overview', label: '概览' },
    { id: 'schedules', label: '调度计划' },
    { id: 'configs', label: '请求配置' },
    { id: 'signing', label: '请求签名' },
    { id: 'runs', label: '运行记录' },
    { id: 'workers', label: 'Worker' },
    { id: 'stats', label: '运行统计' },
  ] as const;

  let editor = $state<{ id?: string; value: ScheduleInput; manual: boolean } | null>(null);
  let configEditor = $state<{ id?: string; value: RequestConfigInput } | null>(null);
  const signing = new SigningController();
  let signingDirty = $state(false);
  function protectedConfig(id?: string) {
    if (!id) return false;
    return (
      controller.configs.some((c) => c.id === id && c.verification_default) ||
      controller.schedules.some((s) => s.builtin && s.configuration.request_config_id === id)
    );
  }
  function discard() {
    return !(editor || configEditor || signingDirty) || window.confirm('放弃尚未保存的修改？');
  }
  function edit(schedule?: Schedule, copy = false, manual = false) {
    if (!discard()) return;
    configEditor = null;
    editor = {
      ...(schedule && !copy ? { id: schedule.id } : {}),
      value: schedule
        ? {
            ...schedule,
            ...(copy
              ? { name: `${schedule.name} 副本`, revision: 0, enabled: false, archived: false }
              : {}),
          }
        : newSchedule(),
      manual,
    };
  }
  function editConfig(config?: RequestConfig, copy = false) {
    if (!discard()) return;
    editor = null;
    configEditor = {
      ...(config && !copy ? { id: config.id } : {}),
      value: config
        ? copy
          ? copyRequestConfig(config)
          : config
        : {
            name: '',
            purpose: 'monitor',
            revision: 0,
            enabled: false,
            archived: false,
            parameters: newSchedule().configuration,
          },
    };
  }
  onMount(() => {
    const id = new URLSearchParams(window.location.search).get('run');
    if (id && /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/iu.test(id)) {
      controller.view = 'runs';
      void controller.refresh().then(() => controller.selectID(id));
    } else if (system && new URLSearchParams(window.location.search).get('view') === 'signing') {
      controller.view = 'signing';
    } else void controller.refresh();
    const stopPolling = controller.startPolling();
    const stopGuard = protectFormDraft(() => ({
      dirty: editor !== null || configEditor !== null || signingDirty,
      busy: controller.busy || signing.busy,
    }));
    return () => {
      stopPolling();
      stopGuard();
    };
  });
</script>

<div class="grid min-w-0 gap-6">
  <div class="flex flex-wrap items-center justify-between gap-3">
    <nav class="flex flex-wrap gap-2" aria-label="任务中心视图">
      {#each tabs.filter((item) => system || item.id !== 'signing') as item (item.id)}<button
          class={`${buttonClass} ${controller.view === item.id ? 'bg-subtle text-fg' : 'text-fg-muted'}`}
          aria-pressed={controller.view === item.id}
          disabled={controller.busy || signing.busy}
          onclick={() => {
            if (controller.view !== item.id && discard()) {
              editor = null;
              configEditor = null;
              signingDirty = false;
              controller.view = item.id;
              const url = new URL(window.location.href);
              url.searchParams.delete('run');
              if (item.id === 'signing') url.searchParams.set('view', 'signing');
              else url.searchParams.delete('view');
              window.history.replaceState(window.history.state, '', url);
              if (item.id !== 'signing') void controller.refresh();
            }
          }}
        >
          {item.label}
        </button>{/each}
    </nav>
    {#if controller.view !== 'signing'}<button
        class={buttonClass}
        title="刷新"
        aria-label="刷新任务中心"
        disabled={controller.busy}
        onclick={() => controller.refresh()}
      >
        <IconRefresh size={16} />
      </button>{/if}
  </div>
  {#if controller.view === 'signing'}
    {#if system}<SigningManager controller={signing} bind:dirty={signingDirty} />{/if}
  {:else}
    {#if controller.error}<p
        class="rounded-md bg-danger-bg p-4 text-sm text-danger-fg"
        role="alert"
      >
        {controller.error}
      </p>{/if}
    {#if controller.notice}<p class="text-sm wrap-anywhere text-success-fg" role="status">
        {controller.notice}
      </p>{/if}
    {#if controller.refreshError}<p class="text-sm text-warning-fg" role="alert">
        数据暂未更新，请刷新确认最新状态。
      </p>{/if}
    {#if controller.busy}<p class="text-sm text-fg-muted" role="status">正在处理…</p>{/if}
    {#if controller.view === 'schedules' || controller.view === 'runs'}
      {#if editor}
        {#key editor}<ScheduleForm
            initial={editor.value}
            configs={controller.configs}
            busy={controller.busy}
            manual={editor.manual}
            oncancel={() => {
              if (discard()) editor = null;
            }}
            onsave={async (value) => {
              if (!editor) return;
              const accepted = editor.manual
                ? await controller.create({ kind: value.kind, configuration: value.configuration })
                : await controller.save(value, editor.id);
              if (accepted) editor = null;
            }}
          />{/key}
      {:else}
        <button
          class={`${primaryClass} w-fit`}
          disabled={controller.busy}
          onclick={() => edit(undefined, false, controller.view === 'runs')}
        >
          <IconPlus size={16} />{controller.view === 'runs' ? '新建手动任务' : '新建调度'}
        </button>
      {/if}
    {/if}
    {#if controller.view === 'schedules'}
      <ScheduleList {controller} onedit={edit} />
    {:else if controller.view === 'configs'}
      {#if configEditor}
        {#key configEditor}<RequestConfigForm
            initial={configEditor.value}
            busy={controller.busy}
            protectedConfig={protectedConfig(configEditor.id)}
            oncancel={() => {
              if (discard()) configEditor = null;
            }}
            onsave={async (value) => {
              if (await controller.saveConfig(value, configEditor?.id)) configEditor = null;
            }}
          />{/key}
      {:else}<button
          class={`${primaryClass} w-fit`}
          disabled={controller.busy}
          onclick={() => editConfig()}
        >
          <IconPlus size={16} />新建请求配置
        </button>{/if}
      <ConfigList {controller} onedit={editConfig} />
    {:else if controller.view === 'runs'}
      <RunList {controller} />
    {:else}<TaskOverview {controller} {system} view={controller.view} />{/if}
    {#if controller.details.selected}<RunDetails
        run={controller.details.selected}
        {controller}
        {system}
        onclose={() => {
          controller.details.selected = null;
        }}
        oncopy={() => {
          const run = controller.details.selected;
          if (!run?.snapshot || run.kind === 'verification') return;
          const value = { ...newSchedule(), kind: run.kind, configuration: run.snapshot };
          if (!discard()) return;
          controller.details.selected = null;
          configEditor = null;
          editor = { value, manual: true };
          controller.view = 'runs';
        }}
      />{/if}
  {/if}
</div>
