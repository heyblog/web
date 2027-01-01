<script lang="ts">
  import { untrack } from 'svelte';

  import type { RequestConfig, ScheduleInput } from '@/api/task-center/configuration.types';
  import { applyRequestConfig } from '@/application/task-center/model';
  import { retrySummary } from '@/application/task-center/retry';
  import { utf8Length } from '@/shared/text-length';

  import MonitorOptions from './MonitorOptions.svelte';
  import SitePicker from './SitePicker.svelte';
  import { buttonClass, fieldClass, inputClass, primaryClass } from './styles';
  let {
    initial,
    siteNames,
    configs,
    busy,
    manual = false,
    onsave,
    cancelHref,
    ondirty,
  }: {
    initial: ScheduleInput;
    siteNames: Record<string, string>;
    configs: readonly RequestConfig[];
    busy: boolean;
    manual?: boolean;
    onsave: (value: ScheduleInput) => Promise<void>;
    cancelHref: string;
    ondirty: () => void;
  } = $props();
  let draft = $state(untrack(() => $state.snapshot(initial)));
  let known = $state(untrack(() => ({ ...siteNames })));
  let error = $state('');
  const choices = $derived(
    configs.filter((c) => c.purpose === draft.kind && c.enabled && !c.archived),
  );
  const config = $derived(choices.find((c) => c.id === draft.configuration.request_config_id));
  async function submit(event: SubmitEvent) {
    event.preventDefault();
    error = '';
    if (!manual && (!draft.name.trim() || utf8Length(draft.name) > 120)) {
      error = '名称不能为空，且不能超过 120 字节。';
      return;
    }
    if (!config) {
      error = '请选择已启用的请求配置。';
      return;
    }
    if (draft.configuration.scope === 'selected' && !draft.configuration.site_ids.length) {
      error = '请至少选择一个博客。';
      return;
    }
    await onsave({
      ...draft,
      enabled: Boolean(initial.revision && !initial.archived && draft.enabled),
      configuration: {
        ...applyRequestConfig(draft.configuration, config),
        force_dual: draft.kind === 'monitor' && draft.configuration.force_dual,
        exclude_sample: draft.kind === 'monitor' && draft.configuration.exclude_sample,
        site_ids: draft.configuration.scope === 'selected' ? draft.configuration.site_ids : [],
      },
    });
  }
</script>

<form class="grid min-w-0 gap-6" onsubmit={submit} oninput={ondirty}>
  <fieldset disabled={busy} class="grid min-w-0 gap-5 sm:grid-cols-2">
    {#if !manual}
      <label class={fieldClass}>
        名称<input class={inputClass} maxlength="120" required bind:value={draft.name} />
      </label>
    {/if}
    <label class={fieldClass}>
      任务类型<select class={inputClass} bind:value={draft.kind}>
        <option value="monitor">站点检测</option><option value="rss">RSS 抓取</option>
      </select>
    </label>
    <label class={fieldClass}>
      请求配置<select
        class={inputClass}
        required
        bind:value={draft.configuration.request_config_id}
      >
        <option value="" disabled>请选择</option>
        {#each choices as config (config.id)}<option value={config.id}>
            {config.name}
          </option>{/each}
      </select>
    </label>
    {#if config}
      <p class="text-sm text-fg-muted sm:col-span-2" aria-live="polite">
        {retrySummary(config.parameters)}
      </p>
    {:else if !choices.length}
      <p class="text-sm text-warning-fg sm:col-span-2">
        当前任务类型没有可用配置。请先<a
          href="/tasks/configs"
          class="text-tint-fg underline underline-offset-4"
        >
          启用请求配置
        </a>。
      </p>
    {/if}
    {#if !manual}
      <label class={fieldClass}>
        调度方式<select class={inputClass} bind:value={draft.configuration.mode}>
          <option value="interval">固定间隔</option><option value="cron">Cron</option>
        </select>
      </label>
      {#if draft.configuration.mode === 'interval'}
        <label class={fieldClass}>
          执行间隔（秒）<input
            class={inputClass}
            type="number"
            min="60"
            max="2678400"
            required
            bind:value={draft.configuration.interval_seconds}
          />
        </label>
      {:else}
        <label class={fieldClass}>
          Cron（分 时 日 月 周）<input
            class={inputClass}
            required
            bind:value={draft.configuration.cron}
          />
        </label>
      {/if}
      <label class={fieldClass}>
        时区<input class={inputClass} required bind:value={draft.configuration.timezone} />
      </label>
    {/if}
    <label class={fieldClass}>
      目标范围<select class={inputClass} bind:value={draft.configuration.scope}>
        <option value="all">
          {draft.configuration.include_hidden ? '全部可见和隐藏博客' : '全部可见博客'}
        </option><option value="selected">指定博客</option>
      </select>
    </label>
    <label class="flex min-h-11 items-center gap-3 text-sm">
      <input
        type="checkbox"
        bind:checked={draft.configuration.include_hidden}
      />包含隐藏博客（不含已下架）
    </label>
    {#if draft.configuration.scope === 'selected'}
      <div class="grid gap-2 sm:col-span-2">
        {#key draft.configuration.include_hidden}
          <SitePicker
            includeHidden={draft.configuration.include_hidden}
            bind:known
            bind:ids={draft.configuration.site_ids}
            {ondirty}
          />
        {/key}
        <p class="text-sm text-fg-muted">运行时将跳过不在上述范围内的博客。</p>
      </div>
    {/if}
    {#if draft.kind === 'monitor'}<MonitorOptions bind:options={draft.configuration} />{/if}
    {#if draft.kind === 'rss'}
      <label class={fieldClass}>
        订阅源范围<select class={inputClass} bind:value={draft.configuration.feed_mode}>
          <option value="default">默认订阅源</option><option value="all">全部启用订阅源</option>
        </select>
      </label>
    {/if}
    <label class={fieldClass}>
      并发数<input
        class={inputClass}
        type="number"
        min="1"
        max="16"
        required
        bind:value={draft.configuration.concurrency}
      />
    </label>
    <label class={fieldClass}>
      运行时限（秒）<input
        class={inputClass}
        type="number"
        min="60"
        max="604800"
        required
        bind:value={draft.configuration.run_timeout_seconds}
      />
    </label>
    {#if !manual && !initial.revision}
      <p class="text-sm text-fg-muted">保存后需手动启用调度。</p>
    {:else if !manual && !initial.archived}
      <label class="flex min-h-11 items-center gap-3 text-sm">
        <input type="checkbox" bind:checked={draft.enabled} />启用调度
      </label>
    {/if}
  </fieldset>
  {#if error}<p class="text-sm text-danger-fg" role="alert">{error}</p>{/if}
  <div class="flex flex-wrap justify-end gap-3">
    <a class={buttonClass} href={cancelHref}>取消</a>
    <button class={primaryClass} disabled={busy} aria-busy={busy}>
      {manual ? '创建任务' : '保存调度'}
    </button>
  </div>
</form>
