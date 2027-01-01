<script lang="ts">
  import { IconCopy, IconEdit } from '@tabler/icons-svelte';

  import { kindLabels } from '@/application/task-center/model';
  import { retrySummary } from '@/application/task-center/retry';
  import type { TaskEditorController } from '@/application/task-center/task-editor.svelte';

  import { badgeClass, buttonClass } from './styles';

  let { controller }: { controller: TaskEditorController } = $props();
  const detail = $derived(!!controller.route.id);
  const builtin = $derived(controller.builtin);
</script>

<div class="grid min-w-0 divide-y divide-line">
  {#each controller.configPage.items as config (config.id)}
    {@const path = '/' + encodeURIComponent(config.id)}
    {@const isMonitoringDefault = builtin?.configuration.request_config_id === config.id}
    {@const protectedConfig = controller.protectedConfig(config)}
    <article
      id={detail ? undefined : 'configs-' + config.id}
      class="grid min-w-0 gap-4 py-4 first:pt-0 last:pb-0"
    >
      <div class="flex min-w-0 flex-wrap items-center justify-between gap-3">
        <div class="grid min-w-0 gap-1">
          <div class="flex flex-wrap items-center gap-2">
            <h2 class="font-semibold wrap-anywhere">
              {#if detail}{config.name}{:else}<a
                  class="inline-flex min-h-11 items-center text-tint-fg underline-offset-4 hover:underline sm:min-h-10"
                  href={controller.href(path)}
                >
                  {config.name}
                </a>{/if}
            </h2>
            <span class={badgeClass(config.enabled ? 'success' : 'neutral')}>
              {config.archived ? '已归档' : config.enabled ? '已启用' : '已停用'}
            </span>
            {#if isMonitoringDefault}<span class={badgeClass('info')}>
                站点地址自动检测默认配置
              </span>{/if}
            {#if config.verification_default}<span class={badgeClass('info')}>
                认证默认配置
              </span>{/if}
          </div>
          <p class="text-sm text-fg-muted">
            {kindLabels[config.purpose]} · 检测 {config.parameters.timeout_seconds} 秒 · 传输余量 {config
              .parameters.transport_allowance_seconds} 秒 · 间隔 {config.parameters.interval_ms} 毫秒{#if !detail}
              · {retrySummary(config.parameters, true)}{/if}
          </p>
        </div>
        <div class="flex flex-wrap gap-2">
          <a class={buttonClass} href={controller.href(path + '/edit')}>
            <IconEdit size={16} />编辑
          </a>
          <a class={buttonClass} href={controller.duplicate(config.id)}>
            <IconCopy size={16} />复制
          </a>
          {#if !config.archived}
            <button
              class={buttonClass}
              disabled={controller.busy || (protectedConfig && config.enabled)}
              onclick={() =>
                controller.saveConfig({ ...config, enabled: !config.enabled }, config.id)}
            >
              {config.enabled ? '停用' : '启用'}
            </button>
          {/if}
        </div>
      </div>
      {#if detail}
        <dl class="grid gap-4 border-t border-line pt-4 text-sm sm:grid-cols-2">
          <div class="grid gap-1">
            <dt class="text-fg-muted">自动重试</dt>
            <dd>{retrySummary(config.parameters)}</dd>
          </div>
          <div class="grid gap-1">
            <dt class="text-fg-muted">最大重定向</dt>
            <dd>{config.parameters.max_redirects} 次</dd>
          </div>
          <div class="grid min-w-0 gap-1 sm:col-span-2">
            <dt class="text-fg-muted">自定义请求头</dt>
            {#each Object.entries(config.parameters.headers) as [key, value] (key)}
              <dd class="font-mono wrap-anywhere">{key}: {value}</dd>
            {:else}<dd>无</dd>{/each}
          </div>
        </dl>
        <div class="grid gap-2 border-t border-line pt-4">
          <h3 class="font-medium">引用调度（{config.references.length}）</h3>
          <ul class="grid text-sm">
            {#each config.references as id (id)}
              <li>
                <a
                  class="inline-flex min-h-11 items-center wrap-anywhere text-tint-fg underline-offset-4 hover:underline sm:min-h-10"
                  href={'/tasks/schedules/' + encodeURIComponent(id)}
                >
                  {controller.schedules.find((s) => s.id === id)?.name ?? '调度计划不可用'}
                </a>
              </li>
            {:else}<li class="text-fg-muted">暂无引用。</li>{/each}
          </ul>
        </div>
        <div class="flex flex-wrap gap-2 border-t border-line pt-4">
          {#if config.purpose === 'monitor' && builtin && !isMonitoringDefault}
            {@const schedule = builtin}
            <button
              class={buttonClass}
              disabled={controller.busy || !config.enabled || config.archived}
              onclick={() =>
                controller.save(
                  {
                    ...schedule,
                    configuration: { ...schedule.configuration, request_config_id: config.id },
                  },
                  schedule.id,
                )}
            >
              用于站点地址自动检测
            </button>
          {/if}
          {#if config.purpose === 'verification' && !config.verification_default}
            <button
              class={buttonClass}
              disabled={controller.busy || !config.enabled || config.archived}
              onclick={() => controller.bindVerification(config.id)}
            >
              设为认证默认
            </button>
          {/if}
          <button
            class={buttonClass}
            disabled={controller.busy || (protectedConfig && !config.archived)}
            onclick={() =>
              controller.saveConfig(
                { ...config, enabled: false, archived: !config.archived },
                config.id,
              )}
          >
            {config.archived ? '取消归档' : '归档'}
          </button>
          {#if protectedConfig}<p class="w-full text-sm text-fg-muted">
              如需停用或归档，请先替换默认配置。
            </p>{/if}
        </div>
      {/if}
    </article>
  {/each}
</div>
