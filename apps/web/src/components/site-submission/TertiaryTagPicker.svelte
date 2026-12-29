<script lang="ts">
  import { IconPlus, IconSearch, IconX } from '@tabler/icons-svelte';
  import { tick } from 'svelte';

  import type { Option } from '@/api/site-submission/site-submission.types';
  import type { SelectedTag } from '@/application/site-submission/site-submission.browser';
  import { nextDraftID } from '@/application/site-submission/site-submission.draft-id.browser';
  import {
    matchingTagOptions,
    removeTag,
    selectTertiaryTag,
    tagOptionKey,
    tagSelectionReason,
    tertiaryTagOptions,
  } from '@/application/site-submission/site-submission.tags.browser';

  interface Props {
    tags: SelectedTag[];
    options: readonly Option[];
    allowDescription?: boolean;
    allowCustom?: boolean;
    unavailable?: boolean;
    reserved?: readonly Option[];
  }

  let {
    tags = $bindable(),
    options,
    allowDescription = false,
    allowCustom = true,
    unavailable = false,
    reserved = [],
  }: Props = $props();
  const form = {
    get tags() {
      return tags;
    },
    set tags(value) {
      tags = value;
    },
  };
  const pickerID = $props.id();
  let query = $state('');
  let open = $state(false);
  let activeIndex = $state(0);
  let picker: HTMLElement;
  const selected = $derived(form.tags.filter((tag) => tag.role === 'TERTIARY'));
  const filtered = $derived(
    matchingTagOptions(
      query,
      tertiaryTagOptions(
        options.filter((option) => !isReserved(option)),
        form.tags,
      ),
    ),
  );
  const isReserved = (option: Option) => reserved.some((tag) => tag.id === option.id);
  const normalizedQuery = $derived(query.trim().toLowerCase());
  const canSuggest = $derived(
    allowCustom &&
      selected.length < 20 &&
      normalizedQuery.length > 0 &&
      Array.from(query.trim()).length <= 120 &&
      ![...options, ...reserved].some(
        (option) => option.name.trim().toLowerCase() === normalizedQuery,
      ) &&
      !form.tags.some((tag) => tag.name.trim().toLowerCase() === normalizedQuery),
  );

  const optionCount = $derived(filtered.length + Number(canSuggest));
  const activeOptionID = $derived(
    activeIndex < filtered.length
      ? filtered[activeIndex]
        ? `${pickerID}-option-${tagOptionKey(filtered[activeIndex])}`
        : undefined
      : canSuggest
        ? `${pickerID}-custom`
        : undefined,
  );

  function choose(option: Option): void {
    if (tagSelectionReason(option, form.tags) || selected.length >= 20) return;
    selectTertiaryTag(form, option);
    query = '';
    activeIndex = 0;
  }

  function chooseCustom(): void {
    if (!canSuggest) return;
    selectTertiaryTag(form, {
      id: nextDraftID('tag'),
      name: query.trim(),
      level: 3,
      is_custom: true,
    });
    query = '';
    activeIndex = 0;
  }

  async function keydown(event: KeyboardEvent): Promise<void> {
    if (event.isComposing) return;
    if (event.key === 'Escape') {
      open = false;
      return;
    }
    if (
      event.key === 'ArrowDown' ||
      event.key === 'ArrowUp' ||
      (open && (event.key === 'Home' || event.key === 'End'))
    ) {
      event.preventDefault();
      const lastIndex = Math.max(optionCount - 1, 0);
      if (event.key === 'Home') activeIndex = 0;
      else if (event.key === 'End') activeIndex = lastIndex;
      else if (!open) activeIndex = event.key === 'ArrowDown' ? 0 : lastIndex;
      else
        activeIndex = Math.max(
          0,
          Math.min(activeIndex + (event.key === 'ArrowDown' ? 1 : -1), lastIndex),
        );
      open = true;
      await tick();
      if (activeOptionID)
        document.getElementById(activeOptionID)?.scrollIntoView({ block: 'nearest' });
      return;
    }
    if (event.key !== 'Enter' || !open) return;
    event.preventDefault();
    const option = filtered[activeIndex];
    if (option) choose(option);
    else chooseCustom();
  }

  function closeOutside(event: Event): void {
    if (event.target instanceof Node && !picker.contains(event.target)) open = false;
  }
</script>

<svelte:document onclick={closeOutside} onfocusin={closeOutside} />

