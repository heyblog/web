<script lang="ts">
  import { IconAlertTriangle, IconExternalLink } from '@tabler/icons-svelte';
  import type { Attachment } from 'svelte/attachments';

  import { type HomeSiteCard } from '@/api/sites/site-card.types';
  import { siteOutboundAttributes } from '@/application/site-outbound/site-outbound.shared';
  import SiteAiIndicator from '@/components/site-profile/SiteAiIndicator.svelte';

  import {
    type BlogCardPlannedFields,
    type BlogCardTag,
    type BlogCardTagTone,
    createBlogCardTags,
    resolveVisibleTagCount,
  } from './blog-card-layout.shared';
  import BlogCardDetails from './BlogCardDetails.svelte';
  import BlogCardFooter from './BlogCardFooter.svelte';

  type Props = {
    readonly site: HomeSiteCard;
    readonly expanded: boolean;
    readonly titleId: string;
    readonly descriptionId: string;
    readonly plannedFields?: BlogCardPlannedFields;
  };

  const tagClasses = {
    classification:
      'inline-flex min-h-5 shrink-0 items-center rounded-sm bg-tint px-1.5 text-xs font-medium text-tint-fg',
    warning:
      'inline-flex min-h-5 shrink-0 items-center rounded-sm bg-warning-bg px-1.5 text-xs font-medium text-warning-fg',
    secondary:
      'inline-flex min-h-5 shrink-0 items-center rounded-sm bg-subtle/70 px-1.5 text-xs text-fg-muted',
  } as const satisfies Record<BlogCardTagTone, string>;
  let { site, expanded, titleId, descriptionId, plannedFields }: Props = $props();
  let visibleTagCount = $state(Number.POSITIVE_INFINITY);
  const orderedTags = $derived(createBlogCardTags(site));
  const visibleTags = $derived(!expanded ? orderedTags.slice(0, visibleTagCount) : orderedTags);
  const hiddenTagCount = $derived(!expanded ? orderedTags.length - visibleTagCount : 0);
  const tagCounterValues = $derived(orderedTags.map((_tag, index) => index + 1));
  const summary = $derived(site.summary.trim());

  const classificationWidthClass = $derived(orderedTags.length > 1 ? 'max-w-[70%]' : 'max-w-full');

  function measureTagLayout(
    tags: readonly BlogCardTag[],
    maxRows: number,
  ): Attachment<HTMLDivElement> {
    return (node) => {
      let animationFrame = 0;
      const tagElements = [...node.querySelectorAll<HTMLElement>('[data-tag-measure]')];
      const counterElements = [...node.querySelectorAll<HTMLElement>('[data-count-measure]')];
      const fullTagList = node.querySelector<HTMLElement>('[data-full-tag-measure]');
      const measure = () => {
        cancelAnimationFrame(animationFrame);
        animationFrame = requestAnimationFrame(() => {
          const counterWidths = Array.from<number>({ length: tags.length + 1 }).fill(0);
          for (const element of counterElements) {
            const count = Number(element.dataset.countMeasure);
            if (Number.isInteger(count) && count > 0) {
              counterWidths[count] = element.getBoundingClientRect().width;
            }
          }
          visibleTagCount = resolveVisibleTagCount({
            containerWidth: node.clientWidth,
            tagWidths: tagElements.map((element) => element.getBoundingClientRect().width),
            counterWidths,
            gap: Number.parseFloat(getComputedStyle(fullTagList ?? node).columnGap) || 0,
            maxRows,
          });
        });
      };
      const resizeObserver = new ResizeObserver(measure);
      resizeObserver.observe(node);
      if (fullTagList) resizeObserver.observe(fullTagList);
      for (const element of [...tagElements, ...counterElements]) resizeObserver.observe(element);
      measure();
      return () => {
        cancelAnimationFrame(animationFrame);
        resizeObserver.disconnect();
      };
    };
  }
