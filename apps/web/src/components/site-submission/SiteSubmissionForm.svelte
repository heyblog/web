<!-- allow: SIZE_OK — the existing multi-step form keeps field bindings and submission transitions in one island. -->
<script lang="ts">
  import { onDestroy, onMount, tick, untrack } from 'svelte';

  import { accountRequest } from '@/api/site-management/site-management.browser';
  import { parseEditableSite } from '@/api/site-submission/site-snapshot';
  import {
    requestSubmissionOptions,
    requestSubmissionSnapshot,
  } from '@/api/site-submission/site-submission.browser';
  import type {
    AuditAction,
    PublicSnapshot,
    SubmissionOptions,
    SubmissionResult,
  } from '@/api/site-submission/site-submission.types';
  import { formFeedback, showFieldIssue } from '@/application/forms/field-feedback.browser';
  import { createSiteAvailability } from '@/application/site-submission/site-availability.controller.svelte';
  import {
    problemDetail,
    SiteSubmissionProblem,
    submitForm,
  } from '@/application/site-submission/site-submission.api.browser';
  import {
    buildSubmissionPayload,
    emptySubmission,
  } from '@/application/site-submission/site-submission.browser';
  import { applySnapshot } from '@/application/site-submission/site-submission.snapshot.browser';
  import {
    type AccountSubmissionContact,
    submissionStepCount,
    validateSubmissionStep,
  } from '@/application/site-submission/site-submission.validation';
  import InlineAlert from '@/components/feedback/InlineAlert.svelte';
  import SubmissionReceipt from '@/components/site-management/SubmissionReceipt.svelte';

  import FeedEditor from './FeedEditor.svelte';
  import ProgramPicker from './ProgramPicker.svelte';
  import SiteDetailsStep from './SiteDetailsStep.svelte';
  import SiteResolver from './SiteResolver.svelte';
  import SubmissionActions from './SubmissionActions.svelte';
  import SubmissionConfirmation from './SubmissionConfirmation.svelte';
  import SubmissionStepper from './SubmissionStepper.svelte';
  import SubmissionSuccess from './SubmissionSuccess.svelte';
  import SubmissionSummary from './SubmissionSummary.svelte';
  import TagPicker from './TagPicker.svelte';
  interface Props {
    action: AuditAction;
    onsubmitted?: () => void;
    management?: PublicSnapshot & { revision: number; short_id: string };
    initialShortId?: string;
    accountEndpoint?: string;
    initialVerifiedAddress?: string;
    accountContact?: AccountSubmissionContact;
  }
  let {
    action,
    onsubmitted,
    management,
    initialShortId = '',
    accountEndpoint = '',
    accountContact,
    initialVerifiedAddress,
  }: Props = $props();
  const contact = $derived(
    management
      ? { name: '', email: null }
      : accountEndpoint
        ? (accountContact ?? { name: '', email: null })
        : undefined,
  );
  let form = $state({
    ...emptySubmission({
      // 已登录账号未绑定邮箱时复选框禁用，默认关闭邮件通知避免阻塞提交。
      notifyByEmail: untrack(() => Boolean(contact?.email)),
    }),
    siteShortId: '',
  });
  let options = $state.raw<SubmissionOptions>({
    tags: [],
    components: [],
    program_dependencies: [],
    private_program_id: '',
  });
  let currentStep = $state(0);
  let formElement = $state<HTMLFormElement>();
  let furthestStep = $state(0);
  let pending = $state(false);
  let baseline = $state(untrack(() => JSON.stringify(form)));
  let dirty = $derived(JSON.stringify(form) !== baseline);
  const controller = new AbortController();
  const availability = createSiteAvailability();
  const addressContext = $derived({
    url: form.url,
    currentSiteShortID: action === 'UPDATE' ? form.siteShortId : '',
  });
  $effect(() => availability.setContext(addressContext));
  onDestroy(() => {
    controller.abort();
    availability.dispose();
  });
  let resolving = $state(true);
  let loaded = $state(false);
  let saved = $state(false);
  let alternative = $state('');
  let loadedSite = $state.raw<PublicSnapshot>();
  const allowRelist = $derived(
    action === 'CREATE' && (!accountEndpoint || accountEndpoint === 'site-submissions'),
  );
  const relist = $derived(allowRelist && availability.relist);

  let error = $state('');
  let showFinalValidation = $state(false);
  let result = $state.raw<SubmissionResult | null>(null);
  let detailAction = $derived(action === 'CREATE' || action === 'UPDATE');
  let labels = $derived(
    detailAction
      ? ['站点资料', '订阅资源', '分类程序', management ? '确认保存' : '确认提交']
      : ['选择站点', '确认提交'],
  );
  let stepCount = $derived(submissionStepCount(action));

  onMount(() => {
    void loadOptions();
  });
  async function loadOptions() {
    resolving = true;
    error = '';
    try {
      const response = await requestSubmissionOptions();
      if (!response.ok) {
        error = await problemDetail(response);
        return;
      }
      options = (await response.json()) as SubmissionOptions;
      loaded = true;
      if (management) {
        applySnapshot(form, management, options);
        baseline = JSON.stringify(form);
      } else if (initialShortId && action !== 'CREATE') await resolveSite(initialShortId);
    } catch {
      loaded = false;
      error = '资料加载失败，请重试。';
    } finally {
      resolving = false;
    }
  }
  async function resolveSite(siteShortID: string) {
    availability.clear();
    resolving = true;
    error = '';
    form.siteShortId = '';
    alternative = '';
    loadedSite = undefined;
    furthestStep = 0;
    try {
      const response = await requestSubmissionSnapshot(siteShortID, {
        account: Boolean(accountEndpoint),
        signal: controller.signal,
      });
      if (!response.ok) {
        error = await problemDetail(response);
        return;
      }
      const snapshot = parseEditableSite(await response.json(), siteShortID);
      if (!accountEndpoint && snapshot.owned) {
        error = '站点已认证，仅站长可在个人区提交变更。';
        return;
      }
      if (snapshot.blocker === 'redirected') {
        error = '原站已重定向，请选择目标站点提交变更。';
        return;
      }
      if (snapshot.blocker === 'pending') {
        error = '该站点已有申请待审，请在处理完成后再提交。';
        return;
      }
      if (action === 'RESTORE' && snapshot.visibility !== 'REMOVED') {
        error = '站点未下架，无需申请恢复。';
        return;
      }
      if ((action !== 'RESTORE' || snapshot.former) && snapshot.visibility === 'REMOVED') {
        error = '站点已下架。访客可在新增收录中申请重新收录，原站长可在个人区申请恢复。';
        alternative = '/site/submissions/new';
        return;
      }
      applySnapshot(form, snapshot, options);
      loadedSite = snapshot;
      baseline = JSON.stringify(form);
      if (accountEndpoint && initialVerifiedAddress && siteShortID === initialShortId)
        form.url = initialVerifiedAddress;
    } catch {
      error = '无法读取站点，请重试。';
      form.siteShortId = '';
    } finally {
      resolving = false;
    }
  }
  function clearError(): void {
    error = '';
    showFinalValidation = false;
  }
  async function presentError(
    message: string,
    finalValidation = false,
    field?: string,
  ): Promise<void> {
    error = management && field === 'reason' ? message.replace('申请原因', '修改原因') : message;
    showFinalValidation = finalValidation;
    await tick();
    if (!formElement) return;
    if (field && showFieldIssue(formElement, field, error)) return;
    document.querySelector<HTMLElement>('[data-submission-alert]')?.focus();
  }
  async function nextStep(): Promise<void> {
    if (!loaded || pending || availability.checking || resolving) return;
    const validation = validateSubmissionStep(action, form, currentStep, contact);
    if (!validation.valid) {
      await presentError(validation.message, false, validation.field);
      return;
    }
    if (detailAction && currentStep === 0 && !(await confirmAvailability())) {
      return;
    }
    clearError();
    currentStep = Math.min(currentStep + 1, stepCount - 1);
    furthestStep = Math.max(furthestStep, currentStep);
    document.querySelector<HTMLElement>('[data-submission-workspace]')?.focus();
  }
  async function confirmAvailability(force = false): Promise<boolean> {
    const available = await availability.check(addressContext, force);
    if (!available && relist) return true;
    if (!available) {
      currentStep = 0;
      await tick();
      document.getElementById('site-address-availability')?.focus();
    }
    return available;
  }
  async function handleSubmit(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    if (!loaded || pending || availability.checking || resolving) return;
    for (let step = 0; step < stepCount; step += 1) {
      const validation = validateSubmissionStep(action, form, step, contact);
      if (!validation.valid) {
        currentStep = step;
        furthestStep = Math.max(furthestStep, step);
        await presentError(validation.message, step === stepCount - 1, validation.field);
        return;
      }
    }
    if (management && currentStep !== stepCount - 1) {
      currentStep = stepCount - 1;
      furthestStep = currentStep;
      return;
    }
    if (
      management &&
      !window.confirm(
        `立即保存「${form.name}」的修改？\n${form.url}\n修改将直接生效，不会提交审核。`,
      )
    )
      return;
    pending = true;
    clearError();
    try {
      if (detailAction && !(await confirmAvailability(true))) return;
      if (management) {
        const { site, reason } = buildSubmissionPayload(form, action);
        const response = await accountRequest('sites/' + management.short_id, {
          method: 'PATCH',
          management: true,
          body: { site, reason, expected_revision: management.revision },
          signal: controller.signal,
        });
        if (!response.ok) {
          await presentError(await problemDetail(response));
          return;
        }
        saved = true;
        return;
      }
      result = await submitForm(action, form, {
        accountEndpoint,
        relist,
        signal: controller.signal,
      });
      onsubmitted?.();
    } catch (caught) {
      if (
        detailAction &&
        caught instanceof SiteSubmissionProblem &&
        caught.code === 'site_address_conflict'
      ) {
        currentStep = 0;
        if (!(await confirmAvailability(true))) return;
      }
      await presentError(
        caught instanceof SiteSubmissionProblem
          ? caught.message
          : management
            ? '无法确认保存结果，请先查看变更记录。'
            : '无法确认提交结果，请先查看申请记录。',
      );
    } finally {
      pending = false;
    }
  }
