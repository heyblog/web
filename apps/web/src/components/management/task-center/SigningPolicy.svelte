<script lang="ts">
  import { untrack } from 'svelte';

  import type { Policy } from '@/api/task-center/signing.types';

  import { buttonClass, fieldClass, inputClass, panelClass } from './styles';

  let {
    policy,
    busy,
    impact,
    dirty = $bindable(),
    onsave,
  }: {
    policy: Policy;
    busy: boolean;
    impact: string;
    dirty: boolean;
    onsave: (value: Policy) => Promise<void>;
  } = $props();
  let draft = $state(untrack(() => ({ ...policy })));
</script>

<form
  class={panelClass}
  oninput={() => {
    dirty = true;
  }}
  onsubmit={(event) => {
    event.preventDefault();
    if (
      policy.enabled &&
      !draft.enabled &&
      !window.confirm('暂停签发后，两个平台的新请求都将受阻。' + impact + '确认暂停？')
    )
      return;
    void onsave(draft);
  }}
>
  <h2 class="text-xl font-semibold">签名策略</h2>
  <fieldset class="grid gap-5 sm:grid-cols-2" disabled={busy}>
    <label class="flex min-h-11 items-center gap-3 text-sm sm:col-span-2">
      <input type="checkbox" bind:checked={draft.enabled} />允许签发请求签名
    </label>
    <label class={fieldClass}>
      自动轮换间隔（1–365 天）<input
        class={inputClass}
        type="number"
        min="1"
        max="365"
        required
        bind:value={draft.rotation_days}
      />
    </label>
    <label class={fieldClass}>
      签名有效期（60–300 秒）<input
        class={inputClass}
        type="number"
        min="60"
        max="300"
        required
        bind:value={draft.ttl_seconds}
      />
    </label>
  </fieldset>
  <div class="flex flex-wrap gap-3">
    <button class={buttonClass} disabled={busy || !dirty}>保存策略</button>
    {#if dirty}<button
        type="button"
        class={buttonClass}
        disabled={busy}
        onclick={() => {
          draft = { ...policy };
          dirty = false;
        }}
      >
        放弃修改
      </button>{/if}
  </div>
</form>
