<script lang="ts">
  import { onMount, tick, untrack } from 'svelte';

  import {
    requestAnnotation,
    requestAnnotationOptions,
    requestNextAnnotation,
  } from '@/api/site-annotation/annotation.browser';
  import {
    type AnnotationDetail,
    type AnnotationFriendSite,
    type AnnotationMode,
    annotationModes,
    type AnnotationOptions,
  } from '@/api/site-annotation/annotation.types';
  import { annotationMode } from '@/api/site-annotation/annotation-contract';
  import { showFieldIssue } from '@/application/forms/field-feedback.browser';
  import {
    annotationChanges,
    type AnnotationDraft,
    annotationDraft,
  } from '@/application/site-annotation/annotation-draft';
  import {
    attachFriendIssues,
    stageFriend,
  } from '@/application/site-annotation/annotation-friends';
  import {
    protectAnnotationExit,
    savePrompt,
  } from '@/application/site-annotation/annotation-navigation.browser';
  import { createAnnotationPreview } from '@/application/site-annotation/annotation-preview.browser';
  import {
    type AnnotationRecovery,
    readAnnotationDraft,
    storeAnnotationDraft,
  } from '@/application/site-annotation/annotation-session.browser';
  import {
    basicAnnotationIssue,
    validateBasicAnnotation,
  } from '@/application/site-annotation/annotation-validation';
  import {
    annotationDetailPath,
    annotationFailure,
    annotationModeLabels,
    annotationTime,
    canAnnotateMode,
    eligiblePending,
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
  import AnnotationDialog from './AnnotationDialog.svelte';
  import AnnotationFriends from './AnnotationFriends.svelte';
  import AnnotationModes from './AnnotationModes.svelte';
  import AnnotationQuick from './AnnotationQuick.svelte';
  import AnnotationValues from './AnnotationValues.svelte';
  import FriendAdmission from './FriendAdmission.svelte';

  let {
    actorId,
    initial,
    options: initialOptions,
    canReview,
    canManageTaxonomy,
    initialMode,
  }: {
    actorId: string;
    initial: AnnotationDetail;
    options: AnnotationOptions | null;
    canReview: boolean;
    canManageTaxonomy: boolean;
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
  let dialog: AnnotationDialog;
  let friends = $state<AnnotationFriends>();
  let admission = $state<{ url: string; key: number; source: string } | null>(null);
  function admitted(site: AnnotationFriendSite) {
    if (!admission || admission.source !== detail.short_id) return;
    const key = admission.key;
    stageFriend(draft, key, site.url, site);
    admission = null;
    message = '已公开收录「' + site.name + '」。新增的友链需保存标注后生效。';
    void refreshOptions();
    void friends?.reveal(key);
  }
  let recovery = $state.raw<AnnotationRecovery | null>(null);
  let storageFailed = $state(false);
  let historyIndex = 0;
  const preview = createAnnotationPreview();
  let previewLinked = $state(false);
  let previewNotice = $state('');
  let prefetched = '';
  let navigation = 0;
  let prefetchToken = 0;
  let nextKey = -1;

  const { patch, hasIneligibleChanges, unsavedClassification } = $derived(
    annotationChanges(draft, detail, reason, options),
  );
  const dirty = $derived(Boolean(patch || hasIneligibleChanges || unsavedClassification));
  const hasDraft = $derived(dirty || Boolean(reason.trim()) || Boolean(recovery));
  const busy = $derived(saving || loading || navigatingNext);
  const siteHref = $derived(externalHref(draft.url));

  $effect(() => {
    if (!ready || recovery) return;
    const snapshot = hasDraft ? { draft, mode, reason } : null;
    storageFailed = !storeAnnotationDraft(actorId, detail, snapshot);
  });

  function checkRecovery() {
    recovery = readAnnotationDraft(actorId, detail, draft);
    if (recovery && !recovery.stale) void recoverDraft();
  }

  async function recoverDraft() {
    const saved = recovery;
    if (!saved) return;
    if (saved.stale) {
      if ((await confirmDiscard('丢弃草稿')) && saved === recovery) recovery = null;
      return;
    }
    const choice = await dialog.ask({
      title: '恢复未保存的标注？',
      message: '此标签页中有该站点的草稿。恢复后可继续编辑，保存后才会生效。',
      action: '恢复草稿',
      recover: true,
    });
    if (choice === 'cancel' || saved !== recovery) return;
    recovery = null;
    if (choice === 'accept') {
      draft = saved.draft;
      reason = saved.reason;
      setMode(saved.mode);
    }
  }

  async function confirmDiscard(action: string) {
    return (
      (await dialog.ask({
        title: '放弃未保存的改动？',
        message: '当前站点的草稿也会被清除。',
        action,
      })) === 'accept'
    );
  }

  function externalHref(value: string): string | null {
    const trimmed = value.trim();
    return /^https?:\/\//i.test(trimmed) ? trimmed : null;
  }

  function setMode(nextMode: AnnotationMode, updateURL = true) {
    if (mode === nextMode) return;
    mode = nextMode;
    if (updateURL) {
      window.history.replaceState(
        { shortId: detail.short_id, historyIndex },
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

  function closePreview() {
    preview.close();
    previewLinked = false;
    previewNotice = '';
  }

  function openInPreview(url: string | null, trigger: 'manual' | 'linked' = 'manual') {
    if (!url) {
      closePreview();
      return;
    }
    const result = preview.open(url, trigger);
    previewLinked = result === 'opened';
    if (result === 'disconnected') {
      previewNotice = '右侧预览窗已断开联动。请关闭残留窗口，点击「右侧预览窗」重新开启。';
    } else if (result === 'blocked') {
      previewNotice = '浏览器拦截了右侧预览窗，请允许本站弹窗后重试。';
    } else {
      previewNotice = result === 'invalid' ? '预览地址无效，请检查网址。' : '';
    }
  }

  async function prefetchNext(excludeShortId: string) {
    const token = ++prefetchToken;
    prefetched = '';
    const queue = mode;
    const nextResult = await requestNextAnnotation(queue, excludeShortId);
    if (token !== prefetchToken) return;
    if (nextResult.kind !== 'ready') return;
    // 只预取候选 ID，切换时重新读取站点的权限和待审状态。
    prefetched = nextResult.shortId;
  }

  function switchToDetail(nextDetail: AnnotationDetail, options?: { pushHistory?: boolean }) {
    replaceDraft(nextDetail);
    message = '';
    previewNotice = '';
    syncHistoryLink(nextDetail.short_id);
    if (options?.pushHistory !== false) {
      window.history.pushState(
        { shortId: nextDetail.short_id, historyIndex: ++historyIndex },
        '',
        annotationDetailPath(nextDetail.short_id, mode),
      );
    }
    if (previewLinked) openInPreview(externalHref(nextDetail.url), 'linked');
    checkRecovery();
    window.scrollTo({ top: 0, behavior: 'auto' });
    void prefetchNext(nextDetail.short_id);
  }

  onMount(() => {
    checkRecovery();
    ready = true;
    syncHistoryLink(detail.short_id);
    historyIndex = window.history.state?.historyIndex ?? 0;
    window.history.replaceState(
      { shortId: detail.short_id, historyIndex },
      '',
      window.location.href,
    );
    void prefetchNext(detail.short_id);

    const onPopState = async (event: PopStateEvent) => {
      const match = /^\/annotation\/([^/]+)\/?$/u.exec(window.location.pathname);
      const targetId = match?.[1] ? decodeURIComponent(match[1]) : '';
      if (!targetId) return;
      const token = ++navigation;
      loading = false;
      navigatingNext = false;
      const nextMode = annotationMode(new URLSearchParams(window.location.search).get('mode'));
      const targetIndex = event.state?.historyIndex ?? historyIndex;
      if (targetId === detail.short_id) {
        historyIndex = targetIndex;
        setMode(nextMode, false);
        return;
      }
      const blocked = saving || (hasDraft && !(await confirmDiscard('放弃并切换')));
      if (token !== navigation) return;
      if (blocked) {
        if (historyIndex !== targetIndex) window.history.go(historyIndex - targetIndex);
        else
          window.history.replaceState(
            { shortId: detail.short_id, historyIndex },
            '',
            annotationDetailPath(detail.short_id, mode),
          );
        return;
      }
      loading = true;
      void requestAnnotation(targetId).then((result) => {
        if (token !== navigation) return;
        loading = false;
        if (result.kind === 'ready') {
          historyIndex = targetIndex;
          mode = nextMode;
          switchToDetail(result.detail, { pushHistory: false });
        } else {
          closePreview();
          window.location.reload();
        }
      });
    };
    // A restored document may still contain a discarded draft or a previous account.
    const onPageShow = (event: PageTransitionEvent) => {
      if (event.persisted) window.location.reload();
    };
    window.addEventListener('pageshow', onPageShow);
    window.addEventListener('popstate', onPopState);
    window.addEventListener('pagehide', closePreview);
    const cleanupGuard = protectAnnotationExit(
      () => ({ dirty: hasDraft, busy }),
      async () => {
        if (!(await confirmDiscard('放弃并离开'))) return false;
        storeAnnotationDraft(actorId, detail, null);
        return true;
      },
    );
    return () => {
      navigation++;
      prefetchToken++;
      window.removeEventListener('pageshow', onPageShow);
      window.removeEventListener('popstate', onPopState);
      window.removeEventListener('pagehide', closePreview);
      closePreview();
      cleanupGuard();
    };
  });

  function allocateKey() {
    return nextKey--;
  }

  function replaceDraft(value: AnnotationDetail) {
    storeAnnotationDraft(actorId, detail, null);
    recovery = null;
    detail = value;
    clearFieldError();
    admission = null;
    draft = annotationDraft(value, options);
    reason = '';
    conflict = false;
    latest = null;
    error = '';
  }

  async function goNext(skipDirtyCheck = false) {
    if (navigatingNext || saving || loading) return;
    if (!skipDirtyCheck && hasDraft && !(await confirmDiscard('放弃并切换'))) return;

    const token = ++navigation;
    const candidate = prefetched;
    prefetched = '';
    prefetchToken++;

    navigatingNext = true;
    message = '';
    error = '';
    try {
      const queue = mode;
      const result =
        candidate && candidate !== detail.short_id
          ? { kind: 'ready' as const, shortId: candidate }
          : await requestNextAnnotation(queue, detail.short_id);
      if (token !== navigation) return;
      if (result.kind === 'ready') {
        const detailResult = await requestAnnotation(result.shortId);
        if (token !== navigation) return;
        if (
          detailResult.kind === 'ready' &&
          detailResult.detail.short_id !== detail.short_id &&
          eligiblePending(detailResult.detail, queue)
        ) {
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
      if (token === navigation) navigatingNext = false;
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
    if (detail.blocker) return;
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
    for (const row of draft.outgoing) delete row.issue;
    let invalidKey: number | undefined;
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
    const prompt = savePrompt(
      detail.blog_status === 'BLOG' &&
        patch.blog_status !== undefined &&
        patch.blog_status !== 'BLOG',
      hasIneligibleChanges,
    );
    if (prompt && (await dialog.ask(prompt)) !== 'accept') return;
    saving = true;
    latest = null;
    message = '';
    error = '';
    let saved = false;
    let saveIssue: ReturnType<typeof basicAnnotationIssue> = null;
    const pendingClassification =
      unsavedClassification && !hasIneligibleChanges && canAnnotateMode('basic', draft.blog_status)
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
        const issue = '地址重复。除友链页可与主页共用地址外，请使用不同的地址。';
        if (field) saveIssue = { field, message: issue };
        else error = issue;
      } else if (result.code === 'friend_endpoint_excluded') {
        invalidKey = attachFriendIssues(draft, result.issues ?? []);
        if (invalidKey === undefined) error = '友链状态已变化，请重新查询目标站点。';
      } else if (result.status === 409) {
        conflict = true;
      } else {
        error = annotationFailure(result.status, 'save');
      }
    } finally {
      saving = false;
    }
    if (invalidKey !== undefined) {
      setMode('friends');
      await tick();
      await friends?.reveal(invalidKey);
    }
    if (saveIssue) await revealIssue(saveIssue, 'basic');
    if (saved && andNext) {
      await goNext(true);
    }
  }

  async function loadLatest() {
    if (loading || saving || navigatingNext) return;
    const token = ++navigation;
    loading = true;
    message = '';
    error = '';
    try {
      const result = await requestAnnotation(detail.short_id);
      if (token !== navigation) return;
      if (result.kind === 'ready') latest = result.detail;
      else error = annotationFailure(result.status, 'load');
    } finally {
      if (token === navigation) loading = false;
    }
  }
</script>

<AnnotationDialog bind:this={dialog} />
{#if admission && options && admission.source === detail.short_id}
  <FriendAdmission
    {options}
    {canManageTaxonomy}
    shortId={detail.short_id}
    url={admission.url}
    onCancel={() => (admission = null)}
    onSuccess={admitted}
  />
{/if}

<div class="grid min-w-0 gap-6">
  {#if recovery?.stale}
    <div class={warningClass}>
      <p role="alert">站点或友链已更新，旧草稿无法直接恢复。请先复制需要保留的内容。</p>
      <details>
        <summary class="cursor-pointer">查看旧草稿</summary>
        <AnnotationValues
          values={{
            ...recovery.draft,
            resources: [
              ...recovery.draft.resources,
              ...(recovery.draft.sitemap ? [{ kind: 'SITEMAP', url: recovery.draft.sitemap }] : []),
            ],
          }}
        />
        {#if recovery.draft.program.kind !== 'none'}<p>
            站点程序 · {recovery.draft.program.name}
          </p>{/if}
        {#if recovery.reason}<p class="wrap-anywhere">变更原因 · {recovery.reason}</p>{/if}
      </details>
      <button class={buttonClass} type="button" onclick={recoverDraft}>丢弃旧草稿</button>
    </div>
  {:else if recovery}
    <div class={warningClass}>
      <p>当前站点有未处理的草稿。</p>
      <button class={buttonClass} type="button" onclick={recoverDraft}>处理草稿</button>
    </div>
  {:else if storageFailed && hasDraft}
    <p class={warningClass} role="alert">无法在此标签页暂存改动。请在刷新前保存标注。</p>
  {/if}
  <a href={'/management/sites/' + detail.short_id + '#history'} class={linkClass}>查看变更与回滚</a>
  {#if detail.blocker}
    <div class={warningClass}>
      <p>
        {detail.blocker === 'pending'
          ? '请先处理待审申请。'
          : detail.blocker === 'owned'
            ? detail.blog_status === 'URL_INVALID'
              ? '站长已认证，请联系审核员核查认证记录。'
              : '站长已认证，请由站长提交变更。'
            : detail.blocker === 'redirected'
              ? '站点已重定向。'
              : '站点已下架。'} 当前仅可查看。
      </p>
      {#if canReview && detail.blocker === 'owned'}
        <a class={linkClass} href={'/management/sites/' + detail.short_id + '#ownership-title'}>
          查看认证记录
        </a>
      {/if}
      {#if canReview && detail.pending_audit_id}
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
              onclick={() => openInPreview(siteHref)}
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
      detail={{ ...detail, blog_status: draft.blog_status }}
      complete={draft.complete}
      onSelect={setMode}
      disabled={!ready || busy || Boolean(recovery)}
    />

    <fieldset
      class="grid min-w-0 gap-6"
      disabled={busy || Boolean(detail.blocker) || Boolean(recovery)}
    >
      {#key detail.short_id}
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
                  {stage === 'basic' ? '基础信息仅适用于博客。' : '友链标注仅适用于博客。'}
                </p>
              {:else if stage === 'quick'}
                <AnnotationQuick bind:draft />
              {:else if stage === 'friends'}
                <AnnotationFriends
                  bind:this={friends}
                  canAdmit={Boolean(options) && detail.blog_status === 'BLOG'}
                  onAdmit={(url, key) => (admission = { url, key, source: detail.short_id })}
                  bind:draft
                  {detail}
                  {allocateKey}
                  onPreview={openInPreview}
                />
              {:else}
                <AnnotationBasic bind:draft {detail} {options} {unsavedClassification} />
              {/if}
            {/if}
          </div>
        {/each}
      {/key}

      {#if !detail.blocker}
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
      {/if}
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
      <button
        class={buttonClass}
        type="button"
        disabled={loading || saving || navigatingNext}
        onclick={loadLatest}
      >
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
          disabled={loading || saving || navigatingNext}
          onclick={async () => {
            if (latest && !busy && (!hasDraft || (await confirmDiscard('放弃并载入')))) {
              replaceDraft(latest);
              if (previewLinked) openInPreview(externalHref(latest.url), 'linked');
            }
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
