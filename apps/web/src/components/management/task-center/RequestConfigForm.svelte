<script lang="ts">
  import { untrack } from 'svelte';

  import { type RequestConfigInput, retryParameters } from '@/api/task-center/configuration.types';
  import { retryPreview } from '@/application/task-center/retry';
  import { utf8Length } from '@/shared/text-length';

  import { buttonClass, fieldClass, inputClass, primaryClass } from './styles';
  let {
    initial,
    busy,
    protectedConfig,
    onsave,
    cancelHref,
    ondirty,
  }: {
    initial: RequestConfigInput;
    busy: boolean;
    protectedConfig: boolean;
    onsave: (value: RequestConfigInput) => Promise<void>;
    cancelHref: string;
    ondirty: () => void;
  } = $props();
  let draft = $state(untrack(() => $state.snapshot(initial)));
  let headers = $state(
    untrack(() =>
      Object.entries(initial.parameters.headers)
        .map(([key, value]) => `${key}: ${value}`)
        .join('\n'),
    ),
  );
  const preview = $derived(retryPreview(draft.parameters));
  const invalidLimit = $derived(
    draft.parameters.retry_max_delay_ms < draft.parameters.retry_base_delay_ms,
  );
  const id = $props.id();
  let error = $state('');
  async function submit(event: SubmitEvent) {
    event.preventDefault();
    error = '';
    if (!draft.name.trim() || utf8Length(draft.name) > 120) {
      error = '名称不能为空，且不能超过 120 字节。';
      return;
    }
    const parsed: Record<string, string> = {};
    for (const line of headers.split('\n').filter((line) => line.trim())) {
      const split = line.indexOf(':');
      const name = line.slice(0, split).trim();
      if (
        split < 1 ||
        !line.slice(split + 1).trim() ||
        Object.keys(parsed).some((key) => key.toLowerCase() === name.toLowerCase())
      ) {
        error = '请求头须按每行「名称: 值」填写，名称不能重复。';
        return;
      }
      if (/^(?:user-agent|x-heyblog-.*)$/iu.test(name)) {
        error = 'User-Agent 和 HeyBlog 请求头由系统生成，请移除自定义值。';
        return;
      }
      parsed[name] = line.slice(split + 1).trim();
    }
    if (Object.keys(parsed).length > 16) {
      error = '请求头最多 16 项。';
      return;
    }
    // Hidden fields can contain incomplete edits. Keep their last valid values.
    const policy = retryParameters(
      draft.parameters.retries
        ? {
            ...draft.parameters,
            backoff_factor:
              draft.parameters.retry_strategy === 'fixed'
                ? initial.parameters.backoff_factor
                : draft.parameters.backoff_factor,
          }
        : initial.parameters,
    );
    await onsave({ ...draft, parameters: { ...draft.parameters, ...policy, headers: parsed } });
  }
</script>

