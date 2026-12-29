<script lang="ts">
  import { tick } from 'svelte';

  import type { AnnotationDraft } from '@/application/site-annotation/annotation-draft';
  import {
    type FriendChoice,
    friendHost,
    friendMessages,
    stageFriend,
  } from '@/application/site-annotation/annotation-friends';
  import { linkStatusLabels } from '@/application/site-annotation/annotation-view';

  import { buttonClass, inputClass, linkClass, sectionClass } from './annotation.styles';
  import AnnotationEndpoint from './AnnotationEndpoint.svelte';
  import FriendPicker from './FriendPicker.svelte';
  let {
    draft = $bindable(),
    allocateKey,
    shortId,
    canAdmit,
    onAdmit,
    onPreview,
  }: {
    draft: AnnotationDraft;
    allocateKey: () => number;
    shortId: string;
    canAdmit: boolean;
    onAdmit: (url: string, key: number) => void;
    onPreview: (url: string) => void;
  } = $props();
  let picker: FriendPicker;
  let filterText = $state('');
  const groups = ['全部', '已收录', '外部', '异常'] as const;
  let group = $state<(typeof groups)[number]>('全部');
  let expanded = $state(false);
  const issues = $derived(draft.outgoing.filter((row) => row.issue));
  const filtered = $derived.by(() => {
    const term = filterText.trim().toLowerCase();
    return draft.outgoing.filter((row) => {
      if (group === '已收录' && !row.target_site) return false;
      if (group === '外部' && row.target_site) return false;
      if (
        group === '异常' &&
        !row.issue &&
        !row.target_site?.blocker &&
        row.link_status === 'ACTIVE'
      )
        return false;
      return [row.target_url, row.target_site?.name, row.target_site?.short_id].some((value) =>
        value?.toLowerCase().includes(term),
      );
    });
  });
  export async function reveal(key: number) {
    filterText = '';
    group = '全部';
    expanded = true;
    await tick();
    document.getElementById('outgoing-' + key)?.focus();
  }
  function select(choice: FriendChoice, editing: number | null) {
    const key = editing ?? allocateKey();
    if (choice.kind === 'admit') {
      onAdmit(choice.url, key);
      return;
    }
    stageFriend(draft, key, choice.url, choice.site);
    filterText = '';
    group = '全部';
    if (editing !== null) void reveal(key);
  }
</script>

<section class={sectionClass} aria-labelledby="annotation-outgoing">
  <div class="flex flex-wrap items-baseline justify-between gap-2">
    <h2 id="annotation-outgoing" class="text-lg font-semibold">
      友链 <span class="text-sm font-normal text-fg-muted">共 {draft.outgoing.length} 条</span>
    </h2>
    {#if filtered.length > 8}<button
        class={buttonClass}
        type="button"
        onclick={() => (expanded = !expanded)}
      >
        {expanded ? '收起列表' : '展开全部'}
      </button>{/if}
  </div>
  <FriendPicker bind:this={picker} {draft} {shortId} {canAdmit} onSelect={select} />
  {#if issues.length}
    <p role="alert" class="text-sm text-danger-fg">
      有 {issues.length} 条友链未通过校验，请修改或移除后保存。
    </p>
  {/if}
  {#if draft.outgoing.length}
    <div class="flex flex-wrap items-center gap-2 border-t border-line pt-4">
      <select
        class="min-h-11 rounded-md border border-line-strong bg-surface px-3 text-sm sm:min-h-10"
        aria-label="按友链状态筛选"
        bind:value={group}
      >
        {#each groups as item (item)}<option>{item}</option>{/each}
      </select>
      <input
        class={`${inputClass} flex-1`}
        type="search"
        aria-label="筛选已有友链"
        placeholder="筛选已有友链"
        bind:value={filterText}
        onkeydown={(event) => {
          if (event.key === 'Enter') event.preventDefault();
        }}
      />
    </div>
  {/if}
  {#if !filtered.length}
    <p class="text-sm text-fg-muted">{draft.outgoing.length ? '没有匹配的友链。' : '暂无友链。'}</p>
  {:else}
    <ul
      class:max-h-96={!expanded && filtered.length > 8}
      class:overflow-y-auto={!expanded && filtered.length > 8}
      class="grid min-w-0 gap-3 p-1"
    >
      {#each filtered as row (row.key)}
        {@const url = row.target_url}
        {@const host = friendHost(url)}
        {@const active = row.link_status === 'ACTIVE'}
        {@const issue = row.issue ?? row.target_site?.blocker}
        <li
          id={'outgoing-' + row.key}
          tabindex="-1"
          aria-describedby={issue ? 'issue-' + row.key : undefined}
          class="grid min-w-0 gap-2 rounded-md border border-line p-3 focus:outline-2 focus:outline-primary"
          class:border-danger={Boolean(row.issue)}
        >
          <AnnotationEndpoint site={row.target_site ?? null} host={host || url} {url} />
          {#if issue}<p id={'issue-' + row.key} class="text-sm text-danger-fg">
              {friendMessages[issue]}{#if !row.issue && issue === 'pending_delete'}
                现有友链可保留或移除。{/if}
            </p>{/if}
          <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
            <button
              type="button"
              class={buttonClass}
              aria-pressed={active}
              disabled={Boolean(row.target_site?.blocker)}
              onclick={() => (row.link_status = active ? 'INACTIVE' : 'ACTIVE')}
            >
              {linkStatusLabels[row.link_status]}
            </button>
            {#if host}
              <button type="button" class={linkClass} onclick={() => onPreview(url)}>
                右窗预览
              </button>
              <a class={linkClass} href={url} target="_blank" rel="noopener noreferrer">
                新标签页 ↗
              </a>
            {/if}
            <button type="button" class={linkClass} onclick={() => picker.edit(row.key, url)}>
              {row.target_site ? '编辑' : '编辑或收录'}
            </button>
            <button
              type="button"
              class="ml-auto min-h-11 text-sm font-medium text-danger-fg hover:underline sm:min-h-10"
              aria-label={'移除友链 ' + url}
              onclick={() => {
                picker.reset();
                draft.outgoing = draft.outgoing.filter((link) => link.key !== row.key);
              }}
            >
              移除
            </button>
          </div>
        </li>
      {/each}
    </ul>
  {/if}
</section>
