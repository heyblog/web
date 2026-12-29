<script lang="ts">
  import { onMount, tick, untrack } from 'svelte';

  import { admitFriendTarget } from '@/api/site-annotation/annotation.browser';
  import type {
    AnnotationFriendSite,
    AnnotationOptions,
  } from '@/api/site-annotation/annotation.types';
  import { showFieldIssue } from '@/application/forms/field-feedback.browser';
  import {
    buildSubmissionPayload,
    emptySubmission,
  } from '@/application/site-submission/site-submission.browser';
  import { validateSubmissionStep } from '@/application/site-submission/site-submission.validation';
  import ClassificationPicker from '@/components/site-submission/ClassificationPicker.svelte';
  import FeedEditor from '@/components/site-submission/FeedEditor.svelte';
  import ProgramPicker from '@/components/site-submission/ProgramPicker.svelte';
  import SiteAiCheckbox from '@/components/site-submission/SiteAiCheckbox.svelte';
  import SiteDetailsFields from '@/components/site-submission/SiteDetailsFields.svelte';
  import TertiaryTagPicker from '@/components/site-submission/TertiaryTagPicker.svelte';

  import { buttonClass, primaryClass } from './annotation.styles';

  let {
    url,
    shortId,
    options,
    canManageTaxonomy,
    onCancel,
    onSuccess,
  }: {
    url: string;
    shortId: string;
    options: AnnotationOptions;
    canManageTaxonomy: boolean;
    onCancel: () => void;
    onSuccess: (site: AnnotationFriendSite) => void;
  } = $props();
  let dialog: HTMLDialogElement;
  let title: HTMLHeadingElement;
  let form = $state({ ...emptySubmission({ notifyByEmail: false }), url: untrack(() => url) });
  let confirming = $state(false);
  let busy = $state(false);
  let error = $state('');
  let field = '';
  onMount(() => {
    dialog.showModal();
    return () => dialog?.close();
  });
  function clear() {
    if (field) showFieldIssue(dialog, field, '', false);
    field = '';
    error = '';
  }
  async function changeStep(next: boolean) {
    confirming = next;
    await tick();
    title?.focus();
  }
  function cancel() {
    if (busy) return;
    if (confirming) {
      clear();
      void changeStep(false);
      return;
    }
    dialog.close();
    onCancel();
  }
  async function submit(event: SubmitEvent) {
    event.preventDefault();
    if (busy || event.submitter?.getAttribute('value') !== (confirming ? 'publish' : 'review'))
      return;
    clear();
    if (!confirming) {
      for (const step of [0, 1, 2]) {
        const check = validateSubmissionStep('CREATE', form, step);
        if (!check.valid) {
          if (check.field && showFieldIssue(dialog, check.field, check.message))
            field = check.field;
          else error = check.message;
          return;
        }
      }
      await changeStep(true);
      return;
    }
    busy = true;
    const result = await admitFriendTarget(shortId, buildSubmissionPayload(form, 'CREATE').site);
    busy = false;
    if (result.kind === 'ready') {
      dialog.close();
      onSuccess(result.data);
      return;
    }
    const messages: Record<string, string> = {
      site_address_conflict: '该域名已有站点，请取消收录后重新搜索。',
      friend_submission_pending: '该站点已有待审核的收录申请，请勿重复收录。',
      taxonomy_permission_required: '请使用已有的标签和程序。新建选项需要分类管理权限。',
      site_url_purpose_conflict: '地址重复，请检查主页、Feed 和站点地图。',
      invalid_tag: '分类或标签已变化，请重新选择。',
      invalid_component: '程序选项已变化，请重新选择。',
    };
    error =
      messages[result.code ?? ''] ??
      (result.status === 409
        ? '来源站点状态已变化，请刷新后重试。'
        : result.status === 403
          ? '当前账号无权收录。'
          : result.status === 422
            ? '请返回检查站点资料。'
            : '无法确认收录结果，请先重新搜索该网址。');
  }
</script>

<dialog
  bind:this={dialog}
  aria-labelledby="admission-title"
  class="m-auto max-h-[calc(100dvh-2rem)] w-[min(calc(100%-2rem),30rem)] rounded-md border border-line bg-surface p-0 text-fg shadow-md backdrop:bg-overlay"
  oncancel={(event) => {
    event.preventDefault();
    cancel();
  }}
>
  <form
    novalidate
    autocomplete="off"
    onsubmit={submit}
    oninput={clear}
    onchange={clear}
    class="grid min-w-0 gap-5 p-6"
  >
    <h2 id="admission-title" tabindex="-1" bind:this={title} class="text-lg font-semibold">
      {confirming ? '确认立即公开收录？' : '收录新博客'}
    </h2>
    {#if confirming}
      <p class="text-sm wrap-anywhere"><strong>{form.name}</strong><br />{url}</p>
      <p class="text-sm text-fg-muted">
        确认后将直接通过审核并公开站点。取消标注不会撤销收录。已有外部友链会自动关联，新增友链需保存标注后生效。
      </p>
    {:else}
      <SiteDetailsFields
        bind:name={form.name}
        bind:url={form.url}
        bind:summary={form.summary}
        addressReadonly
      />
      <SiteAiCheckbox bind:checked={form.isAiOperated} />
      <ClassificationPicker bind:tags={form.tags} options={options.tags} />
      <TertiaryTagPicker
        bind:tags={form.tags}
        options={options.tags}
        allowCustom={canManageTaxonomy}
        allowDescription
      />
      <ProgramPicker
        bind:program={form.program}
        options={options.components}
        dependencyRelations={options.program_dependencies}
        privateProgramID={options.private_program_id}
        allowCustom={canManageTaxonomy}
      />
      <FeedEditor
        {url}
        bind:feeds={form.feeds}
        bind:sitemap={form.sitemap}
        bind:linkPage={form.linkPage}
      />
    {/if}
    {#if error}<p role="alert" class="text-sm text-danger-fg">{error}</p>{/if}
    <div class="flex flex-wrap justify-end gap-3">
      <button type="button" class={buttonClass} disabled={busy} onclick={cancel}>
        {confirming ? '返回修改' : '取消'}
      </button>
      {#key confirming}<button
          type="submit"
          value={confirming ? 'publish' : 'review'}
          class={primaryClass}
          disabled={busy}
        >
          {busy ? '收录中…' : confirming ? '确认公开收录' : '核对收录信息'}
        </button>{/key}
    </div>
  </form>
</dialog>
