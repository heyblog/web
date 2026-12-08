<script lang="ts">
  import { onMount, tick, untrack } from 'svelte';

  import {
    requestAnnotation,
    requestAnnotationOptions,
    requestNextAnnotation,
  } from '@/api/site-annotation/annotation.browser';
  import {
    type AnnotationDetail,
    type AnnotationMode,
    annotationModes,
    type AnnotationOptions,
  } from '@/api/site-annotation/annotation.types';
  import { annotationMode } from '@/api/site-annotation/annotation-contract';
  import { showFieldIssue } from '@/application/forms/field-feedback.browser';
  import { protectFormDraft } from '@/application/navigation/form-navigation.browser';
  import {
    annotationChanges,
    type AnnotationDraft,
    annotationDraft,
  } from '@/application/site-annotation/annotation-draft';
  import {
    closePreviewWindow,
    isPreviewWindowOpen,
    openPreviewWindow,
    readPreviewLinkedPreference,
    writePreviewLinkedPreference,
  } from '@/application/site-annotation/annotation-preview.browser';
  import {
    basicAnnotationIssue,
    validateBasicAnnotation,
  } from '@/application/site-annotation/annotation-validation';
  import {
    annotationCompleted,
    annotationDetailPath,
    annotationFailure,
    annotationModeLabels,
    annotationTime,
    canAnnotateMode,
  } from '@/application/site-annotation/annotation-view';
  import { utf8Length } from '@/shared/text-length';

  import {
    buttonClass,
    fieldClass,
    inputClass,
    linkClass,
    primaryClass,
    sectionClass,
    warningClass,
  } from './annotation.styles';
  import AnnotationBasic from './AnnotationBasic.svelte';
  import AnnotationFriends from './AnnotationFriends.svelte';
  import AnnotationModes from './AnnotationModes.svelte';
  import AnnotationQuick from './AnnotationQuick.svelte';
  import AnnotationValues from './AnnotationValues.svelte';

  let {
    initial,
    options: initialOptions,
    canReview,
    initialMode,
  }: {
    initial: AnnotationDetail;
    options: AnnotationOptions | null;
    canReview: boolean;
    initialMode: AnnotationMode;
  } = $props();

  let detail = $state.raw(untrack(() => initial));
  let options = $state.raw(untrack(() => initialOptions));
  let draft = $state<AnnotationDraft>(untrack(() => annotationDraft(initial, options)));
  let formElement: HTMLFormElement;
  let fieldError = '';
  let optionsRequest = 0;
  let mode = $state(untrack(() => initialMode));
  let reason = $state('');
  let message = $state('');
  let error = $state('');
  let conflict = $state(false);
  let latest = $state.raw<AnnotationDetail | null>(null);
  let saving = $state(false);
  let loading = $state(false);
  let navigatingNext = $state(false);
  let ready = $state(false);
  let previewLinked = $state(false);
  let previewNotice = $state('');
  let prefetched = $state.raw<AnnotationDetail | null>(null);
  let prefetchToken = 0;
  let nextKey = -1;

  const { patch, hasIneligibleChanges, unsavedClassification } = $derived(
    annotationChanges(draft, detail, reason, options),
  );
  const dirty = $derived(Boolean(patch || hasIneligibleChanges || unsavedClassification));
  const siteHref = $derived(externalHref(draft.url));

  function externalHref(value: string): string | null {
    const trimmed = value.trim();
    return /^https?:\/\//i.test(trimmed) ? trimmed : null;
  }

  function setMode(nextMode: AnnotationMode, updateURL = true) {
    if (mode === nextMode) return;
    mode = nextMode;
    if (updateURL) {
      window.history.replaceState(
        { shortId: detail.short_id },
        '',
        annotationDetailPath(detail.short_id, mode),
      );
    }
    void prefetchNext(detail.short_id);
  }

  function syncHistoryLink(shortId: string) {
    const historyLink = document.querySelector<HTMLAnchorElement>('[data-annotation-history-link]');
    if (historyLink) historyLink.href = `${annotationDetailPath(shortId)}/history`;
  }

  function openInPreview(url: string | null, options?: { focus?: boolean; enableLink?: boolean }) {
    if (!url) return;
    const opened = openPreviewWindow(url, { focus: options?.focus });
    if (!opened) {
      previewNotice = '浏览器拦截了右侧预览窗，请允许本站弹窗后重试。';
      return;
    }
    previewNotice = '';
    if (options?.enableLink !== false) {
      previewLinked = true;
      writePreviewLinkedPreference(true);
    }
  }

  async function prefetchNext(excludeShortId: string) {
    const token = ++prefetchToken;
    prefetched = null;
    const queue = mode;
    const nextResult = await requestNextAnnotation(queue, excludeShortId);
    if (token !== prefetchToken) return;
    if (nextResult.kind !== 'ready') return;
    const detailResult = await requestAnnotation(nextResult.shortId);
    if (token !== prefetchToken) return;
    if (detailResult.kind === 'ready' && eligiblePending(detailResult.detail, queue)) {
      prefetched = detailResult.detail;
    }
  }

  function eligiblePending(value: AnnotationDetail, queue: AnnotationMode) {
    return canAnnotateMode(queue, value.blog_status) && !annotationCompleted(value, queue);
  }

  /**
   * 切换到目标博客详情，并同步关闭上一个博客的右侧预览窗后按需联动打开新站点。
   *
   * @param nextDetail 下一个博客的标注详情。
   * @param options 切换选项，控制是否写入浏览器历史记录。
   */
  function switchToDetail(nextDetail: AnnotationDetail, options?: { pushHistory?: boolean }) {
    const shouldRelinkPreview = previewLinked || isPreviewWindowOpen();
    // 切换博客时先关闭上一个博客的右侧预览窗，避免新站点无有效链接或弹窗被拦截时旧页面残留
    closePreviewWindow({ preserveLinked: true });

    replaceDraft(nextDetail);
    message = '';
    previewNotice = '';
    syncHistoryLink(nextDetail.short_id);
    if (options?.pushHistory !== false) {
      window.history.pushState(
        { shortId: nextDetail.short_id },
        '',
        annotationDetailPath(nextDetail.short_id, mode),
      );
    }
    if (shouldRelinkPreview) {
      const targetUrl = externalHref(nextDetail.url);
      if (targetUrl) openInPreview(targetUrl, { focus: false, enableLink: true });
    }
    window.scrollTo({ top: 0, behavior: 'auto' });
    void prefetchNext(nextDetail.short_id);
  }

  onMount(() => {
    ready = true;
    previewLinked = readPreviewLinkedPreference() || isPreviewWindowOpen();
    syncHistoryLink(detail.short_id);
    window.history.replaceState({ shortId: detail.short_id }, '', window.location.href);
    void prefetchNext(detail.short_id);

    const onPopState = () => {
      const match = /^\/annotation\/([^/]+)\/?$/u.exec(window.location.pathname);
      const targetId = match?.[1] ? decodeURIComponent(match[1]) : '';
      if (!targetId) return;
      setMode(annotationMode(new URLSearchParams(window.location.search).get('mode')), false);
      if (targetId === detail.short_id) return;
      loading = true;
      void requestAnnotation(targetId).then((result) => {
        loading = false;
        if (result.kind === 'ready') {
          switchToDetail(result.detail, { pushHistory: false });
        } else {
          closePreviewWindow({ preserveLinked: true });
          window.location.reload();
        }
      });
    };
    const onPageHide = () => {
      closePreviewWindow({ preserveLinked: true });
    };
    window.addEventListener('popstate', onPopState);
    window.addEventListener('pagehide', onPageHide);
    const cleanupGuard = protectFormDraft(() => ({
      dirty: dirty || Boolean(reason.trim()),
      busy: saving,
    }));
    return () => {
      window.removeEventListener('popstate', onPopState);
      window.removeEventListener('pagehide', onPageHide);
      closePreviewWindow({ preserveLinked: true });
      cleanupGuard();
    };
  });

  function allocateKey() {
    return nextKey--;
  }

  function replaceDraft(value: AnnotationDetail) {
    detail = value;
    clearFieldError();
    draft = annotationDraft(value, options);
    reason = '';
    conflict = false;
    latest = null;
    error = '';
  }

  async function goNext(skipDirtyCheck = false) {
    if (navigatingNext || saving || loading) return;
    if (!skipDirtyCheck && (dirty || Boolean(reason.trim()))) {
      if (!window.confirm('有未保存的改动。要放弃改动并切换站点吗？')) return;
    }

    // 预加载已就绪时同步瞬切，并在同一点击手势内联动右侧预览窗
    if (prefetched && prefetched.short_id !== detail.short_id) {
      const nextDetail = prefetched;
      prefetched = null;
      switchToDetail(nextDetail);
      return;
    }

    navigatingNext = true;
    message = '';
    error = '';
    try {
      const queue = mode;
      const result = await requestNextAnnotation(queue, detail.short_id);
      if (result.kind === 'ready') {
        const detailResult = await requestAnnotation(result.shortId);
        if (detailResult.kind === 'ready' && eligiblePending(detailResult.detail, queue)) {
          switchToDetail(detailResult.detail);
        } else if (detailResult.kind === 'ready') {
          message = '该站点已退出当前队列，请重新抽取。';
          void prefetchNext(detail.short_id);
        } else {
          error = annotationFailure(detailResult.status, 'load');
        }
      } else if (result.kind === 'empty') {
        message = `没有更多待完成${annotationModeLabels[mode]}的站点。`;
      } else {
        error = annotationFailure(result.status, 'load');
      }
    } finally {
      navigatingNext = false;
    }
  }

  function clearFieldError() {
    if (fieldError) showFieldIssue(formElement, fieldError, '', false);
    fieldError = '';
  }

  async function revealIssue(
    issue: { readonly field: string; readonly message: string },
    to?: AnnotationMode,
  ) {
    clearFieldError();
    if (to) setMode(to);
    await tick();
    const target = to ? document.getElementById(`annotation-panel-${to}`) : formElement;
    if (target && showFieldIssue(target, issue.field, issue.message)) fieldError = issue.field;
    else error = issue.message;
  }

  async function refreshOptions() {
    const request = ++optionsRequest;
    const result = await requestAnnotationOptions();
    if (result && request === optionsRequest) options = result;
  }

  async function save(event: SubmitEvent) {
    event.preventDefault();
    const submitter = event.submitter;
    const andNext = submitter instanceof HTMLButtonElement && submitter.value === 'save-and-next';
    if (!ready || !patch || saving || loading || navigatingNext || conflict) return;
    clearFieldError();
    message = '';
    error = '';
    const basicIssue = validateBasicAnnotation(draft, detail, options, patch);
    if (basicIssue) {
      await revealIssue(basicIssue, 'basic');
      return;
    }
    if (patch.outgoing && canAnnotateMode('friends', draft.blog_status)) {
      const invalid = draft.outgoing.findIndex((link) => {
        const url = URL.parse(link.target_url.trim());
        return !url || !['http:', 'https:'].includes(url.protocol);
      });
      if (invalid >= 0) {
        await revealIssue(
          { field: `outgoing-${draft.outgoing[invalid]?.key}`, message: '请填写有效的友链地址。' },
          'friends',
        );
        return;
      }
    }
    const nextLinkPage = patch.resources?.find((item) => item.kind === 'LINK_PAGE')?.url;
    const oldLinkPage = detail.resources.find((item) => item.kind === 'LINK_PAGE')?.url;
    if (nextLinkPage && nextLinkPage !== oldLinkPage) {
      const url = URL.parse(nextLinkPage);
      if (!url || !['http:', 'https:'].includes(url.protocol)) {
        await revealIssue(
          { field: 'annotation-link-page', message: '请填写有效的友链页地址。' },
          'friends',
        );
        return;
      }
    }
    if (utf8Length(reason.trim()) > 2000) {
      await revealIssue({ field: 'reason', message: '变更原因最多 2000 字节。' });
      return;
    }
    if (andNext && unsavedClassification) {
      await revealIssue(
        { field: 'classification', message: '请选择二级分类，或恢复原分类。' },
        'basic',
      );
      return;
    }
    if (
      patch.blog_status === 'NON_BLOG' &&
      !window.confirm(
        '标记为非博客会移除所有指向本站和从本站出发的友链，并保存一份供复核的快照。确定继续吗？',
      )
    )
      return;
    if (
      hasIneligibleChanges &&
      !window.confirm('新分类下有些阶段不适用。要放弃这些阶段的改动并保存其余内容吗？')
    )
      return;
    saving = true;
    latest = null;
    message = '';
    error = '';
    let saved = false;
    let saveIssue: ReturnType<typeof basicAnnotationIssue> = null;
    const pendingClassification = unsavedClassification
      ? draft.tags.filter((tag) => tag.role === 'PRIMARY' || tag.role === 'SECONDARY')
      : null;
    const addsCatalogEntries =
      patch.tags?.some((tag) => 'name' in tag) ||
      patch.program?.some((program) => Boolean(program.suggested_name));
    try {
      const result = await requestAnnotation(detail.short_id, patch);
      if (result.kind === 'ready') {
        replaceDraft(result.detail);
        if (pendingClassification) {
          draft.tags = [
            ...draft.tags.filter((tag) => tag.role === 'TERTIARY'),
            ...pendingClassification,
          ];
        }
        if (addsCatalogEntries) void refreshOptions();
        message = pendingClassification ? '已保存。尚未选完的分类仍在表单中。' : '标注已保存。';
        saved = true;
      } else if ((saveIssue = basicAnnotationIssue(result.code))) {
        // Field errors are displayed after the fieldset is re-enabled.
      } else if (result.code === 'site_url_purpose_conflict') {
        const field =
          patch.url !== undefined
            ? 'url'
            : patch.feeds
              ? 'feeds'
              : draft.sitemap.trim() !==
                  (detail.resources.find((item) => item.kind === 'SITEMAP')?.url ?? '')
                ? 'sitemap'
                : null;
        const issue = '主页、Feed、Sitemap 和友链页需要使用不同的地址。';
        if (field) saveIssue = { field, message: issue };
        else error = issue;
      } else if (result.code === 'friend_endpoint_excluded') {
        error = '友链包含已标为非博客的站点，请移除该友链后重试。';
      } else if (result.status === 409) {
        conflict = true;
      } else {
        error = annotationFailure(result.status, 'save');
      }
    } finally {
      saving = false;
    }
    if (saveIssue) await revealIssue(saveIssue, 'basic');
    if (saved && andNext) {
      await goNext(true);
    }
  }

  async function loadLatest() {
    if (loading || saving) return;
    loading = true;
    message = '';
    error = '';
    try {
      const result = await requestAnnotation(detail.short_id);
      if (result.kind === 'ready') latest = result.detail;
      else error = annotationFailure(result.status, 'load');
    } finally {
      loading = false;
    }
  }
