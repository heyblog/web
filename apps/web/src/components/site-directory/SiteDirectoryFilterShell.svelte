<script lang="ts">
  import { IconFilter, IconX } from '@tabler/icons-svelte';
  import { onMount, tick } from 'svelte';

  import type { SiteDirectoryOptions, SiteDirectoryQuery } from '@/api/sites/site-directory.types';
  import {
    clearDirectoryFilters,
    toggleDirectoryFilter,
  } from '@/application/site-directory/site-directory.shared';

  import SiteDirectoryFilters from './SiteDirectoryFilters.svelte';

  type Props = {
    options: SiteDirectoryOptions;
    query: SiteDirectoryQuery;
    onApply: (next: SiteDirectoryQuery) => void;
  };

  let { options, query, onApply }: Props = $props();
  let desktop = $state(false);
  let panel: HTMLDialogElement;
  let trigger: HTMLButtonElement;
  let draft = $state.raw<SiteDirectoryQuery>();
  const current = $derived(draft ?? query);
  const selectedCount = $derived(
    Number(Boolean(current.level1)) +
      Number(Boolean(current.level2)) +
      current.tertiary.length +
      current.warning.length +
      current.technology.length +
      current.access.length +
      Number(current.feed !== 'any'),
  );

  function change(next: SiteDirectoryQuery) {
    if (draft) draft = next;
    else onApply(next);
  }

  function open() {
    draft = query;
    panel.showModal();
  }

  function close(apply = false) {
    const next = draft;
    panel.close();
    draft = undefined;
    if (desktop) {
      panel.open = true;
      panel.focus();
    } else trigger.focus();
    if (apply && next) onApply(next);
  }

  onMount(() => {
    const media = window.matchMedia('(min-width: 64rem)');
    const sync = () => {
      desktop = media.matches;
      // Finish an open modal before switching to live desktop filtering.
      if (draft) return;
      const hadFocus = panel.contains(document.activeElement);
      const triggerFocused = document.activeElement === trigger;
      panel.open = desktop;
      if (!desktop && hadFocus) void tick().then(() => trigger.focus());
      if (desktop && triggerFocused) panel.focus();
    };
    sync();
    media.addEventListener('change', sync);
    return () => media.removeEventListener('change', sync);
  });
</script>

<aside
  data-rail="left"
  aria-label="博客筛选"
  class="min-w-0 md:sticky md:top-20 md:row-span-2 md:max-h-[calc(100dvh-6rem)] md:overflow-y-auto md:overscroll-contain"
>
  <button
    bind:this={trigger}
    hidden={desktop}
    type="button"
    aria-haspopup="dialog"
    onclick={open}
    class="mb-3 flex min-h-11 w-full items-center justify-center gap-2 rounded-md border border-line bg-surface text-sm font-medium"
  >
    <IconFilter size={17} aria-hidden="true" />筛选{selectedCount ? ` (${selectedCount})` : ''}
  </button>
  <dialog
    bind:this={panel}
    data-filter-panel
    aria-label="筛选博客"
    oncancel={(event) => {
      event.preventDefault();
      close();
    }}
  >
    <header class="flex min-h-11 shrink-0 items-center justify-between gap-2 border-b border-line">
      <h2 class="font-semibold">筛选</h2>
      {#if draft}
        <button
          type="button"
          class="inline-flex size-11 items-center justify-center"
          aria-label="关闭筛选"
          onclick={() => close()}
        >
          <IconX aria-hidden="true" size={19} />
        </button>
      {:else if selectedCount}
        <span class="text-sm text-fg-muted">已选 {selectedCount}</span>
      {/if}
    </header>
    <div class="min-h-0 flex-1 overflow-y-auto overscroll-contain py-2">
      <SiteDirectoryFilters
        {options}
        query={current}
        onToggle={(name, value, selected) =>
          change(toggleDirectoryFilter(current, name, value, selected))}
        onClassificationChange={(level1, level2) => change({ ...current, level1, level2 })}
        onFeedChange={(feed) => change({ ...current, feed })}
      />
    </div>
    {#if draft}
      <footer class="flex shrink-0 items-center justify-between gap-3 border-t border-line py-3">
        <button
          type="button"
          class="min-h-11 px-2 text-sm"
          onclick={() => change(clearDirectoryFilters(current))}
        >
          清空筛选
        </button>
        <button
          type="button"
          class="min-h-11 rounded-md bg-primary px-5 text-sm font-semibold text-primary-fg"
          onclick={() => close(true)}
        >
          应用筛选
        </button>
      </footer>
    {/if}
  </dialog>
</aside>

<style>
  [data-filter-panel] {
    position: static;
    width: 100%;
    max-width: none;
    max-height: none;
    margin: 0;
    color: inherit;
    background: transparent;
  }

  [data-filter-panel]:modal {
    position: fixed;
    inset: auto 0 0;
    display: flex;
    flex-direction: column;
    height: 85dvh;
    padding: 0 1rem env(safe-area-inset-bottom);
    background: var(--sem-surface);
    border-radius: var(--radius-md) var(--radius-md) 0 0;
  }

  [data-filter-panel]::backdrop {
    background: var(--sem-overlay);
  }

  @media (width >= 37.5rem) {
    [data-filter-panel]:modal {
      inset: 0 0 0 auto;
      width: 24rem;
      height: 100dvh;
      border-radius: 0;
    }
  }
</style>
