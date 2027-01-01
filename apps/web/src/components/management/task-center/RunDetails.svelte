<script lang="ts">
  import { IconDownload } from '@tabler/icons-svelte';
  import { untrack } from 'svelte';

  import type { Run } from '@/api/task-center/tasks.types';
  import { selectionLabels } from '@/application/task-center/execution';
  import {
    configurationRows,
    date,
    errorLabels,
    kindLabels,
    outcomeLabels,
    platformNames,
    reason,
    routeLabels,
    sourceLabels,
    state as stateLabel,
  } from '@/application/task-center/model';
  import { sections } from '@/application/task-center/run-query';
  import type { RunsController } from '@/application/task-center/runs.controller.svelte';

  import Pagination from './Pagination.svelte';
  import PathSummary from './PathSummary.svelte';
  import RunActions from './RunActions.svelte';
  import RunBadge from './RunBadge.svelte';
  import RunHistory from './RunHistory.svelte';
  import { buttonClass, inputClass, panelClass } from './styles';
  let {
    run,
    controller,
    system,
  }: {
    run: Run;
    controller: RunsController;
    system: boolean;
  } = $props();
  const filters = untrack(() => controller.query.filters);
  const section = $derived(controller.query.section);
  let site = $state(filters.site ?? ''),
    platform = $state(filters.platform ?? ''),
    outcome = $state(filters.outcome ?? ''),
    failure = $state(filters.reason ?? ''),
    statusFilter = $state(filters.state ?? '');
  const counts = $derived(run.counts);
  const scheduleId = $derived(run.origin?.type === 'schedule' ? run.origin.id : run.schedule_id);
  const selection = $derived(run.origin?.selection ?? (run.source === 'rerun' ? 'all' : undefined));
</script>