<div data-field-group="tags" class="grid min-w-0 gap-3" bind:this={picker}>
  <div class="flex flex-wrap items-end justify-between gap-3">
    <div>
      <h3 class="text-sm font-semibold">三级标签</h3>
      <p class="mt-1 text-xs text-fg-muted">
        {allowCustom ? '可多选，也可输入新标签。' : '可选择多个已有标签。'}
      </p>
    </div>
    <span class="shrink-0 font-mono text-xs text-fg-muted">{selected.length} / 20</span>
  </div>

  <div class="relative min-w-0">
    <label class="sr-only" for={`${pickerID}-search`}>
      {allowCustom ? '搜索或新增三级标签' : '搜索三级标签'}
    </label>
    <IconSearch
      class="pointer-events-none absolute top-3.5 left-3 text-fg-muted sm:top-3"
      size={18}
      aria-hidden="true"
    />
    <input
      id={`${pickerID}-search`}
      class="min-h-11 w-full min-w-0 rounded-md border border-line-strong bg-surface pr-3 pl-10 sm:min-h-10"
      bind:value={query}
      role="combobox"
      aria-expanded={open}
      aria-controls={`${pickerID}-options`}
      aria-autocomplete="list"
      aria-activedescendant={open ? activeOptionID : undefined}
      disabled={unavailable}
      autocomplete="off"
      maxlength="240"
      placeholder={allowCustom ? '搜索或输入新标签' : '搜索已有标签'}
      onfocus={() => (open = true)}
      oninput={() => {
        open = true;
        activeIndex = 0;
      }}
      onkeydown={keydown}
    />
    {#if open}
      <div
        id={`${pickerID}-options`}
        class="absolute z-20 mt-1 max-h-72 w-full min-w-0 overflow-y-auto overscroll-contain rounded-md border border-line bg-surface p-1 shadow-sm"
        role="listbox"
        aria-label="可选三级标签"
        aria-multiselectable="true"
      >
        {#each filtered as option, index (tagOptionKey(option))}
          <button
            id={`${pickerID}-option-${tagOptionKey(option)}`}
            class="flex min-h-11 w-full min-w-0 items-center gap-2 rounded-sm px-3 text-left text-sm hover:bg-subtle focus-visible:bg-subtle disabled:cursor-not-allowed disabled:opacity-50 sm:min-h-10"
            class:bg-subtle={index === activeIndex}
            type="button"
            role="option"
            aria-selected={Boolean(tagSelectionReason(option, form.tags))}
            tabindex="-1"
            disabled={selected.length >= 20 || Boolean(tagSelectionReason(option, form.tags))}
            onmousedown={(event) => event.preventDefault()}
            onmouseenter={() => (activeIndex = index)}
            onclick={() => choose(option)}
          >
            <span class="min-w-0 flex-1 wrap-anywhere">{option.name}</span>
            {#if tagSelectionReason(option, form.tags)}<span class="shrink-0 text-xs">
                已选择
              </span>{/if}
          </button>
        {/each}
        {#if canSuggest}
          <button
            id={`${pickerID}-custom`}
            type="button"
            class="flex min-h-11 w-full min-w-0 items-center gap-2 rounded-sm px-3 text-left text-sm text-tint-fg hover:bg-tint sm:min-h-10"
            role="option"
            tabindex="-1"
            aria-selected="false"
            class:bg-tint={activeIndex === filtered.length}
            onmousedown={(event) => event.preventDefault()}
            onmouseenter={() => (activeIndex = filtered.length)}
            onclick={chooseCustom}
          >
            <IconPlus class="shrink-0" size={16} aria-hidden="true" />
            <span class="min-w-0 wrap-anywhere">新增“{query.trim()}”</span>
          </button>
        {/if}
        {#if filtered.length === 0 && !canSuggest}
          <p class="p-3 text-sm text-fg-muted">
            {selected.length >= 20 ? '已达到 20 个三级标签上限' : '没有可选标签'}
          </p>
        {/if}
      </div>
    {/if}
  </div>

  {#if selected.length > 0}
    <div
      class="flex max-h-36 min-w-0 flex-wrap gap-2 overflow-y-auto rounded-md border border-line bg-subtle p-2"
      role="group"
      aria-label="已选三级标签"
    >
      {#each selected as tag (tag.id)}
        <span
          class="inline-flex min-h-11 max-w-full items-center rounded-sm bg-tint pl-2.5 text-sm text-tint-fg sm:min-h-10"
        >
          <span class="min-w-0 wrap-anywhere">{tag.name}</span>
          <button
            class="inline-flex size-11 shrink-0 items-center justify-center rounded-sm hover:bg-primary/10 sm:size-10"
            type="button"
            aria-label={`移除三级标签：${tag.name}`}
            onclick={() => removeTag(form, tag.id)}
          >
            <IconX size={14} aria-hidden="true" />
          </button>
        </span>
      {/each}
    </div>
  {/if}
  {#if allowDescription}
    {#each selected.filter((tag) => tag.suggestedName) as tag (tag.id)}
      <label class="grid min-w-0 gap-2 text-sm">
        <span class="wrap-anywhere">“{tag.name}”的说明（选填）</span>
        <textarea
          class="min-w-0 rounded-md border border-line-strong bg-surface p-3"
          rows={2}
          maxlength={2000}
          bind:value={tag.description}></textarea>
      </label>
    {/each}
  {/if}
</div>
