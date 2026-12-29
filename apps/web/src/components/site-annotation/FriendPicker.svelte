<script lang="ts">
  import { tick } from 'svelte';

  import { searchFriendTargets } from '@/api/site-annotation/annotation.browser';
  import type { FriendTargets } from '@/api/site-annotation/annotation.types';
  import type { AnnotationDraft } from '@/application/site-annotation/annotation-draft';
  import {
    type FriendChoice,
    friendChoices,
  } from '@/application/site-annotation/annotation-friends';
  import { statusLabels } from '@/application/site-annotation/annotation-view';

  import { buttonClass, inputClass } from './annotation.styles';
  let {
    draft,
    shortId,
    canAdmit,
    onSelect,
  }: {
    draft: AnnotationDraft;
    shortId: string;
    canAdmit: boolean;
    onSelect: (choice: FriendChoice, key: number | null) => void;
  } = $props();
  let query = $state('');
  let editing = $state<number | null>(null);
  let input: HTMLInputElement;
  let results = $state.raw<FriendTargets | null>(null);
  let notice = $state('');
  let active = $state(-1);
  let open = $state(false);
  const choices = $derived(results ? friendChoices(results, draft, editing, canAdmit) : []);
  const expanded = $derived(open && choices.length > 0);
  const original = $derived(draft.outgoing.find((row) => row.key === editing));

  $effect(() => {
    const term = query.trim();
    const source = shortId;
    results = null;
    active = -1;
    notice = '';
    if (!term || !open) return;
    if (/[?#@]/u.test(term)) {
      notice = '请输入不含账号、查询参数或片段的主页地址。';
      return;
    }
    notice = '正在查询…';
    const controller = new AbortController();
    const timer = setTimeout(async () => {
      const response = await searchFriendTargets(source, term, controller.signal);
      if (controller.signal.aborted) return;
      if (response.kind === 'error') {
        notice = '查询失败，请稍后重新搜索。';
        return;
      }
      results = response.data;
      notice = choices.length ? '' : '没有匹配的站点。添加外部友链请输入完整域名或主页地址。';
    }, 250);
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  });
  export function reset() {
    editing = null;
    query = '';
    open = false;
  }
  export function edit(key: number, url: string) {
    editing = key;
    query = url;
    open = true;
    input.focus();
    input.select();
  }
  function choose(choice: FriendChoice) {
    if (choice.disabled) return;
    onSelect(choice, editing);
    reset();
    input.focus();
  }
  function navigate(event: KeyboardEvent) {
    if (event.isComposing) return;
    if (event.key === 'Escape') {
      event.preventDefault();
      reset();
      return;
    }
    if (event.key === 'Enter') {
      event.preventDefault();
      const selected = choices[active];
      if (expanded && selected) choose(selected);
      return;
    }
    if (!['ArrowUp', 'ArrowDown'].includes(event.key)) return;
    event.preventDefault();
    open = true;
    if (!choices.length) return;
    active =
      event.key === 'ArrowUp'
        ? active <= 0
          ? choices.length - 1
          : active - 1
        : (active + 1) % choices.length;
    void tick().then(() =>
      document.getElementById('friend-option-' + active)?.scrollIntoView({ block: 'nearest' }),
    );
  }
</script>

<div class="grid min-w-0 gap-2">
  <label for="friend-query" class="text-sm font-medium wrap-anywhere">
    {original ? '替换友链 · ' + original.target_url : '添加友链'}
  </label>
  <div class="flex gap-2">
    <input
      id="friend-query"
      class={inputClass}
      type="text"
      role="combobox"
      aria-autocomplete="list"
      aria-expanded={expanded}
      aria-controls="friend-results"
      aria-activedescendant={expanded && active >= 0 ? 'friend-option-' + active : undefined}
      placeholder="搜索站名、域名、网址或短 ID"
      maxlength="2048"
      autocomplete="off"
      bind:this={input}
      bind:value={query}
      onfocus={() => (open = true)}
      oninput={() => (open = true)}
      onblur={() => (open = false)}
      onkeydown={navigate}
    />
    {#if editing !== null || query}
      <button
        class={`${buttonClass} shrink-0`}
        type="button"
        onclick={() => {
          reset();
          input.focus();
        }}
      >
        {editing !== null ? '取消替换' : '清空'}
      </button>
    {/if}
  </div>
  <p role="status" class="text-sm text-fg-muted">
    {notice ||
      (expanded
        ? '找到 ' + choices.length + ' 个选项，可用方向键选择，回车确认。'
        : '输入网址可查询收录状态。')}
  </p>
  <ul
    id="friend-results"
    role="listbox"
    aria-label="选择友链目标"
    hidden={!expanded}
    class="max-h-72 divide-y divide-line overflow-y-auto rounded-md border border-line"
  >
    {#each choices as choice, index (choice.kind + choice.url)}
      <li
        role="option"
        id={'friend-option-' + index}
        aria-selected={index === active}
        aria-disabled={Boolean(choice.disabled)}
        class:bg-subtle={index === active}
        class="grid min-h-11 cursor-pointer gap-1 px-3 py-2 text-sm wrap-anywhere hover:bg-subtle aria-disabled:cursor-not-allowed"
        onmousedown={(event) => event.preventDefault()}
        onclick={() => choose(choice)}
        onkeydown={navigate}
      >
        <span class="font-medium">
          {choice.label}
          {#if choice.site}<span class="text-xs text-fg-muted">
              {statusLabels[choice.site.blog_status]} · {choice.site.short_id}
            </span>{/if}
        </span>
        <span class="text-fg-muted">{choice.url}</span>
        {#if choice.disabled}<span class="text-danger-fg">{choice.disabled}</span>
        {:else if choice.kind === 'external'}<span class="text-xs text-fg-muted">
            不创建站点，暂不公开。目标收录后自动关联。
          </span>
        {:else if choice.kind === 'admit'}<span class="text-xs text-fg-muted">
            填写资料并确认后立即公开收录。
          </span>{/if}
      </li>
    {/each}
  </ul>
</div>