<form class="grid min-w-0 gap-6" onsubmit={submit} oninput={ondirty}>
  <fieldset class="grid min-w-0 gap-5 sm:grid-cols-2" disabled={busy}>
    <label class={fieldClass}>
      名称<input class={inputClass} required maxlength="120" bind:value={draft.name} />
    </label>
    <label class={fieldClass}>
      用途<select class={inputClass} disabled={protectedConfig} bind:value={draft.purpose}>
        <option value="monitor">站点检测</option><option value="rss">RSS 抓取</option><option
          value="verification"
        >
          HTTP 认证
        </option>
      </select>
    </label>
    <p class="text-sm text-fg-muted sm:col-span-2">
      系统根据用途和平台自动生成 User-Agent 和请求签名。{#if protectedConfig}如需更改用途或停用，请先替换默认配置。{/if}
    </p>
    <label class={`${fieldClass} sm:col-span-2`}>
      请求头（每行「名称: 值」）<textarea class={`${inputClass} py-3`} rows="3" bind:value={headers}
      ></textarea>
    </label>
    <label class={fieldClass}>
      检测时限（秒）<input
        class={inputClass}
        type="number"
        min="1"
        max="60"
        required
        bind:value={draft.parameters.timeout_seconds}
      />
    </label>
    <label class={fieldClass}>
      平台传输余量（秒）<input
        class={inputClass}
        type="number"
        min="1"
        max="15"
        required
        bind:value={draft.parameters.transport_allowance_seconds}
      />
    </label>
    <p class="text-sm text-fg-muted sm:col-span-2">
      单次平台请求最多等待 {(draft.parameters.timeout_seconds || 0) +
        (draft.parameters.transport_allowance_seconds || 0)} 秒，另计重试间隔和限流等待。{#if draft.purpose === 'verification'}正式
        HTTP 认证的检测时限最多为 8 秒。{/if}{#if draft.purpose === 'monitor'}网络异常和异常响应码共用重试次数。遇到安全验证页或送达情况不明时停止重试。{/if}
    </p>
    <label class={fieldClass}>
      请求间隔（毫秒）<input
        class={inputClass}
        type="number"
        min="0"
        max="60000"
        required
        bind:value={draft.parameters.interval_ms}
      />
      {#if draft.purpose === 'monitor'}
        <span class="text-sm text-fg-muted">
          间隔仅适用于首次请求和重试。重定向时仍遵守站点和平台的限流要求。
        </span>
      {/if}
    </label>
    <label class={fieldClass}>
      自动重试<select class={inputClass} bind:value={draft.parameters.retries}>
        <option value={0}>关闭</option>{#each [1, 2, 3, 4, 5] as count (count)}<option
            value={count}
          >
            {count} 次
          </option>{/each}
      </select>
    </label>
    <label class={fieldClass}>
      最大重定向<input
        class={inputClass}
        type="number"
        min="0"
        max="3"
        required
        bind:value={draft.parameters.max_redirects}
      />
    </label>
    {#if draft.parameters.retries}
      <details class="min-w-0 rounded-md border border-line sm:col-span-2">
        <summary class="min-h-11 cursor-pointer px-4 py-3 text-sm font-medium">
          高级重试设置
        </summary>
        <div class="grid min-w-0 items-start gap-4 px-4 pb-4 sm:grid-cols-2">
          <label class={fieldClass}>
            重试策略
            <select class={inputClass} bind:value={draft.parameters.retry_strategy}>
              <option value="exponential">指数退避</option>
              <option value="fixed">固定间隔</option>
            </select>
          </label>
          {#if draft.parameters.retry_strategy === 'exponential'}
            <label class={fieldClass}>
              退避倍数
              <input
                class={inputClass}
                type="number"
                min="1"
                max="5"
                required
                bind:value={draft.parameters.backoff_factor}
              />
            </label>
          {/if}
          <label class={fieldClass}>
            {draft.parameters.retry_strategy === 'fixed' ? '固定等待' : '初始等待'}（毫秒）
            <input
              class={inputClass}
              type="number"
              min="0"
              max="60000"
              required
              bind:value={draft.parameters.retry_base_delay_ms}
            />
          </label>
          <label class={fieldClass}>
            最大等待（毫秒）
            <input
              class={inputClass}
              type="number"
              min={draft.parameters.retry_base_delay_ms ?? 0}
              max="60000"
              required
              bind:value={draft.parameters.retry_max_delay_ms}
              aria-invalid={invalidLimit}
              aria-describedby={invalidLimit ? id + '-limit' : undefined}
            />
            {#if invalidLimit}
              <span id={id + '-limit'} class="text-xs text-danger-fg">
                最大等待时间不能小于首次重试的等待时间。
              </span>
            {/if}
          </label>
          <label class={fieldClass}>
            随机抖动（0–50%）
            <input
              class={inputClass}
              type="number"
              min="0"
              max="50"
              required
              bind:value={draft.parameters.jitter_ratio}
            />
          </label>
          <p role="status" class="self-end text-sm text-fg-muted sm:col-span-2">
            {#if preview}预计等待 · {preview}{/if}
          </p>
        </div>
      </details>
    {/if}
    <label class="flex min-h-11 items-center gap-3 text-sm">
      <input
        type="checkbox"
        disabled={initial.archived || (protectedConfig && initial.enabled)}
        bind:checked={draft.enabled}
      />启用配置
    </label>
  </fieldset>
  {#if error}<p class="text-sm text-danger-fg" role="alert">{error}</p>{/if}
  <div class="flex justify-end gap-3">
    <a class={buttonClass} href={cancelHref}>取消</a>
    <button class={primaryClass} disabled={busy}>保存配置</button>
  </div>
</form>
