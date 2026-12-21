<script lang="ts">
  import type { AnnotationDetail, AnnotationOptions } from '@/api/site-annotation/annotation.types';
  import type { AnnotationDraft } from '@/application/site-annotation/annotation-draft';
  import { annotationTime, scopeLabels } from '@/application/site-annotation/annotation-view';
  import ClassificationPicker from '@/components/site-submission/ClassificationPicker.svelte';
  import FeedEditor from '@/components/site-submission/FeedEditor.svelte';
  import ProgramPicker from '@/components/site-submission/ProgramPicker.svelte';
  import SiteAiCheckbox from '@/components/site-submission/SiteAiCheckbox.svelte';
  import SiteDetailsFields from '@/components/site-submission/SiteDetailsFields.svelte';
  import TertiaryTagPicker from '@/components/site-submission/TertiaryTagPicker.svelte';

  import { fieldClass, sectionClass, warningClass } from './annotation.styles';
  import AnnotationComplete from './AnnotationComplete.svelte';
  import AnnotationValues from './AnnotationValues.svelte';

  let {
    draft = $bindable(),
    detail,
    options,
    unsavedClassification,
  }: {
    draft: AnnotationDraft;
    detail: AnnotationDetail;
    options: AnnotationOptions | null;
    unsavedClassification: boolean;
  } = $props();
  const warnings = $derived(detail.tags.filter((tag) => tag.role === 'WARNING'));
  const linkPage = $derived(
    draft.resources.find((resource) => resource.kind === 'LINK_PAGE')?.url ?? '',
  );
</script>

<div class="grid min-w-0 gap-4">
  <section class={sectionClass} aria-labelledby="annotation-basics">
    <h2 id="annotation-basics" class="text-xl font-semibold">站点资料</h2>
    <SiteDetailsFields bind:name={draft.name} bind:url={draft.url} bind:summary={draft.summary}>
      {#snippet afterAddress()}
        {#if detail.url_invalid && draft.url_invalid && draft.url.trim() !== detail.url}
          <p class="text-sm text-fg-muted">保存新网址时，系统会清除原网址的失效标记。</p>
        {/if}
      {/snippet}
    </SiteDetailsFields>
    <SiteAiCheckbox bind:checked={draft.is_ai_operated} />
    <div class={fieldClass}>
      <span>检测访问范围</span>
      <p>{detail.access_scope === null ? '暂无检测结论' : scopeLabels[detail.access_scope]}</p>
    </div>
  </section>

  <div class={sectionClass}>
    <FeedEditor
      url={draft.url}
      bind:feeds={draft.feeds}
      bind:sitemap={draft.sitemap}
      {linkPage}
      annotation
    />
  </div>

  <section class={sectionClass} aria-labelledby="annotation-taxonomy">
    <h2 id="annotation-taxonomy" class="text-xl font-semibold">分类与标签</h2>
    {#if !options}<p class={warningClass}>
        暂时无法加载分类、标签和程序选项。刷新页面可重试。
      </p>{/if}
    <ClassificationPicker
      bind:tags={draft.tags}
      options={options?.tags ?? []}
      required={false}
      unavailable={!options}
    />
    {#if unsavedClassification}
      <p class="text-sm text-fg-muted">选完二级分类后可保存分类。</p>
    {/if}
    <TertiaryTagPicker
      bind:tags={draft.tags}
      options={options?.tags ?? []}
      reserved={warnings}
      allowDescription
      unavailable={!options}
    />
    {#if warnings.length > 0}
      <div class="grid min-w-0 gap-2">
        <h3 class="text-sm font-semibold">警示标签</h3>
        <ul class="flex min-w-0 flex-wrap gap-2">
          {#each warnings as tag (tag.id)}
            <li
              class="max-w-full rounded-sm bg-warning-bg px-2 py-1 text-sm wrap-anywhere text-warning-fg"
            >
              {tag.name}
            </li>
          {/each}
        </ul>
      </div>
    {/if}
  </section>

  <div class={sectionClass}>
    <ProgramPicker
      bind:program={draft.program}
      options={options?.components ?? []}
      dependencyRelations={options?.program_dependencies ?? []}
      privateProgramID={options?.private_program_id ?? ''}
      unavailable={!options}
      allowClear
    />
  </div>

  {#if detail.non_blog_reference}
    <details class={sectionClass}>
      <summary class="min-h-11 cursor-pointer py-2 text-sm font-medium sm:min-h-10">
        查看排除前的站点资料
      </summary>
      <p class="mb-3 text-sm text-fg-muted">
        <time datetime={detail.non_blog_reference.captured_at}>
          {annotationTime(detail.non_blog_reference.captured_at)}
        </time>
      </p>
      <AnnotationValues values={detail.non_blog_reference.site} />
    </details>
  {/if}

  <AnnotationComplete
    stage="basic"
    completed={detail.basic_annotated}
    bind:checked={draft.complete.basic}
  />
</div>