{#snippet actions(danger: boolean)}
  {#key run.id}<RunActions
      {run}
      busy={controller.busy}
      {system}
      oncontrol={(action) => {
        void controller.control(run, action);
      }}
      onretry={async (selection, options) => {
        const accepted = await controller.retry(run, selection, options);
        const error = controller.error;
        controller.error = '';
        return accepted ? '' : error || '未能创建任务，请重试。';
      }}
      oncleanup={(confirmation) => {
        void controller.cleanup(run, confirmation);
      }}
      {danger}
    />{/key}
{/snippet}
<div class="grid min-w-0 gap-6">
  <header class="grid gap-3">
    <h2 class="flex flex-wrap items-center gap-3 text-xl font-semibold">
      {kindLabels[run.kind]}
      <RunBadge value={run.state} />{#if run.archived}已归档{/if}
    </h2>
    <p class="text-sm break-all text-fg-muted">运行 ID {run.id}</p>
    {@render actions(false)}
  </header>
  <section class={panelClass}>
    <h2 class="text-lg font-semibold">执行摘要</h2>
    <p class="text-sm">已处理 {counts.total - counts.pending} / {counts.total}</p>
    {#if counts.total}
      <div
        class="h-1.5 overflow-hidden rounded-full bg-subtle"
        role="progressbar"
        aria-label="执行进度"
        aria-valuemin="0"
        aria-valuemax={counts.total}
        aria-valuenow={counts.total - counts.pending}
      >
        <div
          class="h-full origin-left bg-primary"
          style:transform="scaleX({(counts.total - counts.pending) / counts.total})"
        ></div>
      </div>
    {/if}
    {#if run.origin?.type === 'run'}
      <a
        class="w-fit text-sm text-tint-fg hover:underline"
        href={controller.runHref(run.origin.id)}
      >
        来源任务 · {run.origin.id.slice(0, 8)} →
      </a>
    {:else if scheduleId}<a
        class="w-fit text-sm wrap-anywhere text-tint-fg hover:underline"
        href={'/tasks/schedules/' + encodeURIComponent(scheduleId)}
      >
        来源调度 · {run.schedule_name || '计划不可用'} →
      </a>{/if}
    <dl class="grid gap-4 text-sm sm:grid-cols-2">
      {#each [['来源', sourceLabels[run.source]], ['创建时间', date(run.created_at)], ['首次执行', date(run.started_at)], ['结束时间', date(run.finished_at)], ['排队耗时', `${Math.round(run.queue_ms / 1000)} 秒`], ['执行耗时', `${Math.round(run.elapsed_ms / 1000)} / ${run.timeout_seconds} 秒`], ['完全暂停', `${Math.round(run.paused_ms / 1000)} 秒`], ['实际目标', counts.total + ' 个']] as [label, value] (label)}<div>
          <dt class="text-fg-muted">{label}</dt>
          <dd>{value}</dd>
        </div>{/each}
      {#if selection}
        <div>
          <dt class="text-fg-muted">本次运行范围</dt>
          <dd>{selectionLabels[selection]}</dd>
        </div>
      {/if}
      {#if run.snapshot && run.kind !== 'verification'}
        <div>
          <dt class="text-fg-muted">隐藏博客</dt>
          <dd>{run.snapshot.include_hidden ? '包含' : '不包含'}</dd>
        </div>
      {/if}
    </dl>
    {#if run.kind === 'monitor' && run.snapshot}<p class="text-sm">
        {run.snapshot.force_dual ? '强制双节点' : '按访问范围选节点'} · {run.snapshot.exclude_sample
          ? '不计入正式采样'
          : '正式采样'}
      </p>{/if}
    <p class="text-sm">
      成功 {counts.succeeded} · 失败 {counts.failed} · 跳过 {counts.skipped} · 取消 {counts.cancelled}
      · 待处理 {counts.pending}
    </p>
    {#if run.reason}<p class="text-sm text-warning-fg">{reason(run.reason)}</p>{/if}
  </section>
  {#if run.parent_run_id || (run.root_run_id && run.root_run_id !== run.id) || run.retry_run_ids.length}
    <section class="grid gap-2">
      <h2 class="text-lg font-semibold">历史关联运行</h2>
      {#if run.retry_number}<p class="text-sm text-fg-muted">
          历史重试序号 {run.retry_number}
        </p>{/if}
      <div class="flex flex-wrap gap-3">
        {#if run.parent_run_id}<a class={buttonClass} href={controller.runHref(run.parent_run_id)}>
            上一运行
          </a>{/if}
        {#if run.root_run_id && run.root_run_id !== run.id}<a
            class={buttonClass}
            href={controller.runHref(run.root_run_id)}
          >
            最初运行
          </a>{/if}
        {#each run.retry_run_ids as retry (retry)}<a
            class={buttonClass}
            href={controller.runHref(retry)}
          >
            重试结果 · {retry.slice(-8)}
          </a>{/each}
      </div>
    </section>
  {/if}
  <nav id="run-content" aria-label="运行详情" class="flex flex-wrap border-b border-line">
    {#each sections as item (item.id)}
      <a
        class="inline-flex min-h-11 items-center border-b-2 px-3 text-sm font-medium hover:bg-subtle"
        class:border-primary={section === item.id}
        class:border-transparent={section !== item.id}
        class:text-fg-muted={section !== item.id}
        aria-current={section === item.id ? 'page' : undefined}
        href={controller.detailHref(item.id)}
      >
        {item.label}
      </a>
    {/each}
  </nav>
  {#if section === 'snapshot'}
    {#if run.snapshot}
      <dl class="mt-4 grid gap-3 text-sm">
        {#each configurationRows(run.snapshot, run.kind, run.source) as [label, value] (label)}
          <div class="min-w-0">
            <dt class="text-fg-muted">{label}</dt>
            <dd class="break-all whitespace-pre-wrap">{value}</dd>
          </div>
        {/each}
      </dl>
    {:else}<p class="text-sm text-fg-muted">详细参数已清理。</p>{/if}
  {:else}
    {#if section === 'targets' || section === 'attempts'}
      <div class="flex flex-wrap gap-2">
        <button
          class={buttonClass}
          disabled={controller.busy}
          onclick={() => controller.download('csv')}
        >
          <IconDownload size={16} />目标 CSV
        </button>
        <button
          class={buttonClass}
          disabled={controller.busy}
          onclick={() => controller.download('json')}
        >
          <IconDownload size={16} />运行 JSON
        </button>
      </div>
      <form
        class="grid gap-3 text-sm sm:grid-cols-2"
        onsubmit={(event) => {
          event.preventDefault();
          void controller.filterDetails({
            state: statusFilter,
            site: site.trim(),
            platform,
            outcome,
            reason: failure,
          });
        }}
      >
        <label class="grid gap-2">
          站点短 ID<input class={inputClass} bind:value={site} pattern="[A-Za-z0-9]{9}" />
        </label>
        <label class="grid gap-2">
          请求平台<select class={inputClass} bind:value={platform}>
            <option value="">
              全部平台
            </option>{#each Object.entries(platformNames) as [key, label] (key)}<option value={key}>
                {label}
              </option>{/each}
          </select>
        </label>
        <label class="grid gap-2">
          访问结果<select class={inputClass} bind:value={outcome}>
            <option value="">
              全部结果
            </option>{#each Object.entries(outcomeLabels) as [key, label] (key)}<option value={key}>
                {label}
              </option>{/each}
          </select>
        </label>
        <label class="grid gap-2">
          失败原因<select class={inputClass} bind:value={failure}>
            <option value="">
              全部原因
            </option>{#each Object.entries(errorLabels) as [key, label] (key)}<option value={key}>
                {label}
              </option>{/each}
          </select>
        </label>
        {#if section === 'targets'}<label class="grid gap-2">
            目标状态<select class={inputClass} bind:value={statusFilter}>
              <option value="">全部目标</option>
              {#each ['pending', 'running', 'retry_wait', 'succeeded', 'partial_failed', 'failed', 'timed_out', 'skipped', 'cancelled'] as status (status)}<option
                  value={status}
                >
                  {stateLabel(status)}
                </option>{/each}
            </select>
          </label>
        {/if}<button class={`${buttonClass} self-end`} disabled={controller.busy}>
          筛选目标和请求
        </button>
      </form>
    {/if}
    {#if controller.details.contentError}<p class="text-sm text-warning-fg" role="alert">
        详情暂时无法读取，请刷新重试。
      </p>
    {:else if section === 'targets'}
      {#each controller.details.targetPage.items as target (target.id)}
        <article class="grid min-w-0 gap-3 border-t border-line pt-4 text-sm">
          <div class="grid gap-1">
            <strong class="break-all">
              {target.address || '地址不可用'}{#if target.short_id}
                · {target.short_id}{/if}
            </strong><span class="text-fg-muted">
              {stateLabel(target.state)}
            </span>
          </div>
          <p class="text-xs text-fg-muted">
            采样 {date(target.sample_started_at)} · 故障恢复 {target.recoveries}
          </p>
          {#if target.route_reason}<p class="text-fg-muted">
              选路依据：{routeLabels[target.route_reason]}
            </p>{/if}
          {#if target.reason}<p class="text-warning-fg">{reason(target.reason)}</p>{/if}
          {#if target.result}
            {#if run.kind !== 'monitor'}
              <p>
                {run.kind === 'rss' ? '订阅源' : '认证证明'}：{target.result.business_valid
                  ? '有效'
                  : '未通过'}{target.result.fallback ? ' · 已使用备用平台' : ''}
              </p>
            {/if}
            {#each target.result.paths as path, index (index)}
              <PathSummary {path} />
            {/each}
          {:else}<p class="text-fg-muted">{run.cleaned_at ? '详情已清理。' : '尚无结果。'}</p>{/if}
        </article>
      {:else}<p class="text-sm text-fg-muted">暂无符合筛选条件的目标。</p>{/each}
      <Pagination
        page={controller.details.targetPage.page}
        total={controller.details.targetPage.total}
        busy={controller.busy}
        onchange={(p) => {
          void controller.detailPage('targets', p);
        }}
      />
    {:else}<RunHistory {controller} />{/if}
  {/if}
  {#if run.allowed_actions.includes('cancel') || (system && !run.cleaned_at && run.allowed_actions.includes('cleanup'))}
    <section class="grid gap-3 border-t border-line pt-6">
      <h2 class="text-lg font-semibold">危险操作</h2>
      {@render actions(true)}
    </section>
  {/if}
</div>
