<script lang="ts">
  import { blogStatuses } from '@/api/site-annotation/annotation.types';
  import type { AnnotationDraft } from '@/application/site-annotation/annotation-draft';
  import { statusLabels } from '@/application/site-annotation/annotation-view';
  import SiteAiCheckbox from '@/components/site-submission/SiteAiCheckbox.svelte';

  import { sectionClass } from './annotation.styles';

  let { draft = $bindable() }: { draft: AnnotationDraft } = $props();
</script>

<section class={sectionClass} aria-labelledby="quick-classification">
  <fieldset class="grid min-w-0 gap-2">
    <legend id="quick-classification" class="text-sm font-medium">站点分类</legend>
    <div class="grid grid-cols-2 gap-2 sm:grid-cols-5">
      {#each blogStatuses as option (option)}
        {@const selected = draft.blog_status === option}
        <label
          class:border-primary={selected}
          class:bg-subtle={selected}
          class:text-tint-fg={selected}
          class:border-line-strong={!selected}
          class:bg-surface={!selected}
          class="flex min-h-11 cursor-pointer items-center justify-center gap-2 rounded-md border px-3 text-sm font-medium hover:bg-subtle sm:min-h-10"
        >
          <input
            type="radio"
            name="annotation-blog-status"
            value={option}
            checked={selected}
            onchange={() => (draft.blog_status = option)}
          />
          {statusLabels[option]}
        </label>
      {/each}
    </div>
  </fieldset>
  <SiteAiCheckbox bind:checked={draft.is_ai_operated} />
</section>
