<script lang="ts">
  import type { RandomSite } from '@/api/sites/site-random.types';
  import SiteAiIndicator from '@/components/site-profile/SiteAiIndicator.svelte';
  import SiteClickCount from '@/components/site-profile/SiteClickCount.svelte';

  let { site }: { site: RandomSite } = $props();
  const accessLabels = {
    ALL: '全球可访问',
    CN: '仅中国大陆可访问',
    NONE: '两地均不可用',
    GL: '仅海外可访问',
  } as const;
</script>

<article aria-label="随机博客预览" class="min-w-0" data-site-impression={site.shortId}>
  <div class="relative flex min-w-0 items-center">
    {#if site.isAiOperated}<SiteAiIndicator />{/if}
    <h2 class="min-w-0 text-2xl/tight font-bold wrap-break-word sm:text-3xl/tight">{site.name}</h2>
  </div>
  <p class="mt-3 font-mono text-sm/6 break-all text-fg-muted">{site.homepageUrl}</p>
  <div class="mt-3"><SiteClickCount count={site.metrics.clickCount} /></div>
  <p class="mt-5 text-base/7 wrap-break-word text-fg-muted">
    {site.summary.trim() || '该博客暂无简介。'}
  </p>
  <dl class="mt-6 grid gap-4 border-t border-line pt-5 text-sm sm:grid-cols-2">
    <div>
      <dt class="text-fg-muted">分类</dt>
      <dd class="mt-1 font-medium">
        {site.classification
          ? `${site.classification.level1.name} · ${site.classification.level2.name}`
          : '未分类'}
      </dd>
    </div>
    <div>
      <dt class="text-fg-muted">访问范围</dt>
      <dd class="mt-1 font-medium">
        {site.accessScope === null ? '访问范围待检测' : accessLabels[site.accessScope]}
      </dd>
    </div>
  </dl>
  {#if site.warnings.length > 0}
    <div class="mt-5 border-t border-line pt-5">
      <h3 class="text-sm font-medium">访问提示</h3>
      <ul class="mt-2 flex flex-wrap gap-2">
        {#each site.warnings as warning (warning.name)}
          <li class="rounded-sm bg-warning-bg px-2 py-1 text-xs font-medium text-warning-fg">
            {warning.name}
          </li>
        {/each}
      </ul>
    </div>
  {/if}
</article>