</script>

<svelte:window
  onbeforeunload={(event) => {
    if ((accountEndpoint || management) && dirty && !result && !saved) event.preventDefault();
  }}
/>

{#if saved}<p role="status" class="text-sm text-success-fg">
    修改已生效。<button type="button" class="underline" onclick={() => location.reload()}>
      刷新查看最新资料
    </button>
  </p>
{:else if !loaded || ((accountEndpoint || management) && action !== 'CREATE' && !form.siteShortId)}
  {#if error}<p role="alert" class="text-sm text-danger-fg">{error}</p>
    <button type="button" class="text-tint-fg underline" onclick={loadOptions}>
      重新加载
    </button>{:else}<p role="status">正在读取资料…</p>{/if}
{:else if result && accountEndpoint}
  <SubmissionReceipt {result} />
{:else if result}<SubmissionSuccess {result} />{:else}
  <form bind:this={formElement} use:formFeedback class="grid min-w-0 gap-6" onsubmit={handleSubmit}>
    {#if accountEndpoint && initialVerifiedAddress}<p
        class="rounded-md bg-tint p-4 text-sm text-tint-fg"
      >
        已填入验证地址，请核对资料并提交更新申请。
      </p>{/if}
    <SubmissionStepper
      {labels}
      current={currentStep}
      furthest={furthestStep}
      onchange={(step) => {
        if (!loaded || pending || availability.checking || resolving) return;
        currentStep = step;
        clearError();
      }}
    />
    <div class="grid min-w-0 items-start gap-6 lg:grid-cols-[minmax(0,1fr)_15rem]">
      <fieldset
        class="grid min-w-0 gap-6 rounded-md border border-line bg-surface p-5 sm:p-6"
        disabled={pending || availability.checking || (Boolean(accountEndpoint) && resolving)}
        aria-busy={pending || availability.checking}
        tabindex="-1"
        data-submission-workspace
      >
        <legend class="sr-only">{management ? '编辑站点' : '站点申请'}</legend>
        {#if currentStep === 0}
          {#if action !== 'CREATE' && !accountEndpoint && !management}<div
              data-field-group="siteShortId"
            >
              <SiteResolver
                initialQuery={initialShortId}
                {resolving}
                onresolve={resolveSite}
                onclear={() => {
                  availability.clear();
                  loadedSite = undefined;
                  alternative = '';
                  clearError();
                  form.siteShortId = '';
                  furthestStep = 0;
                }}
              />
            </div>{/if}
          {#if loadedSite && !detailAction}<p class="text-sm break-all">
              已选择：{loadedSite.name} · {loadedSite.normalized_host}{loadedSite.base_path}
            </p>{/if}
          {#if detailAction && (action === 'CREATE' || form.siteShortId)}
            <SiteDetailsStep
              bind:form
              {availability}
              {allowRelist}
              purpose={action === 'CREATE' ? 'CREATE' : 'UPDATE'}
              oncheck={() => confirmAvailability(true)}
            />
          {/if}
        {:else if currentStep === 1 && detailAction}<FeedEditor
            url={form.url}
            bind:feeds={form.feeds}
            bind:sitemap={form.sitemap}
            bind:linkPage={form.linkPage}
          />
        {:else if currentStep === 2 && detailAction}
          <TagPicker bind:form options={options.tags} />
          <div class="border-t border-line pt-6">
            <ProgramPicker
              bind:program={form.program}
              options={options.components}
              dependencyRelations={options.program_dependencies}
              privateProgramID={options.private_program_id}
            />
          </div>
        {:else}
          {#if management}
            <h2 class="text-lg font-semibold">核对修改</h2>
            <p class="text-sm text-warning-fg">
              保存后立即生效，不会创建申请。修改会记入变更记录，后续变更可能导致无法回滚。当前修订：{management.revision}
            </p>
            <dl class="grid gap-2 text-sm break-all">
              {#each [['站名', management.name, form.name], ['主页', management.scheme + '://' + management.normalized_host + management.base_path, form.url], ['简介', management.summary, form.summary], ['AI 运营', management.is_ai_operated ? '是' : '否', form.isAiOperated ? '是' : '否'], ['标签', management.tags
                    .map((t) => t.name)
                    .join('、'), form.tags
                    .map((t) => t.name)
                    .join('、')], ['订阅源', management.feeds
                    .map((t) => t.url)
                    .join('、'), form.feeds
                    .map((t) => t.url)
                    .join('、')], ['资源', management.resources
                    .map((t) => t.url)
                    .join('、'), [form.sitemap, form.linkPage]
                    .filter(Boolean)
                    .join('、')], ['站点程序', management.components.find((t) => t.role === 'SITE_PROGRAM')?.name, form.program.kind === 'none' ? '' : form.program.name]] as row (row[0])}
                <div>
                  <dt class="font-medium">{row[0]}</dt>
                  <dd>
                    {row[1] || '无'}{#if row[1] !== row[2]}
                      → {row[2] || '无'}{/if}
                  </dd>
                </div>
              {/each}
            </dl>
            <label>
              修改原因<textarea
                class="mt-2 min-h-24 w-full rounded-md border border-line-strong p-3"
                bind:value={form.reason}
                name="reason"
                required
                data-max-bytes="2000"></textarea>
            </label>
          {:else}
            {#if relist}<p class="text-sm text-tint-fg">
                重新收录将沿用原站点，不恢复原站长权限。
              </p>{/if}
            <SubmissionConfirmation
              {action}
              accountContact={contact}
              bind:form
              validationVisible={showFinalValidation}
              onchange={clearError}
            />{/if}
        {/if}
        {#if error}<InlineAlert tone="danger">
            {error}
            {#if alternative}<a class="underline" href={alternative}>新增收录</a>{/if}
            {#if management}<button
                type="button"
                class="underline"
                onclick={() => location.reload()}
              >
                重新加载（放弃当前草稿）
              </button>{/if}
          </InlineAlert>{:else if resolving && accountEndpoint}<p
            class="text-sm text-fg-muted"
            role="status"
          >
            正在读取站点资料…
          </p>{/if}
        <SubmissionActions
          {currentStep}
          {stepCount}
          {pending}
          submitLabel={management ? '立即保存' : relist ? '申请重新收录' : '提交申请'}
          checking={availability.checking ||
            resolving ||
            (action !== 'CREATE' && !form.siteShortId)}
          onnext={nextStep}
          onback={() => {
            currentStep -= 1;
            clearError();
          }}
        />
      </fieldset>
      <SubmissionSummary {form} />
    </div>
  </form>{/if}
