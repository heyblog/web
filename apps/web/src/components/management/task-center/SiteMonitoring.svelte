<script lang="ts">
  import { onMount } from 'svelte';

  import type { RequestConfig } from '@/api/task-center/configuration.types';
  import type { Monitoring } from '@/api/task-center/edge.types';
  import {
    createTaskMutations,
    taskAPI,
    TaskTransportError,
  } from '@/api/task-center/task-center.browser';
  import type { Target } from '@/api/task-center/tasks.types';
  import {
    active,
    applyRequestConfig,
    date,
    message,
    newSchedule,
    outcomeLabels,
    reason,
    routeLabels,
    state as stateLabel,
  } from '@/application/task-center/model';
  import { TaskTracker } from '@/application/task-center/tracker.svelte';

  import ExecutionDialog from './ExecutionDialog.svelte';
  import PathSummary from './PathSummary.svelte';
  import { buttonClass, panelClass, primaryClass } from './styles';

  let { shortId }: { shortId: string } = $props();
  let dialog = $state<ExecutionDialog>();
  const mutations = createTaskMutations();
  const health = { OK: '正常', WARN: '异常', DOWN: '不可用' };
  let data = $state.raw<Monitoring | null>(null);
  let last = $state.raw<Target | null>(null);
  let configs = $state.raw<RequestConfig[]>([]);
  let error = $state('');
  let unavailable = $state(false);
  let loading = $state(false);
  const tracker = new TaskTracker(async (id) => {
    const run = await taskAPI.detail(id);
    if (!active(run.state)) {
      const targets = await taskAPI.targets(id);
      last = targets.items[0] ?? null;
      await refresh();
    }
    return run;
  });
  async function refresh() {
    loading = true;
    error = '';
    const [r, c] = await Promise.allSettled([taskAPI.monitoring(shortId), taskAPI.configs()]);
    if (r.status === 'fulfilled') data = r.value;
    else if (r.reason instanceof TaskTransportError && r.reason.status === 404) unavailable = true;
    else error = message(r.reason);
    configs =
      c.status === 'fulfilled'
        ? c.value.filter((v) => v.purpose === 'monitor' && v.enabled && !v.archived)
        : [];
    if (c.status === 'rejected') error = message(c.reason);
    loading = false;
  }
  onMount(() => {
    void refresh();
    return tracker.mount();
  });
  function checkSite() {
    if (!data) return;
    const { site } = data;
    const source = { type: 'site', site, configs } as const;
    void dialog?.open(source, async (draft) => {
      const chosen = source.configs.find((c) => c.id === draft.configId);
      if (!chosen) return '请选择可用的请求配置。';
      const configuration = applyRequestConfig(newSchedule().configuration, chosen);
      Object.assign(configuration, draft.options);
      configuration.scope = 'selected';
      configuration.site_ids = [site.id];
      configuration.include_hidden = site.visibility === 'HIDDEN';
      const accepted = await tracker.start(async () => {
        const id = await mutations.create({
          kind: 'monitor',
          configuration,
          request_config_revision: chosen.revision,
        });
        last = null;
        return id;
      });
      if (accepted) return '';
      const reason = tracker.error;
      tracker.error = '';
      return reason || '未能创建检测任务，请重试。';
    });
  }
</script>

{#if !unavailable}
  <section class={panelClass}>
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h2 class="text-lg font-semibold">站点检测</h2>
      <button
        class={buttonClass}
        disabled={loading || tracker.busy || tracker.loading}
        onclick={refresh}
      >
        刷新检测记录
      </button>
    </div>
    {#if error}<p role="alert" class="text-danger-fg">{error}</p>{/if}
    {#if data}
      <div class="grid gap-2 text-sm">
        <p>
          健康状态：{data.status ? health[data.status] : '待判定'}（{data.health_samples} / 10 轮） ·
          访问范围：{data.access_scope
            ? routeLabels[data.access_scope]
            : '待判定'}（{data.scope_samples} / 5 轮）
        </p>
        <p class="text-fg-muted">
          最近检测：{date(data.last_checked_at)}。首轮给出初始结论，后续按最近 10 轮健康样本和 5
          轮双节点样本更新。
        </p>
      </div>
      <div class="flex flex-wrap items-center gap-3">
        <button
          class={primaryClass}
          aria-haspopup="dialog"
          disabled={loading ||
            tracker.busy ||
            tracker.loading ||
            tracker.following ||
            !configs.length}
          onclick={checkSite}
        >
          立即检测
        </button>
        {#if !configs.length && !loading}<span class="text-sm text-fg-muted">
            暂无可用检测配置
          </span>{/if}
      </div>
      <ExecutionDialog bind:this={dialog} />
      {#if tracker.error}<p role="alert" class="text-danger-fg">{tracker.error}</p>{/if}
      {#if tracker.id}
        <div class="grid gap-3 border-t border-line pt-4 text-sm">
          <h3 role="status" class="font-medium">
            本轮检测 · {tracker.current?.snapshot?.exclude_sample
              ? '不计入采样 · '
              : ''}{tracker.current ? stateLabel(tracker.current.state) : '等待结果'}
          </h3>
          {#if tracker.current?.reason}<p class="text-warning-fg">
              {reason(tracker.current.reason)}
            </p>{/if}
          {#if last?.reason}<p class="text-warning-fg">{reason(last.reason)}</p>{/if}
          {#each last?.result?.paths ?? [] as path (path.platform)}<PathSummary {path} />{/each}
          <a class="text-tint-fg underline" href={'/tasks/runs/' + tracker.id}>
            查看本轮运行详情
          </a>
          {#if tracker.paused}<button
              class={buttonClass}
              disabled={tracker.loading}
              onclick={() => tracker.refresh()}
            >
              刷新本轮结果
            </button>{/if}
        </div>
      {:else if data.latest?.reason === 'mock_target'}
        <p class="text-sm text-warning-fg">{reason(data.latest.reason)}</p>
      {:else if data.latest?.result}
        <div class="grid gap-3 text-sm">
          <h3 class="font-medium">最近一次检测结果</h3>
          {#each data.latest.result.paths as path (path.platform)}<PathSummary {path} />{/each}
        </div>
      {/if}
      <details class="text-sm">
        <summary class="cursor-pointer">最近采样记录（{data.rounds.length}）</summary>
        {#each data.rounds as round (round.round_id)}
          <div class="flex flex-wrap gap-3 border-b border-line py-3">
            <span>{date(round.round_at)}</span><span>
              EdgeOne：{round.single_platform === 'CF' ? '未检测' : outcomeLabels[round.cn_outcome]}
            </span><span>
              Cloudflare：{round.single_platform === 'EO'
                ? '未检测'
                : outcomeLabels[round.gl_outcome]}
            </span>
            {#if round.run_id}<a
                class="text-tint-fg underline"
                href={'/tasks/runs/' + round.run_id}
              >
                运行详情
              </a>{/if}
          </div>
        {:else}<p>暂无采样记录。</p>{/each}
      </details>
    {/if}
  </section>
{/if}
