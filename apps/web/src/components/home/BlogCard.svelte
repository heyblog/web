<script lang="ts">
  import { onDestroy, tick } from 'svelte';

  import type { HomeSiteCard } from '@/api/sites/site-card.types';

  import type { BlogCardPlannedFields } from './blog-card-layout.shared';
  import BlogCardContent from './BlogCardContent.svelte';
  import BlogCardExpanded from './BlogCardExpanded.svelte';
  import BlogCardStateStrip from './BlogCardStateStrip.svelte';

  type Props = {
    readonly site: HomeSiteCard;
    readonly expanded: boolean;
    readonly pending: boolean;
    readonly onExpand: () => void;
    readonly onClose: () => void;
    readonly plannedFields?: BlogCardPlannedFields;
  };

  let { site, expanded, pending, onExpand, onClose, plannedFields }: Props = $props();
  let card = $state<HTMLElement>();
  let opener: HTMLButtonElement;
  let trigger = $state<'hover' | 'click' | 'keyboard'>('hover');
  let timer: number | undefined;
  const dialogId = $derived(`expanded-card-dialog-${site.shortId}`);

  function cancelHover() {
    if (timer === undefined) return;
    window.removeEventListener('scroll', cancelHover);
    clearTimeout(timer);
    timer = undefined;
  }
  onDestroy(cancelHover);

  function scheduleHover(event: PointerEvent) {
    if (timer !== undefined || pending || event.pointerType !== 'mouse' || event.buttons) return;
    window.addEventListener('scroll', cancelHover, { once: true });
    timer = window.setTimeout(() => {
      cancelHover();
      if (
        pending ||
        expanded ||
        !opener.matches(':hover') ||
        card?.querySelector(':focus-visible') ||
        document.querySelector('[data-blog-card-dialog], dialog:modal')
      )
        return;
      trigger = 'hover';
      onExpand();
    }, 600);
  }

  function open(event: MouseEvent) {
    cancelHover();
    if (pending) return;
    trigger = event.detail === 0 ? 'keyboard' : 'click';
    onExpand();
  }

  async function close(restoreFocus: boolean) {
    onClose();
    if (restoreFocus) {
      await tick();
      if (opener?.isConnected) opener.focus({ preventScroll: true });
    }
  }
</script>

<article
  bind:this={card}
  class="relative isolate h-48 w-full min-w-0 rounded-md border border-line bg-surface transition-colors duration-(--motion-color) focus-within:border-link hover:border-link"
  data-blog-card
  data-site-id={site.shortId}
  data-site-impression={site.shortId}
>
  <button
    bind:this={opener}
    class={['group/state absolute inset-0 cursor-pointer rounded-md', expanded && 'invisible']}
    type="button"
    aria-label={`展开 ${site.name} 的博客卡片`}
    aria-expanded={expanded}
    aria-haspopup="dialog"
    aria-controls={expanded ? dialogId : undefined}
    onpointermove={scheduleHover}
    onpointerleave={cancelHover}
    onpointerdown={cancelHover}
    onkeydown={cancelHover}
    onclick={open}
  >
    <BlogCardStateStrip />
  </button>
  <div
    class={['pointer-events-none relative flex h-full flex-col pb-3.5', expanded && 'invisible']}
  >
    <BlogCardContent
      {site}
      expanded={false}
      {plannedFields}
      titleId={`compact-card-title-${site.shortId}`}
      descriptionId={`compact-card-description-${site.shortId}`}
    />
  </div>
</article>

{#if expanded && card}
  <BlogCardExpanded {site} {trigger} {plannedFields} source={card} {dialogId} onClose={close} />
{/if}
