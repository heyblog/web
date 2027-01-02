<script lang="ts">
  import { IconRefresh } from '@tabler/icons-svelte';
  import { onDestroy } from 'svelte';

  import { refreshSiteDirectory } from '@/api/sites/site-directory.browser';
  import { buildSiteDirectorySearchParams } from '@/api/sites/site-directory.params';
  import type {
    SiteDirectoryFilterName,
    SiteDirectoryOptions,
    SiteDirectoryOrder,
    SiteDirectoryQuery,
    SiteDirectorySort,
    SiteDirectoryStatus,
    SiteDirectoryView,
  } from '@/api/sites/site-directory.types';
  import {
    clearDirectoryFilters,
    parseSiteDirectorySearchParams,
    toggleDirectoryFilter,
  } from '@/application/site-directory/site-directory.shared';

  import SiteDirectoryFilterShell from './SiteDirectoryFilterShell.svelte';
  import SiteDirectoryHero from './SiteDirectoryHero.svelte';
  import SiteDirectoryResults from './SiteDirectoryResults.svelte';
  import SiteDirectorySelectedFilters from './SiteDirectorySelectedFilters.svelte';
  import SiteDirectoryToolbar from './SiteDirectoryToolbar.svelte';

  type LoadCause = 'search' | 'filter' | 'status' | 'sort' | 'page' | 'popstate' | 'retry';
  type Props = {
    readonly initialView: SiteDirectoryView;
    readonly options: SiteDirectoryOptions | null;
  };

  let { initialView, options }: Props = $props();
  const readInitialView = (): SiteDirectoryView => initialView;
  let view = $state.raw(readInitialView());
  let query = $state.raw<SiteDirectoryQuery>(readInitialView().query);
  let searchDraft = $state(readInitialView().query.q);
  let pending = $state(false);
  let failed = $state(false);
  let statusMessage = $state('');
  let failedQuery = $state.raw<SiteDirectoryQuery | undefined>();
  let requestController: AbortController | undefined;
  let requestSequence = 0;

  onDestroy(() => requestController?.abort());

  async function load(
    nextQuery: SiteDirectoryQuery,
    cause: LoadCause,
    synchronizeURL = true,
  ): Promise<void> {
    requestController?.abort();
    const controller = new AbortController();
    const sequence = ++requestSequence;
    requestController = controller;
    query = nextQuery;
    pending = true;
    failed = false;
    statusMessage = '正在更新博客列表';
    try {
      const nextView = await refreshSiteDirectory(nextQuery, controller.signal);
      if (sequence !== requestSequence) return;
      view = nextView;
      query = nextView.query;
      failedQuery = undefined;
      if (cause === 'search' || cause === 'popstate') searchDraft = nextView.query.q;
      statusMessage = `已显示 ${nextView.pagination.totalItems} 个博客中的第 ${nextView.pagination.page} 页`;
      if (synchronizeURL) synchronizeQueryURL(nextView.query);
      if (cause === 'page') scrollToResults();
    } catch (error) {
      if (
        sequence !== requestSequence ||
        (error instanceof DOMException && error.name === 'AbortError')
      )
        return;
      if (!(error instanceof Error)) throw error;
      failedQuery = nextQuery;
      query = view.query;
      failed = true;
      statusMessage = '博客列表更新失败';
    } finally {
      if (sequence === requestSequence) {
        pending = false;
        requestController = undefined;
      }
    }
  }

  function synchronizeQueryURL(nextQuery: SiteDirectoryQuery): void {
    const parameters = buildSiteDirectorySearchParams(nextQuery);
    window.history.replaceState(null, '', `${window.location.pathname}?${parameters.toString()}`);
  }

  function scrollToResults(): void {
    document.querySelector('#directory-results-title')?.scrollIntoView({
      behavior: window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth',
      block: 'start',
    });
  }

  function updateQuery(patch: Partial<SiteDirectoryQuery>, cause: LoadCause): void {
    void load(
      { ...query, ...patch, page: cause === 'page' ? (patch.page ?? query.page) : 1 },
      cause,
    );
  }

  function submitSearch(): void {
    const nextSearch = searchDraft.trim();
    if (nextSearch !== query.q) updateQuery({ q: nextSearch }, 'search');
  }

  function removeFilter(
    name: SiteDirectoryFilterName | 'classification' | 'feed',
    value: string,
  ): void {
    if (name === 'feed') {
      updateQuery({ feed: 'any' }, 'filter');
      return;
    }
    if (name === 'classification') {
      updateQuery(value === 'level1' ? { level1: '', level2: '' } : { level2: '' }, 'filter');
      return;
    }
    updateQuery(toggleDirectoryFilter(query, name, value, false), 'filter');
  }

  function clearFilters(): void {
    updateQuery(clearDirectoryFilters(query), 'filter');
  }

  function handlePopState(): void {
    const restoredQuery = parseSiteDirectorySearchParams(
      new URL(window.location.href).searchParams,
    );
    searchDraft = restoredQuery.q;
    void load(restoredQuery, 'popstate', false);
  }
