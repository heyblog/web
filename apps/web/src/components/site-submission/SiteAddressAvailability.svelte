<script lang="ts">
  import { tick } from 'svelte';

  import type { SiteAvailabilityController } from '@/application/site-submission/site-availability.controller.svelte';
  import { siteAvailabilityTarget } from '@/application/site-submission/site-submission.api.browser';
  import InlineAlert from '@/components/feedback/InlineAlert.svelte';

  interface Props {
    id: string;
    availability: SiteAvailabilityController;
    allowRelist?: boolean;
    purpose: 'CREATE' | 'UPDATE' | 'VERIFY' | 'CORRECT' | 'APPROVE';
    onretry: () => Promise<boolean>;
    onedit?: () => void;
    correctionPath?: string;
  }
  let {
    id,
    availability,
    allowRelist = false,
    purpose,
    onretry,
    onedit,
    correctionPath,
  }: Props = $props();
  const actionClass =
    'inline-flex min-h-11 w-fit items-center font-semibold underline underline-offset-4 sm:min-h-10';

  async function retry(): Promise<void> {
    await onretry();
    await tick();
    document.getElementById(id)?.focus();
  }
</script>

{#if availability.state !== 'idle'}
  <div {id} tabindex="-1" aria-busy={availability.checking}>
    {#if availability.state === 'checking'}
      <p class="text-sm text-fg-muted" role="status">正在检查站点地址…</p>
    {:else if availability.state === 'available'}
      <p class="text-sm text-fg-muted" role="status">该主页地址可以使用。</p>
    {:else if availability.state === 'duplicate' && availability.existingSite}
      {@const existing = availability.existingSite}
      <InlineAlert tone="warning">
        <p>
          {existing.owned
            ? '该站点已认证，只有站长可以在个人区申请变更。'
            : purpose === 'CREATE'
              ? existing.visibility === 'REMOVED'
                ? allowRelist && availability.canRelist
                  ? '该站点已下架。重新收录会沿用原记录，不恢复站长权限。'
                  : '该站点已下架，请核对主页地址。'
                : '该主页地址已在目录中，请核对地址或填写更新申请。'
              : '该主页地址已被其他站点使用，请核对并修改地址。'}
        </p>
        <p class="mt-2 font-medium">{existing.name}</p>
        <p class="break-all">{existing.url}</p>
        {#if allowRelist && availability.canRelist}
          <label class="flex min-h-11 items-center gap-2">
            <input type="checkbox" bind:checked={availability.relist} />申请重新收录此站点
          </label>
        {/if}
        {#snippet actions()}
          {#if onedit}<button class={actionClass} type="button" onclick={onedit}>
              修改地址
            </button>{/if}
          <button class={actionClass} type="button" onclick={retry}>重新检查</button>
          {#if purpose === 'CREATE' && !existing.owned && !(existing.visibility === 'REMOVED' && existing.former)}
            <a class={actionClass} href={siteAvailabilityTarget(existing)}>
              {existing.visibility === 'REMOVED' ? '申请恢复站点' : '填写更新申请'}
            </a>
          {/if}
          {#if correctionPath}<a class={actionClass} href={correctionPath}>进入修正</a>{/if}
        {/snippet}
      </InlineAlert>
    {:else if availability.state === 'failed' || availability.state === 'invalid'}
      <InlineAlert tone="danger">
        <p>{availability.message}</p>
        {#snippet actions()}
          {#if onedit}<button class={actionClass} type="button" onclick={onedit}>
              修改地址
            </button>{/if}
          <button class={actionClass} type="button" onclick={retry}>重新检查</button>
          {#if correctionPath}<a class={actionClass} href={correctionPath}>进入修正</a>{/if}
        {/snippet}
      </InlineAlert>
    {/if}
  </div>
{/if}
