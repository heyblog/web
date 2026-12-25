<script lang="ts">
  import { accountRequest } from '@/api/site-management/site-management.browser';
  import type { SubmissionResult } from '@/api/site-submission/site-submission.types';
  import { formFeedback } from '@/application/forms/field-feedback.browser';
  import {
    SiteSubmissionProblem,
    submissionProblem,
    submitForm,
  } from '@/application/site-submission/site-submission.api.browser';
  import { emptySubmission } from '@/application/site-submission/site-submission.browser';
  import {
    dangerClass,
    inputClass,
    primaryClass,
  } from '@/components/management/api-keys/api-keys.styles';

  import SubmissionReceipt from './SubmissionReceipt.svelte';
  let {
    shortId,
    subject,
    revision,
    restore = false,
    changeId = '',
    reinstate = false,
    owner = false,
    email = false,
  }: {
    shortId: string;
    subject?: string;
    revision: number;
    restore?: boolean;
    changeId?: string;
    reinstate?: boolean;
    owner?: boolean;
    email?: boolean;
  } = $props();
  const action = $derived(
    changeId ? (reinstate ? '撤回认证撤销' : '回滚此变更') : restore ? '恢复上架' : '下架站点',
  );
  let busy = $state(false);
  let reason = $state('');
  let evidence = $state('');
  let confirmed = $state(false);
  let success = $state(false);
  let receipt = $state.raw<SubmissionResult | null>(null);
  let error = $state('');
  async function run(event: SubmitEvent) {
    event.preventDefault();
    if (!confirmed || busy || success || !reason.trim() || (reinstate && !evidence.trim())) return;
    error = '';
    busy = true;
    try {
      const path =
        'sites/' +
        shortId +
        '/' +
        (changeId ? 'changes/' + changeId + '/revert' : restore ? 'restorations' : 'deletions');
      if (owner) {
        const form = emptySubmission({ notifyByEmail: email });
        form.reason = reason;
        receipt = await submitForm(restore ? 'RESTORE' : 'DELETE', form, { accountEndpoint: path });
      } else {
        const response = await accountRequest(path, {
          method: 'POST',
          management: true,
          body: {
            expected_revision: revision,
            reason: reason.trim(),
            ...(reinstate ? { evidence: evidence.trim() } : {}),
          },
        });
        if (!response.ok) throw await submissionProblem(response);
      }
      success = true;
    } catch (caught) {
      error =
        caught instanceof SiteSubmissionProblem
          ? caught.message
          : '暂时无法确认操作结果，请刷新查看记录后再试。';
    } finally {
      busy = false;
    }
  }
</script>

{#if receipt}<SubmissionReceipt result={receipt} />
{:else if success}<p class="text-sm text-success-fg" role="status">
    操作已生效。<button class="underline" type="button" onclick={() => location.reload()}>
      刷新查看最新状态
    </button>
  </p>
{:else}
  <details class="rounded-md border border-line p-4">
    <summary class="cursor-pointer font-medium">{owner ? '申请' : ''}{action}</summary>
    <form use:formFeedback class="mt-4 grid gap-4 text-sm" onsubmit={run}>
      {#if subject}<p class="font-medium break-all">{subject} · 修订 {revision}</p>{/if}
      <p class="text-fg-muted">
        {reinstate
          ? '仅在未下架、未改址、没有后续认证时，才可根据证据重新授权原站长。'
          : changeId
            ? '将恢复变更前的站点资料和关联数据，并新增一条记录。不会恢复已撤销的认证。'
            : restore
              ? '站点将重新公开，原站长需要重新认证才能管理。'
              : '站点将停止展示，待验证的认证和未生效的友链推荐将取消。原站长权限会撤销，恢复后需重新认证。'}
      </p>
      {#if !owner}<p class="text-fg-muted">
          操作会记入变更记录。能否回滚取决于后续变更和你的权限。
        </p>{/if}
      <label>
        操作原因<textarea
          class={inputClass}
          name="reason"
          required
          data-max-bytes="2000"
          bind:value={reason}></textarea>
      </label>
      {#if reinstate}<label>
          核验依据<textarea
            class={inputClass}
            name="evidence"
            required
            data-max-bytes="2000"
            bind:value={evidence}></textarea>
        </label>{/if}
      <label class="flex items-center gap-2">
        <input type="checkbox" required bind:checked={confirmed} />{owner
          ? '确认提交，审核通过后生效'
          : '确认操作，提交后立即生效'}
      </label>
      {#if error}<p class="text-danger-fg" role="alert">
          {error}
          <button class="underline" type="button" onclick={() => location.reload()}>
            刷新状态
          </button>
        </p>{/if}
      <button
        type="submit"
        class={restore ? primaryClass : dangerClass}
        disabled={!confirmed || busy || !reason.trim() || (reinstate && !evidence.trim())}
      >
        {busy ? '正在提交…' : owner ? '提交申请' : action}
      </button>
    </form>
  </details>
{/if}