</script>

<svelte:window onpopstate={handlePopState} />

<SiteDirectoryHero
  {searchDraft}
  {pending}
  onSearchInput={(value) => (searchDraft = value)}
  onSearchSubmit={submitSearch}
/>

<div
  data-rail-grid
  class="grid min-w-0 grid-cols-1 items-start gap-x-8 pb-12 md:grid-cols-[15rem_minmax(0,1fr)]"
>
  {#if !options}
    <div
      data-rail="left"
      class="rounded-md border border-l-3 border-line border-l-danger bg-danger-bg p-4 text-sm text-danger-fg md:row-span-2"
      role="alert"
    >
      <p>分类和筛选选项暂时无法加载。</p>
      <a
        class="inline-flex min-h-11 items-center gap-1.5 font-medium underline underline-offset-4 sm:min-h-10"
        href={`/site?${buildSiteDirectorySearchParams(view.query)}`}
        data-astro-prefetch="false"
      >
        <IconRefresh aria-hidden="true" size={16} stroke={1.8} />
        重新加载筛选选项
      </a>
    </div>
  {:else}
    <SiteDirectoryFilterShell {options} {query} onApply={(next) => updateQuery(next, 'filter')} />
  {/if}
  <SiteDirectorySelectedFilters
    options={options ?? { classifications: [], tertiaryTags: [], warnings: [], technologies: [] }}
    {query}
    onRemove={removeFilter}
    onClear={clearFilters}
  />

  <div class="min-w-0 blog-collection">
    <SiteDirectoryToolbar
      {view}
      onStatusChange={(status: SiteDirectoryStatus) => updateQuery({ status }, 'status')}
      onSortChange={(sort: SiteDirectorySort) => updateQuery({ sort }, 'sort')}
      onOrderChange={(order: SiteDirectoryOrder) => updateQuery({ order }, 'sort')}
    />
    {#if failed}
      <div
        class="my-5 flex flex-wrap items-center justify-between gap-3 rounded-md border border-l-3 border-line border-l-danger bg-danger-bg p-4 text-sm text-danger-fg"
        role="alert"
      >
        <span>列表更新失败，当前结果已保留。</span>
        <button
          class="inline-flex min-h-11 items-center gap-1.5 rounded-md px-3 font-medium hover:bg-danger-fg/10 sm:min-h-10"
          type="button"
          onclick={() => void load(failedQuery ?? query, 'retry')}
        >
          <IconRefresh aria-hidden="true" size={16} stroke={1.8} />
          重试
        </button>
      </div>
    {/if}

    <SiteDirectoryResults {view} {pending} onPageChange={(page) => updateQuery({ page }, 'page')} />
  </div>
</div>

<p class="sr-only" aria-live="polite" aria-atomic="true">{statusMessage}</p>
