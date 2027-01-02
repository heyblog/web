<script lang="ts">
  import { IconArrowRight, IconCalendarPlus } from '@tabler/icons-svelte';

  import type { HomeSiteCard } from '@/api/sites/site-card.types';
  import { formatSiteJoinedAt, siteDetailPath } from '@/application/site-profile/site-card.shared';

  import type { BlogCardPlannedFields } from './blog-card-layout.shared';
  import BlogCardPlannedMetrics from './BlogCardPlannedMetrics.svelte';
  import BlogCardResourceLinks from './BlogCardResourceLinks.svelte';

  let { site, plannedFields }: { site: HomeSiteCard; plannedFields?: BlogCardPlannedFields } =
    $props();
</script>

<footer
  class="flex shrink-0 items-center gap-x-2.5 border-t border-line text-xs whitespace-nowrap text-fg-muted"
>
  <BlogCardPlannedMetrics {plannedFields} clickCount={site.metrics.clickCount} />
  <time
    class="inline-flex shrink-0 items-center gap-1.5 tabular-nums"
    datetime={site.joinedAt}
    title="加入时间"
  >
    <IconCalendarPlus size={15} stroke={1.8} aria-hidden="true" />
    <span class="sr-only">加入时间</span>{formatSiteJoinedAt(site.joinedAt)}
  </time>
  <div class="relative z-10 -mr-3 ml-auto flex shrink-0 items-center">
    <BlogCardResourceLinks {site} />
    <a
      class="pointer-events-auto inline-flex size-11 items-center justify-center rounded-md text-link transition-colors duration-(--motion-color) hover:bg-tint"
      href={siteDetailPath(site)}
      title="博客详情"
      aria-label={`查看 ${site.name} 的详情`}
    >
      <IconArrowRight aria-hidden="true" size={18} stroke={1.8} />
    </a>
  </div>
</footer>