</script>

<div
  class="flex min-h-0 min-w-0 flex-1 flex-col px-4"
  data-blog-card-content
  data-expanded={expanded}
>
  <div
    class={['min-h-0 flex-1 pt-4', expanded && 'overflow-y-auto overscroll-contain']}
    data-card-body
  >
    <header class="min-w-0">
      <div class={['relative flex min-w-0 items-center', !expanded && 'h-6']}>
        {#if site.isAiOperated}<SiteAiIndicator />{/if}
        <h3 class="min-w-0 flex-1 text-lg/6 font-semibold" id={titleId}>
          <a
            class="pointer-events-auto relative z-10 flex w-fit max-w-full min-w-0 items-center gap-1.5 rounded-sm after:absolute after:inset-x-0 after:top-1/2 after:h-11 after:-translate-y-1/2 hover:text-link"
            {...siteOutboundAttributes({ shortId: site.shortId })}
          >
            <span class={!expanded ? 'truncate' : 'wrap-anywhere'}>{site.name}</span>
            <IconExternalLink
              class="shrink-0 text-fg-muted"
              aria-hidden="true"
              size={15}
              stroke={1.8}
            />
          </a>
        </h3>
        {#if site.directoryStatus === 'abnormal'}
          <span
            class="pointer-events-auto ml-2 shrink-0 text-warning-fg"
            title="异常状态"
            role="img"
            aria-label="异常状态"
          >
            <IconAlertTriangle size={17} aria-hidden="true" />
          </span>
        {/if}
      </div>
      <p class={['mt-1 font-mono text-xs text-fg-muted', !expanded ? 'truncate' : 'wrap-anywhere']}>
        {site.host}
      </p>
    </header>

    <div class="min-h-17.5 space-y-1.5 py-3">
      <div
        class={[
          'relative',
          !expanded && 'overflow-hidden',
          !expanded && (summary ? 'max-h-5' : 'max-h-11.5'),
        ]}
      >
        <div class="flex flex-wrap gap-1.5">
          {#each visibleTags as tag (tag.key)}
            <span
              class={[
                tagClasses[tag.tone],
                expanded && 'max-w-full wrap-anywhere',
                !expanded && tag.tone === 'classification' && classificationWidthClass,
              ]}
            >
              <span class={!expanded && 'truncate'}>{tag.label}</span>
            </span>
          {/each}
          {#if hiddenTagCount > 0}
            <span class={tagClasses.secondary} aria-label={`另有 ${hiddenTagCount} 个标签`}>
              +{hiddenTagCount}
            </span>
          {/if}
        </div>
        {#if !expanded}
          <div
            class="invisible absolute inset-x-0 top-0"
            aria-hidden="true"
            {@attach measureTagLayout(orderedTags, summary ? 1 : 2)}
          >
            <div class="flex flex-wrap gap-1.5" data-full-tag-measure>
              {#each orderedTags as tag (tag.key)}
                <span
                  class={[
                    tagClasses[tag.tone],
                    tag.tone === 'classification' && classificationWidthClass,
                  ]}
                  data-tag-measure
                >
                  {tag.label}
                </span>
              {/each}
            </div>
            <div class="absolute inset-x-0 top-0 flex gap-1.5 overflow-hidden">
              {#each tagCounterValues as count (count)}
                <span class={tagClasses.secondary} data-count-measure={count}>+{count}</span>
              {/each}
            </div>
          </div>
        {/if}
      </div>
      {#if summary}
        <p
          class={['text-sm/5 wrap-anywhere text-fg-muted', !expanded && 'line-clamp-1']}
          id={descriptionId}
        >
          {summary}
        </p>
      {/if}
    </div>
    {#if expanded}
      <div data-card-details class="pb-3"><BlogCardDetails {site} /></div>
    {/if}
  </div>
  <BlogCardFooter {site} {plannedFields} />
</div>