</script>

<div class="grid min-w-0 gap-6">
  {#if detail.pending_audit_id}
    <div class={warningClass}>
      <p>此站点有待审核的申请。</p>
      {#if canReview}
        <a class={linkClass} href={`/management/site-submissions/${detail.pending_audit_id}`}>
          查看待审核申请
        </a>
      {/if}
    </div>
  {/if}

  <form
    bind:this={formElement}
    class="grid min-w-0 gap-6"
    method="post"
    autocomplete="off"
    novalidate
    oninput={clearFieldError}
    onchange={clearFieldError}
    onsubmit={save}
  >
    <fieldset class="grid min-w-0 gap-6" disabled={saving}>
      <section class={sectionClass} aria-labelledby="annotation-core">
        <div
          class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b border-line pb-3"
        >
          <div class="min-w-0">
            <h2 id="annotation-core" class="text-lg font-semibold wrap-anywhere">
              {draft.name || detail.short_id}
            </h2>
            <p class="text-sm wrap-anywhere text-fg-muted">{draft.url}</p>
          </div>
          <div class="flex flex-wrap items-center gap-3">
            {#if siteHref}
              <button
                class={buttonClass}
                type="button"
                disabled={!ready}
                onclick={() => openInPreview(siteHref, { focus: true, enableLink: true })}
              >
                {previewLinked ? '右窗联动中 · 打开站点' : '右侧预览窗 ↗'}
              </button>
              <a class={linkClass} href={siteHref} target="_blank" rel="noopener noreferrer">
                新标签页 ↗
              </a>
            {/if}
            <button
              class={buttonClass}
              type="button"
              disabled={!ready || saving || loading || navigatingNext}
              onclick={() => goNext()}
            >
              {navigatingNext ? '正在抽取…' : '下一个站点 →'}
            </button>
          </div>
        </div>
        {#if previewNotice}
          <p class="text-sm text-warning-fg" role="status">{previewNotice}</p>
        {/if}
      </section>

      <AnnotationModes
        {mode}
        {detail}
        complete={draft.complete}
        onSelect={setMode}
        disabled={!ready || loading || navigatingNext}
      />

      {#each annotationModes as stage (stage)}
        <div
          id={`annotation-panel-${stage}`}
          role="tabpanel"
          aria-labelledby={`annotation-mode-${stage}`}
          tabindex="0"
          hidden={mode !== stage}
        >
          {#if mode === stage}
            {#if !canAnnotateMode(stage, draft.blog_status)}
              <p class={warningClass}>
                {stage === 'basic' ? '基础信息仅适用于博客。' : '友链标注适用于博客和混合站点。'}
              </p>
            {:else if stage === 'quick'}
              <AnnotationQuick bind:draft />
            {:else if stage === 'friends'}
              <AnnotationFriends
                bind:draft
                {detail}
                {allocateKey}
                onPreview={(url) => openInPreview(url, { focus: true, enableLink: true })}
              />
            {:else}
              <AnnotationBasic bind:draft {detail} {options} {unsavedClassification} />
            {/if}
          {/if}
        </div>
      {/each}

      <section class={sectionClass} aria-labelledby="annotation-save">
        <h2 id="annotation-save" class="text-lg font-semibold">保存标注</h2>
        <label class={fieldClass}>
          变更原因（选填）<input
            class={inputClass}
            bind:value={reason}
            name="reason"
            data-max-bytes="2000"
          />
        </label>
        <div class="flex flex-wrap items-center justify-between gap-3">
          <p class="text-sm text-fg-muted">
            修订号 {detail.revision}{dirty ? ' · 有未保存的改动' : ''}
          </p>
          <div class="flex flex-wrap items-center gap-3">
            <button
              class={primaryClass}
              type="submit"
              value="save"
              disabled={!ready || !patch || loading || navigatingNext || conflict}
            >
              {saving ? '保存中…' : '保存标注'}
            </button>
            <button
              class={buttonClass}
              type="submit"
              value="save-and-next"
              disabled={!ready || !patch || loading || navigatingNext || conflict}
            >
              {saving ? '保存中…' : navigatingNext ? '正在抽取…' : '保存并下一个 →'}
            </button>
          </div>
        </div>
      </section>
    </fieldset>
  </form>

  {#if message}<p
      class="rounded-md border border-success bg-success-bg p-3 text-sm text-success-fg"
      role="status"
    >
      {message}
    </p>{/if}
  {#if error}<p
      class="rounded-md border border-danger bg-danger-bg p-3 text-sm text-danger-fg"
      role="alert"
    >
      {error}
    </p>{/if}
  {#if conflict}
    <div class={warningClass}>
      <p role="alert">站点已更新。你的改动仍在表单中。请查看最新保存值，再决定是否载入。</p>
      <div class="flex flex-wrap gap-3">
        <button class={buttonClass} type="button" disabled={loading} onclick={loadLatest}>
          {loading ? '正在加载…' : '查看最新保存值'}
        </button>
      </div>
    </div>
  {:else if error && patch && !latest}
    <div>
      <button class={buttonClass} type="button" disabled={loading || saving} onclick={loadLatest}>
        {loading ? '正在加载…' : '查看已保存值'}
      </button>
    </div>
  {/if}
  {#if latest}
    <section class={sectionClass} aria-labelledby="annotation-latest">
      <h2 id="annotation-latest" class="text-lg font-semibold">最新保存值</h2>
      <p class="text-sm text-fg-muted">
        修订号 {latest.revision} · {annotationTime(latest.updated_at)}
      </p>
      <AnnotationValues values={{ ...latest }} />
      <div class="flex flex-wrap gap-3">
        <button
          class={buttonClass}
          type="button"
          disabled={loading || saving}
          onclick={() => {
            if (latest) replaceDraft(latest);
          }}
        >
          放弃当前改动并载入最新值
        </button>
        <button
          class={buttonClass}
          type="button"
          onclick={() => {
            latest = null;
          }}
        >
          关闭已保存值
        </button>
      </div>
    </section>
  {/if}
</div>
