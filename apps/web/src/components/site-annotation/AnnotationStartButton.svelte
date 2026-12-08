<script lang="ts">
  import { requestNextAnnotation } from '@/api/site-annotation/annotation.browser';
  import {
    type AnnotationMode,
    annotationModes,
    type AnnotationStats,
  } from '@/api/site-annotation/annotation.types';
  import {
    annotationDetailPath,
    annotationFailure,
    annotationModeLabels,
  } from '@/application/site-annotation/annotation-view';

  import { fieldClass, inputClass, primaryClass } from './annotation.styles';

  let { stages }: { stages: AnnotationStats['stages'] } = $props();
  let mode = $state<AnnotationMode>('quick');

  let picking = $state(false);
  let notice = $state('');
  let error = $state('');

  async function startAnnotation() {
    if (picking || stages[mode].pending <= 0) return;
    picking = true;
    notice = '';
    error = '';
    try {
      const result = await requestNextAnnotation(mode);
      if (result.kind === 'ready') {
        window.location.assign(annotationDetailPath(result.shortId, mode));
      } else if (result.kind === 'empty') {
        notice = '当前模式没有待标注的站点。';
      } else {
        error = annotationFailure(result.status, 'load');
      }
    } finally {
      picking = false;
    }
  }
</script>

<div class="grid gap-3">
  <div class="flex flex-wrap items-end gap-3">
    <label class={fieldClass}>
      标注模式
      <select
        class={inputClass}
        bind:value={mode}
        disabled={picking}
        onchange={() => {
          notice = '';
          error = '';
        }}
      >
        {#each annotationModes as value (value)}
          <option {value}>{annotationModeLabels[value]}</option>
        {/each}
      </select>
    </label>
    <button
      class={primaryClass}
      type="button"
      disabled={picking || stages[mode].pending === 0}
      onclick={startAnnotation}
    >
      {picking ? '正在抽取…' : '随机抽取待标注站点'}
    </button>
  </div>
  {#if picking}
    <p class="sr-only" role="status">正在抽取站点。</p>
  {:else if notice || stages[mode].pending === 0}
    <p class="text-sm text-fg-muted" role="status">{notice || '当前模式没有待标注的站点。'}</p>
  {/if}
  {#if error}
    <p class="text-sm text-danger-fg" role="alert">{error}</p>
  {/if}
</div>
