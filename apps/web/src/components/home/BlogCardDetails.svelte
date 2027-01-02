<script lang="ts">
  import { IconCalendarTime, IconWorld } from '@tabler/icons-svelte';

  import type { HomeSiteCard } from '@/api/sites/site-card.types';
  import { formatSiteUpdatedAt } from '@/application/site-profile/site-card.shared';
  let { site }: { site: HomeSiteCard } = $props();
  const scopes = {
    ALL: '全球可访问',
    CN: '仅中国大陆可访问',
    NONE: '两地均不可用',
    GL: '仅海外可访问',
  };
  const scope = $derived(site.accessScope === null ? '访问范围待检测' : scopes[site.accessScope]);
</script>

<div class="flex flex-wrap items-center justify-between gap-2 text-xs text-fg-muted">
  <span class="inline-flex items-center gap-1.5" title={scope}>
    <IconWorld aria-hidden="true" size={16} stroke={1.8} />
    <span class:sr-only={site.accessScope === 'ALL'}>{scope}</span>
  </span>
  <time
    class="inline-flex items-center gap-1.5 tabular-nums"
    datetime={site.updatedAt}
    title="信息更新时间"
  >
    <IconCalendarTime aria-hidden="true" size={16} stroke={1.8} />
    <span class="sr-only">信息更新时间</span>{formatSiteUpdatedAt(site.updatedAt)}
  </time>
</div>
