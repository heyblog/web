<script lang="ts">
  import type { AnnotationCompletionStage } from '@/api/site-annotation/annotation.types';
  import { annotationModeLabels } from '@/application/site-annotation/annotation-view';

  let {
    stage,
    completed,
    checked = $bindable(),
  }: {
    stage: AnnotationCompletionStage;
    completed: boolean;
    checked: boolean;
  } = $props();
</script>

{#if !completed}
  <label
    class="flex min-h-11 w-fit cursor-pointer items-center gap-2 text-sm font-medium sm:min-h-10"
  >
    <input type="checkbox" bind:checked />
    {stage === 'basic' ? '确认基础信息已核对' : `确认${annotationModeLabels[stage]}完成`}
  </label>
{/if}
