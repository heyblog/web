<script lang="ts">
  import type { AnnotationFriendSite } from '@/api/site-annotation/annotation.types';
  import {
    annotationDetailPath,
    statusLabels,
  } from '@/application/site-annotation/annotation-view';

  import { linkClass } from './annotation.styles';

  let { site, host, url }: { site: AnnotationFriendSite | null; host: string; url?: string } =
    $props();
</script>

<div class="grid min-w-0 gap-0.5 text-sm wrap-anywhere">
  {#if site}
    <div class="flex flex-wrap items-baseline gap-x-2 gap-y-1">
      <a class={linkClass} href={annotationDetailPath(site.short_id, 'friends')}>
        {site.name || host}
      </a>
      <span class="text-xs text-fg-muted">{statusLabels[site.blog_status]}</span>
    </div>
    {#if site.summary}<p class="line-clamp-2 text-fg-muted">{site.summary}</p>{/if}
  {:else}
    <div class="flex flex-wrap items-baseline gap-x-2 gap-y-1">
      <strong class="font-medium">{host}</strong>
      <span class="text-xs text-fg-muted">未收录</span>
    </div>
  {/if}
  {#if url}<span class="text-fg-muted">{url}</span>{/if}
</div>
