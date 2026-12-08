<script lang="ts">
  import type { AuditAction } from '@/api/site-submission/site-submission.types';
  import type { EditableSubmission } from '@/application/site-submission/site-submission.browser';
  import type { AccountSubmissionContact } from '@/application/site-submission/site-submission.validation';

  interface Props {
    action: AuditAction;
    form: EditableSubmission;
    validationVisible: boolean;
    onchange: () => void;
    accountContact?: AccountSubmissionContact;
  }

  let { action, form = $bindable(), validationVisible, onchange, accountContact }: Props = $props();
  const contactInvalid = $derived(
    validationVisible &&
      (form.contactName.trim().length > 0 !== form.contactEmail.trim().length > 0 ||
        (form.notifyByEmail && !form.contactEmail.trim())),
  );
</script>

<div class="grid min-w-0 gap-5">
  <div>
    <h2 class="text-xl font-semibold">{action === 'CREATE' ? '提交确认' : '申请说明'}</h2>
    <p class="mt-1 text-sm text-fg-muted">
      {action === 'CREATE' ? '确认联系方式，提交后进入审核。' : '说明申请原因，并确认联系方式。'}
    </p>
  </div>

  {#if action !== 'CREATE'}
    <label class="grid min-w-0 gap-2 text-sm">
      申请原因
      <textarea
        class="min-h-28 min-w-0 rounded-sm border border-line-strong bg-surface p-3"
        bind:value={form.reason}
        oninput={onchange}
        name="reason"
        required
        data-max-bytes="2000"
        aria-describedby="submission-reason-help"></textarea><span
        id="submission-reason-help"
        class="text-xs/normal font-normal text-fg-muted"
      >
        必填，最多 2000 字节。
      </span>
    </label>
  {/if}

  {#if accountContact}
    <div class="grid gap-2 text-sm">
      <h3 class="font-semibold">账号联系方式</h3>
      <p>{accountContact.name}</p>
      {#if accountContact.email}<p class="break-all">{accountContact.email}</p>
        <p class="text-xs text-fg-muted">审核结果将发送至账号绑定的邮箱。</p>
      {:else}<p class="text-xs text-fg-muted">账号尚未绑定邮箱，暂时无法接收审核邮件。</p>{/if}
    </div>
  {:else}<fieldset class="grid min-w-0 gap-3">
      <legend class="text-sm font-semibold">联系方式（选填）</legend>
      <p class="text-xs text-fg-muted" id="contact-requirements">
        称呼和邮箱需要同时填写或同时留空。
      </p>
      <div class="grid min-w-0 items-start gap-4 sm:grid-cols-2">
        <label class="grid min-w-0 gap-1.5 text-sm">
          称呼
          <input
            class="min-h-11 min-w-0 rounded-sm border border-line-strong bg-surface px-3 sm:min-h-10"
            class:border-danger={contactInvalid}
            bind:value={form.contactName}
            aria-invalid={contactInvalid}
            aria-describedby="contact-requirements submission-contactName-help"
            oninput={onchange}
            name="contactName"
            data-max-bytes="100"
          /><span id="submission-contactName-help" class="text-xs/normal font-normal text-fg-muted">
            最多 100 字节。
          </span>
        </label>
        <label class="grid min-w-0 gap-1.5 text-sm">
          邮箱
          <input
            class="min-h-11 min-w-0 rounded-sm border border-line-strong bg-surface px-3 sm:min-h-10"
            class:border-danger={contactInvalid}
            type="email"
            bind:value={form.contactEmail}
            maxlength="320"
            aria-invalid={contactInvalid}
            aria-describedby="contact-requirements"
            oninput={onchange}
            name="contactEmail"
          />
        </label>
      </div>
    </fieldset>{/if}

  <label class="flex min-h-11 items-center gap-3 text-sm sm:min-h-10">
    <input
      class="size-4 accent-primary"
      type="checkbox"
      bind:checked={form.notifyByEmail}
      name="notifyByEmail"
      disabled={Boolean(accountContact && !accountContact.email)}
      {onchange}
    />
    通过邮件接收审核结果
  </label>
</div>
