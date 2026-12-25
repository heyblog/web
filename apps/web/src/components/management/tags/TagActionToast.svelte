<script lang="ts">
  import { IconX } from '@tabler/icons-svelte';
  import { tick } from 'svelte';

  let { message, ondismiss }: { message: string; ondismiss: () => void } = $props();
  let root: HTMLDivElement;
  let closing = $state(false);
  let hovered = $state(false);
  let focused = $state(false);
  let remaining = 4000;

  $effect(() => {
    if (closing || hovered || focused) return;
    const start = performance.now();
    const timer = setTimeout(dismiss, remaining);
    return () => {
      clearTimeout(timer);
      remaining -= performance.now() - start;
    };
  });

  async function dismiss() {
    if (closing) return;
    closing = true;
    await tick();
    await Promise.allSettled(root.getAnimations().map((animation) => animation.finished));
    ondismiss();
  }
</script>

<div
  bind:this={root}
  role="status"
  class={[
    'flex items-center justify-between gap-3 rounded-md border border-success bg-success-bg py-1 pr-1 pl-4 text-sm text-success-fg shadow-md transition-[translate,opacity] ease-out motion-reduce:translate-none! motion-reduce:transition-none',
    closing
      ? 'translate-x-4 opacity-0 duration-(--motion-medium)'
      : 'duration-(--motion-slow) starting:translate-x-4 starting:opacity-0',
  ]}
  inert={closing}
  onmouseenter={() => (hovered = true)}
  onmouseleave={() => (hovered = false)}
  onfocusin={() => (focused = true)}
  onfocusout={() => (focused = false)}
>
  {message}
  <button
    type="button"
    class="inline-flex size-11 items-center justify-center rounded-md hover:bg-success-fg/10 sm:size-10"
    aria-label="关闭提示"
    onclick={dismiss}
  >
    <IconX size={16} aria-hidden="true" />
  </button>
</div>
