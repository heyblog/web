<script lang="ts">
  import {
    actorLabel,
    date,
    nodeLabel,
    reason,
    state as stateLabel,
  } from '@/application/task-center/model';
  import type { RunsController } from '@/application/task-center/runs.controller.svelte';

  import Pagination from './Pagination.svelte';

  let { controller }: { controller: RunsController } = $props();

  const eventLabels: Readonly<Record<string, string>> = {
    run_created: '创建运行',
    run_from_schedule: '从调度计划立即运行',
    retry_failed: '手动重试失败或超时目标',
    retry_unfinished: '手动重试未完成目标',
    rerun_all: '全部重跑',
    run_running: '开始运行',
    run_succeeded: '执行成功',
    run_failed: '执行失败',
    run_partial_failed: '执行不完整',
    run_timed_out: '运行超时',
    run_paused: '已暂停',
    run_cancelled: '已取消',
    pause: '请求暂停',
    resume: '恢复运行',
    cancel: '请求取消',
    archive: '归档',
    unarchive: '取消归档',
    cleanup: '清理详情',
  };
  import Diagnostics from './Diagnostics.svelte';
</script>

<div class="grid gap-4 border-t border-line pt-6">
  {#if controller.query.section === 'attempts'}
    {#each controller.details.attemptPage.items as attempt (attempt.id)}
      <article class="grid min-w-0 gap-2 border-b border-line pb-4 text-sm">
        <p class="font-medium">
          {attempt.platform} · {stateLabel(attempt.state)} · {attempt.signed ? '已签名' : '未签名'}
        </p>
        <p class="break-all">{attempt.method} {attempt.url || '地址详情已清理'}</p>
        <p class="text-fg-muted">
          {attempt.retry
            ? '自动重试第 ' + attempt.retry + ' 次'
            : '首次请求'}{#if attempt.retry_wait_ms !== null}
            · 实际等待 {attempt.retry_wait_ms} 毫秒{/if} · 重定向 {attempt.hop}
          · {attempt.accepted ? '结果已接受' : '尚未接受结果'}
        </p>
        {#if attempt.meta}
          <Diagnostics info={attempt.meta.diagnostics} />
          <p>
            目标 HTTP {attempt.meta.status || '—'} · 平台 HTTP {attempt.meta.platform_status || '—'} ·
            {attempt.meta.duration_ms} 毫秒{#if nodeLabel(attempt.meta.node)}
              · {nodeLabel(attempt.meta.node)}{/if}
          </p>
          {#if attempt.meta.error_kind || attempt.meta.reason}<p class="text-warning-fg">
              {reason(attempt.meta.reason || attempt.meta.error_kind)}
            </p>{/if}
        {/if}
        <dl class="grid gap-2 text-xs text-fg-muted">
          <div>
            <dt>实际 User-Agent（签名已隐藏）</dt>
            <dd class="break-all">{attempt.user_agent || '—'}</dd>
          </div>
          <div>
            <dt>密钥 ID · 策略版本</dt>
            <dd class="break-all">{attempt.key_id ?? '—'} · {attempt.policy_revision}</dd>
          </div>
          <div>
            <dt>请求 ID</dt>
            <dd class="break-all">{attempt.id}</dd>
          </div>
          {#if attempt.parent_id}<div>
              <dt>上一跳</dt>
              <dd class="break-all">{attempt.parent_id}</dd>
            </div>{/if}
          <div>
            <dt>授权时间</dt>
            <dd>{date(attempt.created_at)}</dd>
          </div>
          <div>
            <dt>准备发送 / 接收</dt>
            <dd>{date(attempt.sent_at)} / {date(attempt.received_at)}</dd>
          </div>
        </dl>
      </article>
    {:else}<p class="text-sm text-fg-muted">暂无请求尝试。</p>{/each}
    <Pagination
      page={controller.details.attemptPage.page}
      total={controller.details.attemptPage.total}
      busy={controller.busy}
      onchange={(p) => {
        void controller.detailPage('attempts', p);
      }}
    />
  {:else}
    <ol class="grid gap-4">
      {#each controller.details.eventPage.items as event (event.id)}
        <li class="grid gap-1 border-b border-line pb-3 text-sm">
          <p>
            {eventLabels[event.action] ?? '任务状态更新'} · {event.outcome === 'accepted'
              ? '已受理'
              : '已记录'}
          </p>
          <time class="text-xs text-fg-muted" datetime={event.created_at}>
            {date(event.created_at)}
          </time>
          <p class="text-xs break-all text-fg-muted">
            操作人 {actorLabel(event.actor_id, event.actor)}
          </p>
        </li>
      {:else}<li class="text-sm text-fg-muted">暂无事件。</li>{/each}
    </ol>
    <Pagination
      page={controller.details.eventPage.page}
      total={controller.details.eventPage.total}
      busy={controller.busy}
      onchange={(p) => {
        void controller.detailPage('events', p);
      }}
    />
  {/if}
</div>
