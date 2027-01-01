<script lang="ts">
  import type { TaskSite } from '@/api/task-center/edge.types';
  import { taskAPI } from '@/api/task-center/task-center.browser';
  import type { Page } from '@/api/task-center/tasks.types';

  import Pagination from './Pagination.svelte';
  import { buttonClass, fieldClass, inputClass } from './styles';

  let {
    includeHidden,
    known = $bindable({}),
    ids = $bindable([]),
    onpick,
    ondirty,
    selected,
  }: {
    includeHidden: boolean;
    known?: Record<string, string>;
    ids?: string[];
    ondirty?: () => void;
    onpick?: (site: TaskSite) => void;
    selected?: TaskSite | null;
  } = $props();
  let search = $state('');
  let page = $state(1);
  let result = $state.raw<Page<TaskSite> | null>(null);
  let failed = $state(false);
  let retry = $state(0);

  $effect(() => {
    const q = search.trim(),
      hidden = includeHidden,
      number = page;
    void retry;
    let stale = false;
    failed = false;
    result = null;
    const timer = setTimeout(() => {
      void taskAPI
        .sites(q, hidden, number)
        .then((data) => {
          if (stale) return;
          result = data;
          for (const item of data.items) known[item.id] = item.name;
        })
        .catch(() => {
          if (!stale) failed = true;
        });
    }, 250);
    return () => {
      stale = true;
      clearTimeout(timer);
    };
  });
  function toggle(item: TaskSite) {
    ondirty?.();
    if (onpick) onpick(item);
    else ids = ids.includes(item.id) ? ids.filter((id) => id !== item.id) : [...ids, item.id];
  }
</script>

<div class="grid gap-3 text-sm">
  <label class={fieldClass}>
    搜索博客<input
      type="search"
      maxlength="120"
      class={inputClass}
      placeholder="名称、域名或站点短 ID"
      bind:value={search}
      oninput={() => {
        page = 1;
      }}
      onkeydown={(e) => {
        if (e.key === 'Enter') e.preventDefault();
      }}
    />
  </label>
  {#if !onpick && ids.length}
    <div class="flex flex-wrap items-center gap-2">
      已选 {ids.length} 个
      {#each ids as id (id)}
        <button
          class="{buttonClass} wrap-anywhere"
          type="button"
          onclick={() => {
            ondirty?.();
            ids = ids.filter((x) => x !== id);
          }}
        >
          移除 {known[id] || '不可用的博客'}
        </button>
      {/each}
    </div>
  {:else if selected}<p class="break-all">已选：{selected.name} · {selected.address}</p>{/if}
  {#if failed}<p role="alert">
      博客列表加载失败。 <button class={buttonClass} type="button" onclick={() => retry++}>
        重试
      </button>
    </p>
  {:else if result}
    {#each result.items as item (item.id)}
      <div class="flex flex-wrap items-center justify-between gap-2 border-b border-line pb-2">
        <p class="break-all">
          {item.name} · {item.short_id}{item.visibility === 'HIDDEN' ? ' · 隐藏' : ''}<br /><span
            class="text-fg-muted"
          >
            {item.address}
          </span>
        </p>
        <button
          class={buttonClass}
          type="button"
          aria-pressed={onpick ? selected?.id === item.id : ids.includes(item.id)}
          onclick={() => toggle(item)}
        >
          {onpick
            ? selected?.id === item.id
              ? '已选'
              : '选择'
            : ids.includes(item.id)
              ? '取消选择'
              : '选择'}
        </button>
      </div>
    {:else}<p>未找到符合条件的博客。</p>{/each}
    <Pagination
      page={result.page}
      pageSize={result.page_size}
      total={result.total}
      onchange={(p) => {
        page = p;
      }}
    />
  {:else}<p role="status">正在加载博客…</p>{/if}
</div>
