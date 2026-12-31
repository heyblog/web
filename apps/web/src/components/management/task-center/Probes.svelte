<script lang="ts">
  import { onMount } from 'svelte';

  import type { RequestConfig } from '@/api/task-center/configuration.types';
  import type { ProbeInput, TaskSite } from '@/api/task-center/edge.types';
  import type { EdgePlatform } from '@/api/task-center/edge-management.types';
  import {
    createTaskMutations,
    taskAPI,
    TaskTransportError,
  } from '@/api/task-center/task-center.browser';
  import { protectFormDraft } from '@/application/navigation/form-navigation.browser';
  import { TaskEnvironment } from '@/application/task-center/environment.svelte';
  import { message, state as stateLabel } from '@/application/task-center/model';
  import { TaskTracker } from '@/application/task-center/tracker.svelte';

  import ExecutionMode from './ExecutionMode.svelte';
  import PathSummary from './PathSummary.svelte';
  import SitePicker from './SitePicker.svelte';
  import { buttonClass, fieldClass, inputClass, panelClass, primaryClass } from './styles';

  let {
    system,
    id,
    platform: initialPlatform,
  }: { system: boolean; id?: string; platform?: EdgePlatform } = $props();
  const tracker = new TaskTracker(taskAPI.probe);
  const mutations = createTaskMutations();
  const environment = new TaskEnvironment();
  let configs = $state.raw<RequestConfig[]>([]);
  let selected = $state.raw<TaskSite | null>(null);
  let mode = $state('blog');
  let url = $state('');
  let config = $state('');
  let method = $state<ProbeInput['method']>('GET');
  let platform = $derived<ProbeInput['platform']>(initialPlatform ?? 'both');
  let error = $state('');
  let loading = $state(true);
  let busy = $state(false);
  let submitted = $state(false);

  function resume(event: PageTransitionEvent) {
    if (!event.persisted) return;
    if (id) {
      tracker.current = null;
      void tracker.refresh();
    } else submitted = false;
  }

  async function refresh() {
    loading = true;
    error = '';
    void environment.refresh();
    try {
      configs = (await taskAPI.configs()).filter((v) => v.enabled && !v.archived);
      if (!configs.some((v) => v.id === config)) config = configs[0]?.id ?? '';
    } catch (reason) {
      error = message(reason);
    }
    loading = false;
  }

  onMount(() => {
    if (id) {
      tracker.id = id;
      void tracker.refresh();
      return tracker.mount();
    }
    void refresh();
    return protectFormDraft(() => ({
      dirty:
        !submitted &&
        (!!selected ||
          !!url ||
          method !== 'GET' ||
          platform !== (initialPlatform ?? 'both') ||
          config !== (configs[0]?.id ?? '')),
      busy: !submitted && busy,
    }));
  });
  async function submit(event: SubmitEvent) {
    event.preventDefault();
    const target =
      system && mode === 'url'
        ? { url: url.trim() }
        : selected
          ? { short_id: selected.short_id }
          : null;
    if (!target || !config || busy || loading || submitted) return;
    busy = true;
    error = '';
    try {
      const accepted = await mutations.probe({
        ...target,
        method,
        platform,
        request_config_id: config,
      });
      submitted = true;
      location.assign('/tasks/probes/' + accepted);
    } catch (reason) {
      submitted = false;
      error =
        reason instanceof TaskTransportError && reason.status === 422
          ? environment.readiness?.mode === 'mock'
            ? '请使用已登记的测试站点，并检查请求配置是否可用。'
            : '请检查目标是否可公开访问，以及请求配置是否可用。'
          : message(reason);
    } finally {
      busy = false;
    }
  }
</script>

<svelte:window onpageshow={resume} />

{#if id}
  <section class={panelClass}>
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h2 class="text-lg font-semibold" role="status">
        {tracker.current
          ? stateLabel(tracker.current.state)
          : tracker.error
            ? '未取得结果'
            : '等待结果'}
      </h2>
      <a href="/tasks/probes" class={buttonClass}>发起试请求</a>
    </div>
    <p class="text-sm text-fg-muted">脱敏结果仅本人可见，保留 30 分钟。</p>
    {#if tracker.error}<p role="alert" class="text-danger-fg">{tracker.error}</p>{/if}
    {#each tracker.current?.paths ?? [] as path (path.platform)}
      <PathSummary {path} />
    {:else}
      {#if tracker.current && !tracker.following && !tracker.error}<p>未取得线路结果。</p>{/if}
    {/each}
    {#if tracker.paused}
      <button class={buttonClass} disabled={tracker.loading} onclick={() => tracker.refresh()}>
        刷新结果
      </button>
    {/if}
  </section>
{:else}
  <form class={panelClass} onsubmit={submit}>
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h2 class="text-lg font-semibold">发起试请求</h2>
      <button type="button" class={buttonClass} disabled={loading || busy} onclick={refresh}>
        刷新配置
      </button>
    </div>
    <ExecutionMode {environment} />
    {#if loading}<p role="status">正在读取请求配置…</p>
    {:else if !configs.length && !error}
      <a class={buttonClass} href="/tasks/configs">管理请求配置</a>
    {/if}
    <p class="text-sm text-fg-muted">
      试请求不重试，不计入正式采样。脱敏结果仅本人可见，保留 30 分钟。
    </p>
    <fieldset disabled={busy || loading} class="grid min-w-0 gap-4 md:grid-cols-2">
      {#if system}
        <label class={fieldClass}>
          目标类型<select class={inputClass} bind:value={mode}>
            <option value="blog">已收录博客</option><option value="url">自定义地址</option>
          </select>
        </label>
      {/if}
      <label class={fieldClass}>
        请求配置<select class={inputClass} required bind:value={config}>
          {#each configs as c (c.id)}<option value={c.id}>
              {c.name} · 检测 {c.parameters.timeout_seconds} 秒 · 传输余量 {c.parameters
                .transport_allowance_seconds} 秒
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
            HTTP(S) 地址<input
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
      disabled={submitted ||
        busy ||
        loading ||
        !config ||
        (mode === 'blog' ? !selected : !url.trim())}
    >
      {busy ? '请求中…' : '发送试请求'}
    </button>
    {#if error}<p role="alert" class="text-danger-fg">{error}</p>{/if}
  </form>
{/if}
