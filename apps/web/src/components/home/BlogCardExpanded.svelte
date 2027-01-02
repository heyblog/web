<script lang="ts">
  import { onMount } from 'svelte';

  import type { HomeSiteCard } from '@/api/sites/site-card.types';

  import { animateCard, positionCard } from './blog-card-dialog.browser';
  import type { BlogCardPlannedFields } from './blog-card-layout.shared';
  import BlogCardContent from './BlogCardContent.svelte';
  import BlogCardStateStrip from './BlogCardStateStrip.svelte';

  import './blog-card-expanded.css';

  type Props = {
    readonly site: HomeSiteCard;
    readonly source: HTMLElement;
    readonly trigger: 'hover' | 'click' | 'keyboard';
    readonly dialogId: string;
    readonly onClose: (restoreFocus: boolean) => void;
    readonly plannedFields?: BlogCardPlannedFields;
  };
  let { site, source, trigger, dialogId, onClose, plannedFields }: Props = $props();
  let panel: HTMLDivElement;
  const titleId = $derived(`expanded-card-title-${site.shortId}`);
  const descriptionId = $derived(`expanded-card-description-${site.shortId}`);

  let requestClose: (restoreFocus: boolean, automatic?: boolean) => void;

  onMount(() => {
    const element = panel;
    const motion = animateCard(element, source);
    let closing = false;
    let automaticClose = false;
    let pinned = trigger !== 'hover';
    let timer: number | undefined;
    const controller = new AbortController();
    const { signal } = controller;
    const cancelClose = () => clearTimeout(timer);
    requestClose = (restoreFocus, automatic = false) => {
      cancelClose();
      if (closing) return;
      closing = true;
      automaticClose = automatic;
      motion.move(() => onClose(restoreFocus));
    };
    const enter = () => {
      cancelClose();
      if (closing && automaticClose) {
        closing = false;
        motion.move();
      }
    };
    const pin = () => {
      enter();
      pinned = true;
    };
    function leave() {
      cancelClose();
      if (!pinned && !closing) timer = window.setTimeout(() => requestClose(false, true), 150);
    }
    function layout() {
      if (!source.getClientRects().length) {
        onClose(false);
        return;
      }
      if (closing) return;
      motion.stop();
      positionCard(panel, source, true);
    }

    element.showPopover();
    positionCard(panel, source);
    motion.move();
    // The initial observation follows the initial positioning above.
    let initialized = false;
    const observer = new ResizeObserver(() => {
      if (initialized) layout();
      initialized = true;
    });
    observer.observe(source);
    if (source.parentElement) observer.observe(source.parentElement);
    window.addEventListener('resize', layout, { signal });
    panel.addEventListener('pointerenter', enter, { signal });
    panel.addEventListener('pointerleave', leave, { signal });
    panel.addEventListener('focusin', pin, { signal });
    panel.addEventListener(
      'click',
      (event) => {
        if (event.target instanceof Element && !event.target.closest('a,button,[role="img"]'))
          pin();
      },
      { signal },
    );
    document.addEventListener(
      'pointerdown',
      (event) => {
        if (!event.composedPath().includes(panel)) requestClose(false);
      },
      { capture: true, signal },
    );
    document.addEventListener(
      'keydown',
      (event) => {
        if (event.key === 'Escape' && !event.defaultPrevented) {
          event.preventDefault();
          requestClose(panel.contains(document.activeElement));
        }
      },
      { signal },
    );
    if (trigger === 'keyboard') panel.focus({ preventScroll: true });
    return () => {
      controller.abort();
      cancelClose();
      observer.disconnect();
      motion.stop();
      if (element.matches(':popover-open')) element.hidePopover();
    };
  });
</script>

<div
  bind:this={panel}
  popover="manual"
  role="dialog"
  tabindex="-1"
  id={dialogId}
  data-blog-card-dialog
  aria-labelledby={titleId}
  aria-describedby={site.summary.trim() ? descriptionId : undefined}
  class="absolute inset-auto m-0 overflow-clip rounded-md border border-link bg-surface p-0 text-fg shadow-md"
>
  <div class="relative flex min-h-0 flex-1 flex-col pb-3.5">
    <BlogCardContent {site} expanded {plannedFields} {titleId} {descriptionId} />
    <button
      type="button"
      class="group/state absolute inset-x-0 bottom-0 h-3.5 cursor-pointer rounded-b-md before:absolute before:bottom-0 before:left-1/2 before:size-11 before:-translate-x-1/2"
      aria-label={`收起 ${site.name} 的博客卡片`}
      onclick={() => requestClose(panel.contains(document.activeElement))}
    >
      <BlogCardStateStrip expanded />
    </button>
  </div>
</div>
