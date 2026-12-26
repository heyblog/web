<script lang="ts">
  import { onMount } from 'svelte';

  import type { RequestConfig } from '@/api/task-center/configuration.types';
  import type {
    ProbeInput,
    Readiness as ReadinessData,
    TaskSite,
  } from '@/api/task-center/edge.types';
  import { createTaskMutations, taskAPI } from '@/api/task-center/task-center.browser';
  import { message, state as stateLabel } from '@/application/task-center/model';
  import { TaskTracker } from '@/application/task-center/tracker.svelte';

  import EdgeConnectionManager from './EdgeConnectionManager.svelte';
  import PathSummary from './PathSummary.svelte';
  import Readiness from './Readiness.svelte';
  import SitePicker from './SitePicker.svelte';
  import { buttonClass, fieldClass, inputClass, panelClass, primaryClass } from './styles';

  let { system }: { system: boolean } = $props();
  const tracker = new TaskTracker(taskAPI.probe);
  const mutations = createTaskMutations();
  let ready = $state.raw<ReadinessData | null>(null);
  let configs = $state.raw<RequestConfig[]>([]);
  let selected = $state.raw<TaskSite | null>(null);
  let mode = $state('blog');
  let url = $state('');
  let config = $state('');
  let method = $state<ProbeInput['method']>('GET');
  let platform = $state<ProbeInput['platform']>('both');
  let error = $state('');
  let loading = $state(false);
  const busy = $derived(tracker.busy || tracker.following);
  async function refresh() {
    loading = true;
    error = '';
    const [r, c] = await Promise.allSettled([taskAPI.readiness(), taskAPI.configs()]);
    ready = r.status === 'fulfilled' ? r.value : null;
    if (r.status === 'rejected') error = message(r.reason);
    configs = c.status === 'fulfilled' ? c.value.filter((v) => v.enabled && !v.archived) : [];
    if (c.status === 'rejected') error = message(c.reason);
    if (!configs.some((v) => v.id === config)) config = configs[0]?.id ?? '';
    loading = false;
  }
  onMount(() => {
    void refresh();
    return tracker.mount();
  });
  function submit(event: SubmitEvent) {
    event.preventDefault();
    const target =
      system && mode === 'url'
        ? { url: url.trim() }
        : selected
          ? { short_id: selected.short_id }
          : null;
    if (!target || !config) return;
    void tracker.start(
      () => mutations.probe({ ...target, method, platform, request_config_id: config }),
      '请检查目标是否可公开访问，以及请求配置是否可用。',
    );
  }
</script>

<div class="grid min-w-0 gap-6">
  {#if system}<EdgeConnectionManager />{/if}
  <div class={panelClass}>
    <Readiness data={ready} />
    <div class="flex flex-wrap gap-3">
      <button class={buttonClass} disabled={loading || busy} onclick={refresh}>
        刷新状态与配置
      </button>
      <a href="/management/tasks" class={buttonClass}>任务中心</a>
    </div>
    {#if error}<p class="text-danger-fg" role="alert">{error}</p>{/if}
  </div>
  <form class={panelClass} onsubmit={submit}>
    <h2 class="text-lg font-semibold">Edge 试请求</h2>
    <p class="text-sm text-fg-muted">
      通过 Worker 和所选平台发起真实请求，不重试，不计入正式采样。脱敏结果仅本人可见，保留 30 分钟。
    </p>
    <fieldset disabled={busy || loading} class="grid min-w-0 gap-4 md:grid-cols-2">
      {#if system}
        <label class={fieldClass}>
          目标类型<select class={inputClass} bind:value={mode}>
            <option value="blog">已收录博客</option><option value="url">公网地址</option>
          </select>
        </label>
      {/if}
      <label class={fieldClass}>
        请求配置<select class={inputClass} required bind:value={config}>
          {#each configs as c (c.id)}<option value={c.id}>
              {c.name}
            </option>{:else}<option value="">暂无可用配置</option>{/each}
        </select>
      </label>
      <label class={fieldClass}>
        平台<select class={inputClass} bind:value={platform}>
          <option value="both">双路</option><option value="CF">Cloudflare</option><option
            value="EO"
          >
            EdgeOne
          </option>
        </select>
      </label>
      <label class={fieldClass}>
        方法<select class={inputClass} bind:value={method}>
          <option>GET</option><option>HEAD</option>
        </select>
      </label>
      <div class="md:col-span-2">
        {#if system && mode === 'url'}
          <label class={fieldClass}>
            公网 HTTP(S) 地址<input
              class={inputClass}
              type="url"
              maxlength="4096"
              autocomplete="off"
              pattern="https?://.+"
              required
              bind:value={url}
            />
          </label>
        {:else}<SitePicker
            includeHidden={true}
            {selected}
            onpick={(site) => {
              selected = site;
            }}
          />{/if}
      </div>
    </fieldset>
    <button
      class={`${primaryClass} w-fit`}
      disabled={busy || loading || !config || (mode === 'blog' ? !selected : !url.trim())}
    >
      {busy ? '请求中…' : '发送试请求'}
    </button>
    {#if tracker.error}<p role="alert" class="text-danger-fg">{tracker.error}</p>{/if}
  </form>
  {#if tracker.id}
    <section class={panelClass}>
      <h2 class="text-lg font-semibold" role="status">
        试请求结果 · {tracker.current ? stateLabel(tracker.current.state) : '等待结果'}
      </h2>
      {#each tracker.current?.paths ?? [] as path (path.platform)}<PathSummary
          {path}
        />{:else}{#if tracker.current && !tracker.following}<p>未取得线路结果。</p>{/if}{/each}
      {#if tracker.paused}<button
          class={buttonClass}
          disabled={tracker.loading}
          onclick={() => tracker.refresh()}
        >
          刷新结果
        </button>{/if}
    </section>
  {/if}
</div>
