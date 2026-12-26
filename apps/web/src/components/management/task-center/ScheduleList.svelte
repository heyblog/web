<script lang="ts">
  import { IconCopy, IconEdit, IconPlayerPlay } from '@tabler/icons-svelte';

  import type { Schedule } from '@/api/task-center/configuration.types';
  import { date, kindLabels, reason, scopeLabel } from '@/application/task-center/model';
  import type { TasksController } from '@/application/task-center/tasks.controller.svelte';

  import MonitorOptions from './MonitorOptions.svelte';
  import { buttonClass } from './styles';
  let {
    controller,
    onedit,
  }: {
    controller: TasksController;
    onedit: (value: Schedule, copy?: boolean) => void;
  } = $props();
  let running = $state('');
  let options = $state({ force_dual: false, exclude_sample: false });
  let includeHidden = $state(false);
  let archived = $state(false);
</script>

<div class="grid gap-4">
  <label class="flex min-h-11 items-center gap-3 text-sm">
    <input type="checkbox" bind:checked={archived} />显示已归档调度
  </label>
  {#each controller.schedules.filter((s) => archived || !s.archived) as schedule (schedule.id)}
    {@const config = controller.configs.find(
      (c) => c.id === schedule.configuration.request_config_id,
    )}
    {@const available = config?.enabled && !config.archived && config.purpose === schedule.kind}
    <article class="grid gap-4 border-b border-line py-4">
      <div class="flex flex-wrap justify-between gap-3">
        <div class="grid min-w-0 gap-2">
          <h2 class="font-semibold break-all">{schedule.name}</h2>
          <p class="text-sm text-fg-muted">
            {kindLabels[schedule.kind]} · {schedule.archived
              ? '已归档'
              : schedule.enabled
                ? '已启用'
                : schedule.blocked_count >= 3
                  ? '已自动暂停'
                  : '已停用'} · {schedule.builtin ? '系统内置' : schedule.configuration.timezone}
          </p>
          <p class="text-sm">
            {schedule.builtin
              ? '新地址提交时供审核，正式生效后计入采样'
              : scopeLabel(schedule.configuration)} · 请求配置：{config?.name ??
              '配置不可用'}{config && !available ? '（不可用）' : ''}
          </p>
          {#if schedule.kind === 'monitor' && !schedule.builtin}
            <p class="text-sm text-fg-muted">
              {schedule.configuration.force_dual ? '强制双节点' : '按访问范围选节点'} · {schedule
                .configuration.exclude_sample
                ? '不计入检测次数'
                : '正式采样'}
            </p>
          {/if}
          {#if schedule.blocked_count}
            <p class="text-sm text-warning-fg">
              连续受阻 {schedule.blocked_count} / 3 次 · {reason(schedule.blocked_reason)} · {date(
                schedule.blocked_at,
              )}
            </p>
            {#if schedule.blocked_count >= 3}<p class="text-sm text-fg-muted">
                请补齐执行条件后手动恢复。
              </p>{/if}
          {/if}
        </div>
        <div class="flex flex-wrap items-start gap-2">
          {#if !schedule.builtin}
            <button class={buttonClass} disabled={controller.busy} onclick={() => onedit(schedule)}>
              <IconEdit size={16} />编辑
            </button>
            <button
              class={buttonClass}
              disabled={controller.busy}
              title="复制调度"
              aria-label={`复制 ${schedule.name}`}
              onclick={() => onedit(schedule, true)}
            >
              <IconCopy size={16} />
            </button>
          {/if}
          <button
            class={buttonClass}
            disabled={controller.busy || schedule.archived || (!schedule.enabled && !available)}
            onclick={() => controller.toggle(schedule)}
          >
            {schedule.enabled
              ? '暂停'
              : schedule.blocked_count >= 3 || schedule.builtin
                ? '恢复'
                : '启用'}
          </button>
          {#if !schedule.builtin}
            <button
              class={buttonClass}
              disabled={controller.busy || schedule.archived || !available}
              onclick={() => {
                running = schedule.id;
                includeHidden = schedule.configuration.include_hidden;
                options = {
                  force_dual: schedule.configuration.force_dual,
                  exclude_sample: schedule.configuration.exclude_sample,
                };
              }}
            >
              <IconPlayerPlay size={16} />立即运行
            </button>
            <button
              class={buttonClass}
              disabled={controller.busy}
              onclick={() => controller.archiveSchedule(schedule)}
            >
              {schedule.archived ? '取消归档' : '归档'}
            </button>
          {/if}
        </div>
      </div>
      {#if !schedule.builtin}<p class="text-sm text-fg-muted">
          {schedule.configuration.mode === 'cron'
            ? schedule.configuration.cron
            : `每 ${schedule.configuration.interval_seconds} 秒`} · 下次执行 {date(
            schedule.next_at,
          )}
        </p>{/if}
      {#if running === schedule.id}
        <div class="flex flex-wrap items-center gap-3 text-sm">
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
      {/if}
    </article>
  {:else}<p class="py-8 text-sm text-fg-muted">暂无调度计划。</p>{/each}
</div>
