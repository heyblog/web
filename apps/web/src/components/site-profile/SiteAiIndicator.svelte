<script lang="ts">
  import { IconRobot } from '@tabler/icons-svelte';

  const tooltipId = $props.id();
</script>

<button
  type="button"
  aria-label="AI 运营"
  aria-describedby={tooltipId}
  class="pointer-events-auto relative z-10 -my-2 -ml-3 inline-flex size-11 shrink-0 cursor-help items-center justify-center rounded-sm text-tint-fg sm:-my-1.5 sm:-ml-2.5 sm:size-10"
>
  <IconRobot aria-hidden="true" size={19} stroke={1.8} />
</button>
<span
  id={tooltipId}
  role="tooltip"
  class="pointer-events-none absolute top-full left-0 z-20 w-max max-w-full rounded-sm bg-fg px-2 py-1 text-xs font-medium text-surface shadow-sm"
>
  该博客由 AI 或机器人全自动运营
</span>

<style>
  [role='tooltip'] {
    visibility: hidden;
    opacity: 0;
    transform: translateY(2px);
    transition:
      opacity var(--motion-fast) var(--ease-out),
      transform var(--motion-fast) var(--ease-out),
      visibility 0s linear var(--motion-fast);
  }

  button:is(:hover, :focus, :active) + [role='tooltip'] {
    visibility: visible;
    opacity: 1;
    transform: translateY(0);
    transition-delay: 80ms;
  }

  @media (prefers-reduced-motion: reduce) {
    [role='tooltip'] {
      transform: none;
      transition: none;
    }
  }
</style>
