<script lang="ts">
  import { IconSearch } from '@tabler/icons-svelte';

  type Props = {
    readonly searchDraft: string;
    readonly pending: boolean;
    readonly onSearchInput: (value: string) => void;
    readonly onSearchSubmit: () => void;
  };

  let { searchDraft, pending, onSearchInput, onSearchSubmit }: Props = $props();
</script>

<section
  class="mb-5 grid items-center gap-4 border-b border-line py-6 min-[37.5rem]:grid-cols-[1fr_minmax(0,2fr)] min-[52.5rem]:py-8"
>
  <h1 class="text-3xl/tight font-bold">博客列表</h1>
  <form
    role="search"
    class="flex w-full max-w-160 min-w-0 gap-2 justify-self-end"
    onsubmit={(event) => {
      event.preventDefault();
      onSearchSubmit();
    }}
  >
    <label class="relative min-w-0 flex-1">
      <span class="sr-only">搜索站名、域名或简介</span>
      <IconSearch
        class="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-fg-muted"
        aria-hidden="true"
        size={18}
        stroke={1.8}
      />
      <input
        class="min-h-11 w-full rounded-md border border-line-strong bg-surface pr-3 pl-10 text-base transition-colors duration-(--motion-fast) placeholder:text-fg-muted focus:border-focus sm:min-h-10 sm:text-sm"
        type="search"
        value={searchDraft}
        maxlength="100"
        placeholder="搜索站名、域名或简介"
        oninput={(event) => onSearchInput(event.currentTarget.value)}
      />
    </label>
    <button
      class="inline-flex min-h-11 shrink-0 items-center justify-center rounded-md bg-primary px-5 text-sm font-semibold text-primary-fg transition-[background-color,scale] duration-(--motion-fast) hover:bg-primary-hover active:scale-96 disabled:pointer-events-none disabled:opacity-50 sm:min-h-10"
      type="submit"
      disabled={pending}
    >
      搜索
    </button>
  </form>
</section>
