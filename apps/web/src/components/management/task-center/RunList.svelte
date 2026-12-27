<script lang="ts">
  import { untrack } from 'svelte';

  import type { Control, TaskQuery } from '@/api/task-center/tasks.types';
  import { runStates } from '@/api/task-center/tasks.types';
  import {
    actionLabels,
    date,
    kindLabels,
    reason,
    sourceLabels,
    state as stateLabel,
  } from '@/application/task-center/model';
  import { localInput } from '@/application/task-center/run-query';
  import type { RunsController } from '@/application/task-center/runs.controller.svelte';

  import Pagination from './Pagination.svelte';
  import RunBadge from './RunBadge.svelte';
  import { buttonClass, fieldClass, inputClass } from './styles';
  let { controller }: { controller: RunsController } = $props();
  const filters = untrack(() => controller.query.filters);
  let kind = $state(filters.kind ?? ''),
    status = $state(filters.state ?? ''),
    source = $state(filters.source ?? ''),
    schedule = $state(filters.schedule ?? '');
  let from = $state(localInput(filters.from)),
    to = $state(localInput(filters.to)),
    archived = $state(filters.archived ?? 'false');
  const filtered = Object.entries(filters).some(([k, v]) =>
    k === 'archived' ? v !== 'false' : !!v,
  );
  let batch = $state<Control>('pause');
  function filter(event: SubmitEvent) {
    event.preventDefault();
    const query: TaskQuery = {
      kind,
      state: status,
      source,
      schedule,
      archived,
      from: from ? new Date(from).toISOString() : '',
      to: to ? new Date(to).toISOString() : '',
    };
    window.location.assign(controller.listHref(query));
  }
</script>

<div class="grid min-w-0 gap-6">
  <form class="grid gap-4 sm:grid-cols-3" onsubmit={filter}>
    <label class={fieldClass}>
      类型<select class={inputClass} bind:value={kind}>
        <option value="">
          全部类型
        </option>{#each Object.entries(kindLabels) as [value, label] (value)}<option {value}>
            {label}
          </option>{/each}
      </select>
    </label>
    <label class={fieldClass}>
      状态<select class={inputClass} bind:value={status}>
        <option value="">全部状态</option><option value="exceptional">
          执行异常
        </option>{#each runStates as value (value)}<option {value}>
            {stateLabel(value)}
          </option>{/each}
      </select>
    </label>
    <label class={fieldClass}>
      来源<select class={inputClass} bind:value={source}>
        <option value="">
          全部来源
        </option>{#each Object.entries(sourceLabels) as [value, label] (value)}<option {value}>
            {label}
          </option>{/each}
      </select>
    </label>
    <label class={fieldClass}>
      计划<select class={inputClass} bind:value={schedule}>
        <option value="">
          全部计划
        </option>{#if schedule && !controller.schedules.some((s) => s.id === schedule)}<option
            value={schedule}
          >
            {schedule}
          </option>{/if}{#each controller.schedules as item (item.id)}<option value={item.id}>
            {item.name}
          </option>{/each}
      </select>
    </label>
    <label class={fieldClass}>
      开始时间<input
        class={inputClass}
        type="datetime-local"
        max={to || undefined}
        bind:value={from}
      />
    </label>
    <label class={fieldClass}>
      结束时间<input
        class={inputClass}
        type="datetime-local"
        min={from || undefined}
        bind:value={to}
      />
    </label>
    <label class={fieldClass}>
      归档状态<select class={inputClass} bind:value={archived}>
        <option value="false">未归档</option><option value="true">已归档</option><option value="">
          全部
        </option>
      </select>
    </label>
    <button class={`${buttonClass} self-end`} disabled={controller.busy}>筛选</button>
    {#if filtered}<a class={`${buttonClass} self-end`} href="/tasks/runs">清除筛选</a>{/if}
  </form>
  {#if controller.scheduleError}<p role="alert" class="text-sm text-warning-fg">
      调度计划暂时无法读取。
    </p>{/if}
  <div class="flex flex-wrap items-center gap-3">
    <label class="flex min-h-11 items-center gap-2 text-sm">
      <input
        type="checkbox"
        checked={controller.runs.length > 0 &&
          controller.runs.every((r) => controller.checked.includes(r.id))}
        onchange={(e) => {
          controller.checked = e.currentTarget.checked ? controller.runs.map((r) => r.id) : [];
        }}
      />本页全选
    </label>
    <label class="sr-only" for="task-batch-action">批量操作</label>
    <select id="task-batch-action" class={`${inputClass} w-auto`} bind:value={batch}>
      {#each ['pause', 'resume', 'cancel', 'archive', 'unarchive'] as value (value)}<option {value}>
          {actionLabels[value]}
        </option>{/each}
    </select>
    <button
      class={buttonClass}
      disabled={controller.busy || !controller.checked.length}
      onclick={() => {
        if (
          window.confirm(
            `对已选 ${controller.checked.length} 个运行执行「${actionLabels[batch]}」？`,
          )
        )
          void controller.batch(batch);
      }}
    >
      应用（{controller.checked.length}）
    </button>
  </div>
  {#if controller.batchResults.length}<details class="text-sm" open>
      <summary>批量结果</summary>
      <ul class="mt-3 grid gap-2">
        {#each controller.batchResults as result (result.id)}<li class="break-all">
            {result.id} · {result.code === 'accepted'
              ? stateLabel(result.state)
              : '状态冲突，请刷新'}
          </li>{/each}
      </ul>
    </details>{/if}
  <div class="grid">
    {#each controller.runs as run (run.id)}
      <article
        id={'run-' + run.id}
        class="grid min-w-0 items-center gap-3 border-b border-line py-4 sm:grid-cols-[1fr_auto] sm:gap-4"
      >
        <div class="flex min-w-0 gap-3">
          <label class="flex min-h-11 shrink-0 items-start pt-1">
            <span class="sr-only">选择运行 {run.id}</span><input
              type="checkbox"
              value={run.id}
              bind:group={controller.checked}
            />
          </label>
          <div class="grid min-w-0 flex-1 gap-2 md:grid-cols-2 md:items-center">
            <h2 class="font-semibold">
              {kindLabels[run.kind]}
              <RunBadge value={run.state} />{run.archived ? ' · 已归档' : ''}
            </h2>
            <p class="text-sm text-fg-muted">{sourceLabels[run.source]} · {date(run.created_at)}</p>
            <p class="text-xs break-all text-fg-muted">{run.id}</p>
            <p class="text-sm">
              成功 {run.counts.succeeded} · 失败 {run.counts.failed} · 跳过 {run.counts.skipped} · 取消
              {run.counts.cancelled} · 待处理 {run.counts.pending}
            </p>
            {#if run.reason}<p class="text-sm text-warning-fg md:col-span-2">
                {reason(run.reason)}
              </p>{/if}
          </div>
        </div>
        <a class={buttonClass} href={controller.runHref(run.id)}>查看详情</a>
      </article>
    {:else}<p class="py-8 text-sm text-fg-muted">
        {filtered ? '暂无符合筛选条件的运行。' : '暂无运行记录。'}
      </p>{/each}
  </div>
  <Pagination
    page={controller.runPage.page}
    total={controller.runPage.total}
    busy={controller.busy}
    onchange={(p) => {
      window.location.assign(controller.listHref(filters, p));
    }}
  />
</div>
