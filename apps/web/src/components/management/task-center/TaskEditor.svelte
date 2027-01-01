<script lang="ts">
  import { IconPlus, IconRefresh } from '@tabler/icons-svelte';
  import { onMount } from 'svelte';

  import { protectFormDraft } from '@/application/navigation/form-navigation.browser';
  import { rememberTaskPosition } from '@/application/task-center/position.browser';
  import {
    type EditorRoute,
    TaskEditorController,
  } from '@/application/task-center/task-editor.svelte';

  import ConfigList from './ConfigList.svelte';
  import ExecutionMode from './ExecutionMode.svelte';
  import Pagination from './Pagination.svelte';
  import RequestConfigForm from './RequestConfigForm.svelte';
  import ScheduleForm from './ScheduleForm.svelte';
  import ScheduleList from './ScheduleList.svelte';
  import { buttonClass, panelClass, primaryClass } from './styles';

  let { section, id, edit }: EditorRoute = $props();
  const controller = $derived(new TaskEditorController({ section, id, edit }));
  const config = $derived(section === 'configs');
  const manual = $derived(section === 'runs');
  const list = $derived(config ? controller.configPage : controller.schedulePage);
  const cancelHref = $derived(
    edit && id ? controller.href('/' + encodeURIComponent(id)) : controller.backHref,
  );
  const label = $derived(config ? '请求配置' : '调度计划');
  let dirty = $state(false);

  function markDirty() {
    dirty = true;
  }

  onMount(() => {
    const position = rememberTaskPosition();
    controller.readQuery(new URLSearchParams(location.search), position.hash);
    void controller.refresh();
    $effect(() => {
      if (controller.loaded) void position.restore(id ? undefined : list.page);
    });
    const resumeList = (event: PageTransitionEvent) => {
      if (!event.persisted || controller.editing) return;
      controller.destination = '';
      void controller.refresh();
    };
    window.addEventListener('pageshow', resumeList);
    const stopPolling = controller.startPolling();
    const stopGuard = protectFormDraft(() => ({
      dirty: dirty && !controller.destination,
      busy: controller.busy && controller.loaded && !controller.destination,
    }));
    return () => {
      window.removeEventListener('pageshow', resumeList);
      position.dispose();
      stopGuard();
      stopPolling();
    };
  });

  $effect(() => {
    const href = controller.destination;
    if (!href) return;
    if (controller.editing) window.location.replace(href);
    else window.location.assign(href);
  });
</script>

<div class={panelClass}>
  {#if !config}<ExecutionMode environment={controller.environment} />{/if}
  {#if !controller.editing}
    <div class="flex flex-wrap items-center justify-between gap-3">
      {#if id}
        <a href={controller.backHref} class={buttonClass}>返回{label}</a>
      {:else}
        <label class="flex min-h-11 items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={controller.archived}
            disabled={controller.busy}
            onchange={(event) =>
              window.location.assign(controller.href('', 1, event.currentTarget.checked))}
          />
          显示已归档{config ? '配置' : '调度'}
        </label>
      {/if}
      <div class="flex gap-2">
        <button
          class={buttonClass}
          disabled={controller.busy}
          onclick={() => controller.refresh()}
          aria-label={'刷新' + label}
          title="刷新"
        >
          <IconRefresh size={16} />
        </button>
        {#if !id}<a href={controller.href('/new')} class={primaryClass}>
            <IconPlus size={16} />新建{config ? '请求配置' : '调度'}
          </a>{/if}
      </div>
    </div>
  {/if}
  {#if controller.notice}<p role="status" class="text-sm wrap-anywhere text-success-fg">
      {controller.notice}
    </p>{/if}
  {#if controller.refreshError}<p role="alert" class="text-sm text-warning-fg">
      数据暂未更新，请刷新确认最新状态。
    </p>{/if}
  {#if controller.error}<p role="alert" class="text-sm text-danger-fg">{controller.error}</p>{/if}
  {#if !controller.loaded}
    {#if controller.error}
      {#if controller.editing}<button class={buttonClass} onclick={() => controller.refresh()}>
          重新加载
        </button>{/if}
    {:else}<p role="status" class="text-sm text-fg-muted">正在加载…</p>{/if}
  {:else if controller.editing}
    {#if controller.configDraft}
      <RequestConfigForm
        initial={controller.configDraft}
        busy={controller.busy}
        protectedConfig={!!controller.config && controller.protectedConfig(controller.config)}
        {cancelHref}
        ondirty={markDirty}
        onsave={async (value) => {
          await controller.saveConfig(value, edit ? id : undefined);
        }}
      />
    {:else if controller.scheduleDraft}
      {#if controller.copyingRun}
        <p class="text-sm text-warning-fg">
          仅复制任务配置。创建时会重新计算目标范围，可能包含原任务未执行的博客。
        </p>
      {/if}
      <ScheduleForm
        initial={controller.scheduleDraft}
        siteNames={controller.siteNames}
        configs={controller.configs}
        busy={controller.busy}
        {manual}
        {cancelHref}
        ondirty={markDirty}
        onsave={async (value) => {
          if (manual)
            await controller.create({
              kind: value.kind,
              configuration: value.configuration,
              request_config_revision: controller.configs.find(
                (c) => c.id === value.configuration.request_config_id,
              )?.revision,
            });
          else await controller.save(value, edit ? id : undefined);
        }}
      />
    {:else}
      <p role="alert" class="text-sm text-warning-fg">
        {manual ? '此运行没有可复制的参数。' : '找不到可编辑的' + label + '。'}
      </p>
      <a class={buttonClass} href={controller.backHref}>返回{manual ? '运行记录' : label}</a>
    {/if}
  {:else}
    {#if !list.items.length}
      <p class="py-6 text-sm text-fg-muted">
        {id
          ? '找不到此' + label + '。'
          : (config ? controller.configs : controller.schedules).length
            ? '没有符合筛选条件的' + label + '。'
            : '暂无' + label + '。'}
      </p>
    {/if}
    {#if config}<ConfigList {controller} />{:else}<ScheduleList {controller} />{/if}
    {#if !id && list.items.length}<Pagination
        page={list.page}
        total={list.total}
        busy={controller.busy}
        onchange={(p) => window.location.assign(controller.href('', p))}
      />{/if}
  {/if}
</div>
