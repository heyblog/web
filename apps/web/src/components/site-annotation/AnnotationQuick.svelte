<script lang="ts">
  import { blogStatuses } from '@/api/site-annotation/annotation.types';
  import type { AnnotationDraft } from '@/application/site-annotation/annotation-draft';
  import { statusLabels } from '@/application/site-annotation/annotation-view';
  import SiteAiCheckbox from '@/components/site-submission/SiteAiCheckbox.svelte';

  import { sectionClass } from './annotation.styles';

  type QuickOption = (typeof blogStatuses)[number] | 'URL_INVALID';

  const quickOptions: readonly { value: QuickOption; label: string }[] = [
    ...blogStatuses.map((status) => ({ value: status, label: statusLabels[status] })),
    { value: 'URL_INVALID', label: '网址失效' },
  ];

  let { draft = $bindable() }: { draft: AnnotationDraft } = $props();

  const selectedOption = $derived<QuickOption>(
    draft.url_invalid ? 'URL_INVALID' : draft.blog_status,
  );

  /**
   * 切换快速标注单选项，确保「网址失效」与其他站点分类互斥。
   *
   * @param option 用户选择的分类选项。
   */
  function selectOption(option: QuickOption) {
    if (option === 'URL_INVALID') {
      draft.url_invalid = true;
      return;
    }
    draft.url_invalid = false;
    draft.blog_status = option;
  }
</script>

<section class={sectionClass} aria-labelledby="quick-classification">
  <fieldset class="grid min-w-0 gap-2">
    <legend id="quick-classification" class="text-sm font-medium">站点分类</legend>
    <div class="grid grid-cols-2 gap-2 sm:grid-cols-5">
      {#each quickOptions as option (option.value)}
        {@const selected = selectedOption === option.value}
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
            value={option.value}
            checked={selected}
            onchange={() => selectOption(option.value)}
          />
          {option.label}
        </label>
      {/each}
    </div>
  </fieldset>
  <SiteAiCheckbox bind:checked={draft.is_ai_operated} />
</section>
