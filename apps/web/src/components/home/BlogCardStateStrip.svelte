<script lang="ts">
  import { IconChevronDown } from '@tabler/icons-svelte';
  let { expanded = false }: { expanded?: boolean } = $props();
</script>

<span
  data-card-strip
  aria-hidden="true"
  class="pointer-events-none absolute inset-x-0 bottom-0 flex h-3.5 items-center justify-center rounded-b-md bg-subtle/40 text-fg-muted transition-colors duration-(--motion-color) group-hover/state:bg-subtle group-hover/state:text-link group-focus-visible/state:text-link"
>
  <IconChevronDown class={expanded ? 'rotate-180' : ''} size={12} stroke={1.8} />
</span>
