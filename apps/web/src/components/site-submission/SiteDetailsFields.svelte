<script lang="ts">
  import type { Snippet } from 'svelte';

  interface Props {
    name: string;
    url: string;
    summary: string;
    addressInput?: HTMLInputElement;
    addressInvalid?: boolean;
    addressReadonly?: boolean;
    addressDescription?: string;
    onAddressInput?: () => void;
    afterAddress?: Snippet;
  }

  let {
    name = $bindable(),
    url = $bindable(),
    summary = $bindable(),
    addressInput = $bindable(),
    addressInvalid,
    addressReadonly = false,
    addressDescription,
    onAddressInput,
    afterAddress,
  }: Props = $props();
</script>

<label class="grid min-w-0 gap-2 text-sm">
  站点名称
  <input
    class="min-h-11 min-w-0 rounded-sm border border-line-strong bg-surface px-3"
    bind:value={name}
    name="name"
    required
    data-max-bytes="160"
    aria-describedby="submission-name-help"
  /><span id="submission-name-help" class="text-xs/normal font-normal text-fg-muted">
    必填，最多 160 字节。
  </span>
</label>
<label class="grid min-w-0 gap-2 text-sm">
  主页地址
  <input
    class="min-h-11 min-w-0 rounded-sm border border-line-strong bg-surface px-3"
    bind:this={addressInput}
    bind:value={url}
    readonly={addressReadonly}
    name="url"
    inputmode="url"
    autocomplete="url"
    required
    data-validation="http-url"
    aria-invalid={addressInvalid}
    aria-describedby={addressDescription}
    oninput={onAddressInput}
  />
</label>
{@render afterAddress?.()}
<label class="grid min-w-0 gap-2 text-sm">
  站点简介
  <textarea
    class="min-h-28 min-w-0 rounded-sm border border-line-strong bg-surface p-3"
    bind:value={summary}
    name="summary"
    data-max-bytes="2000"
    aria-describedby="submission-summary-help"></textarea><span
    id="submission-summary-help"
    class="text-xs/normal font-normal text-fg-muted"
  >
    选填，最多 2000 字节，中文和表情占多个字节。
  </span>
</label>
