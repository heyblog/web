<script lang="ts">
  import { IconCopy, IconEdit, IconPlayerPlay } from '@tabler/icons-svelte';

  import {
    applyRequestConfig,
    configurationRows,
    date,
    kindLabels,
    reason,
  } from '@/application/task-center/model';
  import type { TaskEditorController } from '@/application/task-center/task-editor.svelte';

  import MonitorOptions from './MonitorOptions.svelte';
  import { badgeClass, buttonClass } from './styles';

  let { controller }: { controller: TaskEditorController } = $props();
  const detail = $derived(!!controller.route.id);
  let running = $state('');
  let options = $state({ force_dual: false, exclude_sample: false });
  let includeHidden = $state(false);
</script>

<div class="grid min-w-0 divide-y divide-line">
  {#each controller.schedulePage.items as schedule (schedule.id)}
    {@const config = controller.configs.find(
      (c) => c.id === schedule.configuration.request_config_id,
    )}
    {@const available = config?.enabled && !config.archived && config.purpose === schedule.kind}
    {@const path = '/' + encodeURIComponent(schedule.id)}
    {@const paused = !schedule.enabled && !schedule.archived && schedule.blocked_count >= 3}
    <article
      id={detail ? undefined : 'schedules-' + schedule.id}
      class="grid min-w-0 gap-3 py-4 first:pt-0 last:pb-0"
    >
      <div class="flex min-w-0 flex-wrap items-center justify-between gap-3">
        <div class="grid min-w-0 gap-1">
          <div class="flex flex-wrap items-center gap-2">
            <h2 class="font-semibold wrap-anywhere">
              {#if detail}{schedule.name}{:else}<a
                  class="inline-flex min-h-11 items-center text-tint-fg underline-offset-4 hover:underline sm:min-h-10"
                  href={controller.href(path)}
                >
                  {schedule.name}
                </a>{/if}
            </h2>
            <span class={badgeClass(paused ? 'warning' : schedule.enabled ? 'success' : 'neutral')}>
              {schedule.archived
                ? '已归档'
                : schedule.enabled
                  ? '已启用'
                  : paused
                    ? '已自动暂停'
                    : '已停用'}
            </span>
            {#if schedule.builtin}<span class={badgeClass('info')}>系统内置</span>{/if}
          </div>
          <p class="text-sm wrap-anywhere text-fg-muted">
            {kindLabels[schedule.kind]} · {schedule.builtin
              ? '新地址提交时供审核，正式生效后计入采样'
              : schedule.configuration.mode === 'cron'
                ? schedule.configuration.cron + ' · ' + schedule.configuration.timezone
                : '每 ' + schedule.configuration.interval_seconds + ' 秒'}
          </p>
          {#if !schedule.builtin && schedule.enabled}<p class="text-sm text-fg-muted">
              下次执行 {date(schedule.next_at)}
            </p>{/if}
          {#if !available}<p class="text-sm text-warning-fg">请求配置不可用</p>{/if}
          {#if schedule.blocked_count}
            <p class="text-sm text-warning-fg">
              连续受阻 {schedule.blocked_count} / 3 次 · {reason(schedule.blocked_reason)} · {date(
                schedule.blocked_at,
              )}
            </p>
            {#if paused}<p class="text-sm text-fg-muted">请补齐执行条件后手动恢复。</p>{/if}
          {/if}
        </div>
        <div class="flex flex-wrap gap-2">
          {#if !schedule.builtin}
            <a class={buttonClass} href={controller.href(path + '/edit')}>
              <IconEdit size={16} />编辑
            </a>
          {/if}
          {#if !schedule.archived}
            <button
              class={buttonClass}
              disabled={controller.busy || (!schedule.enabled && !available)}
              onclick={() =>
                controller.save({ ...schedule, enabled: !schedule.enabled }, schedule.id)}
            >
              {schedule.enabled ? '暂停' : paused || schedule.builtin ? '恢复' : '启用'}
            </button>
            {#if !schedule.builtin}
              <button
                class={buttonClass}
                disabled={controller.busy || !available}
                aria-expanded={running === schedule.id}
                onclick={() => {
                  running = running === schedule.id ? '' : schedule.id;
                  includeHidden = schedule.configuration.include_hidden;
                  options = {
                    force_dual: schedule.configuration.force_dual,
                    exclude_sample: schedule.configuration.exclude_sample,
                  };
                }}
              >
                <IconPlayerPlay size={16} />立即运行
              </button>
            {/if}
          {/if}
        </div>
      </div>
      {#if running === schedule.id}
        <div class="grid gap-3 rounded-md bg-subtle p-4 text-sm">
          <label class="flex min-h-11 items-center gap-2">
            <input
              type="checkbox"
              bind:checked={includeHidden}
              disabled={controller.busy}
            />本次包含隐藏博客（不含已下架）
          </label>
          {#if schedule.kind === 'monitor'}<MonitorOptions
              bind:options
              busy={controller.busy}
            />{/if}
          <div class="flex flex-wrap justify-end gap-2">
            <button
              class={buttonClass}
              disabled={controller.busy}
              onclick={() => {
                running = '';
              }}
            >
              取消
            </button>
            <button
              class={buttonClass}
              disabled={controller.busy || !available || schedule.archived}
              onclick={async () => {
                if (
                  await controller.run(
                    schedule,
                    includeHidden,
                    schedule.kind === 'monitor' ? options : undefined,
                  )
                )
                  running = '';
              }}
            >
              确认运行
            </button>
          </div>
        </div>
      {/if}
      {#if detail}
        <div class="flex flex-wrap items-center gap-2 border-t border-line pt-4 text-sm">
          <span class="text-fg-muted">请求配置</span>
          {#if config}<a
              class="inline-flex min-h-11 items-center wrap-anywhere text-tint-fg underline-offset-4 hover:underline sm:min-h-10"
              href={'/tasks/configs/' + encodeURIComponent(config.id)}
            >
              {config.name}
            </a>{:else}—{/if}
        </div>
        {#if !schedule.builtin}
          {@const current =
            config && available
              ? applyRequestConfig(schedule.configuration, config)
              : schedule.configuration}
          <dl class="grid gap-4 text-sm sm:grid-cols-2">
            {#each configurationRows(current, schedule.kind) as [label, value] (label)}
              <div class="grid min-w-0 content-start gap-1">
                <dt class="text-fg-muted">{label}</dt>
                <dd class="wrap-anywhere whitespace-pre-wrap">{value}</dd>
              </div>
            {/each}
          </dl>
        {/if}
        <div class="mt-3 flex flex-wrap gap-2 border-t border-line pt-4">
          <a class={buttonClass} href={'/tasks/runs?schedule=' + encodeURIComponent(schedule.id)}>
            运行记录
          </a>
          {#if !schedule.builtin}
            <a class={buttonClass} href={controller.duplicate(schedule.id)}>
              <IconCopy size={16} />复制调度
            </a>
            <button
              class={buttonClass}
              disabled={controller.busy}
              onclick={() =>
                controller.save(
                  { ...schedule, enabled: false, archived: !schedule.archived },
                  schedule.id,
                )}
            >
              {schedule.archived ? '取消归档' : '归档'}
            </button>
          {/if}
        </div>
      {/if}
    </article>
  {/each}
</div>
