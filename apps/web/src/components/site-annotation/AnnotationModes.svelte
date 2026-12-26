<script lang="ts">
  import {
    type AnnotationCompletionStage,
    type AnnotationItem,
    type AnnotationMode,
    annotationModes,
  } from '@/api/site-annotation/annotation.types';
  import {
    annotationModeLabels,
    annotationProgressLabel,
    canAnnotateMode,
  } from '@/application/site-annotation/annotation-view';

  let {
    mode,
    detail,
    complete,
    onSelect,
    disabled,
  }: {
    mode: AnnotationMode;
    detail: AnnotationItem;
    onSelect: (mode: AnnotationMode) => void;
    disabled: boolean;
    complete: Readonly<Record<AnnotationCompletionStage, boolean>>;
  } = $props();

  function navigate(event: KeyboardEvent) {
    const index = annotationModes.indexOf(mode);
    let next: AnnotationMode | undefined;
    switch (event.key) {
      case 'ArrowRight':
        next = annotationModes[(index + 1) % annotationModes.length];
        break;
      case 'ArrowLeft':
        next = annotationModes[(index + annotationModes.length - 1) % annotationModes.length];
        break;
      case 'Home':
        next = annotationModes[0];
        break;
      case 'End':
        next = annotationModes.at(-1);
        break;
      default:
        return;
    }
    if (!next) return;
    event.preventDefault();
    onSelect(next);
    document.getElementById(`annotation-mode-${next}`)?.focus();
  }
</script>

<div class="flex min-w-0 border-b border-line" role="tablist" aria-label="标注模式">
  {#each annotationModes as item (item)}
    <button
      id={`annotation-mode-${item}`}
      class="grid min-h-11 min-w-0 flex-1 cursor-pointer gap-0.5 border-b-2 p-2 text-center text-sm font-medium hover:bg-subtle sm:flex-none sm:px-5"
      class:border-primary={mode === item}
      class:border-transparent={mode !== item}
      class:text-fg-muted={mode !== item}
      role="tab"
      type="button"
      aria-controls={`annotation-panel-${item}`}
      aria-selected={mode === item}
      tabindex={mode === item ? 0 : -1}
      {disabled}
      onclick={() => onSelect(item)}
      onkeydown={navigate}
    >
      <span>{annotationModeLabels[item]}</span>
      <span class="text-xs font-normal text-fg-muted">
        {item !== 'quick' && complete[item] && canAnnotateMode(item, detail.blog_status)
          ? '待保存'
          : annotationProgressLabel(detail, item)}
      </span>
    </button>
  {/each}
</div>
