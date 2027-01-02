<script lang="ts">
  import { IconArrowRight, IconRefresh } from '@tabler/icons-svelte';
  import { onDestroy } from 'svelte';

  import { refreshHome } from '@/api/home/home.browser';
  import type { HomeSiteCard } from '@/api/sites/site-card.types';

  import BlogCard from './BlogCard.svelte';

  interface Props {
    sites: HomeSiteCard[];
    unavailable?: boolean;
  }

  type RefreshStatus = 'idle' | 'loading' | 'error';

  let { sites, unavailable = false }: Props = $props();

  let refreshStatus = $state<RefreshStatus>('idle');
  let expandedSiteId = $state<string | null>(null);
  let statusMessage = $state('');
  let refreshController: AbortController | undefined;
  const refreshLabel = $derived(
    refreshStatus === 'loading'
      ? '正在获取'
      : unavailable || refreshStatus === 'error'
        ? '重试'
        : '换一批',
  );

  onDestroy(() => refreshController?.abort());

  async function handleRefresh() {
    if (refreshStatus === 'loading') return;

    expandedSiteId = null;
    refreshStatus = 'loading';
    statusMessage = '';

    refreshController = new AbortController();
    try {
      const home = await refreshHome(refreshController.signal);
      sites = home.sites;
      unavailable = false;
      refreshStatus = 'idle';
      statusMessage = sites.length === 0 ? '暂无可展示的博客资料' : '已换一批博客';
    } catch {
      refreshStatus = 'error';
      unavailable = sites.length === 0;
      statusMessage = '推荐暂时无法加载';
    } finally {
      refreshController = undefined;
    }
  }
</script>

<section
  class="scroll-mt-24 pt-4 pb-8 blog-collection min-[52.5rem]:pb-10"
  id="discover"
  aria-labelledby="discover-title"
  aria-busy={refreshStatus === 'loading'}
>
  <div class="flex flex-wrap items-center justify-between gap-x-2 gap-y-1">
    <h2 class="text-lg font-semibold xs:text-xl" id="discover-title">发现博客</h2>
    <div class="flex flex-wrap items-center justify-between gap-2 xs:gap-3">
      <button
        class="inline-flex min-h-11 shrink-0 items-center gap-1.5 rounded-md text-sm font-medium text-fg-muted transition-[background-color,color,scale] duration-(--motion-fast) ease-standard hover:bg-subtle hover:text-fg active:scale-96 disabled:pointer-events-none disabled:opacity-50 motion-reduce:transition-colors xs:px-3 sm:min-h-10"
        type="button"
        aria-controls="home-site-results"
        aria-busy={refreshStatus === 'loading'}
        disabled={refreshStatus === 'loading'}
        onclick={handleRefresh}
      >
        <IconRefresh
          class={[
            'size-4',
            refreshStatus === 'loading' && 'animate-spin motion-reduce:animate-none',
          ]}
          aria-hidden="true"
          size={16}
          stroke={1.8}
        />
        {refreshLabel}
      </button>
      <a
        class="inline-flex min-h-11 items-center gap-2 rounded-sm text-sm font-medium text-link hover:underline sm:min-h-10"
        href="/site"
      >
        <span>查看全部博客</span>
        <IconArrowRight aria-hidden="true" size={16} stroke={1.75} />
      </a>
    </div>
  </div>

  <div id="home-site-results">
    {#if unavailable}
      <div class="mt-6 flex min-h-44 flex-col items-center justify-center px-6 text-center">
        <span
          class="inline-flex size-12 items-center justify-center rounded-md bg-subtle text-fg-muted"
        >
          <IconRefresh aria-hidden="true" size={20} stroke={1.8} />
        </span>
        <h3 class="mt-4 text-sm font-semibold">推荐暂时无法加载</h3>
      </div>
    {:else if sites.length === 0}
      <div class="mt-6 flex min-h-44 flex-col items-center justify-center px-6 text-center">
        <span
          class="inline-flex size-12 items-center justify-center rounded-md bg-subtle font-mono text-sm font-semibold text-fg-muted"
        >
          HB
        </span>
        <h3 class="mt-4 text-sm font-semibold">暂无可展示的博客资料</h3>
      </div>
    {:else}
      <div class="mt-3 blog-grid" data-home-grid>
        {#each sites as site (site.shortId)}
          <BlogCard
            pending={refreshStatus === 'loading'}
            {site}
            expanded={expandedSiteId === site.shortId}
            onExpand={() => (expandedSiteId = site.shortId)}
            onClose={() => {
              if (expandedSiteId === site.shortId) expandedSiteId = null;
            }}
          />
        {/each}
      </div>
    {/if}
  </div>

  <p class="sr-only" aria-live="polite" aria-atomic="true">{statusMessage}</p>
</section>
