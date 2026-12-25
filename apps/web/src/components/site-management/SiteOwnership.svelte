<script lang="ts">
  import { onDestroy } from 'svelte';

  import { createClaimsTransport } from '@/api/site-management/claims.browser';
  import type { OwnershipDetail } from '@/api/site-management/claims.types';

  import OwnershipPanel from './OwnershipPanel.svelte';

  let {
    ownership,
    shortId,
    locked,
  }: { ownership: OwnershipDetail; shortId: string; locked: boolean } = $props();
  const controller = new AbortController();
  onDestroy(() => controller.abort());
  let busy = $state(false);
  let done = $state(false);
  let error = $state(false);
  async function revoke(input: { reason: string; evidence: string }) {
    if (!ownership.current || busy || locked || done) return;
    busy = true;
    error = false;
    try {
      await createClaimsTransport().revoke(
        shortId,
        { ...input, ownership_id: ownership.current.id, revision: ownership.current.revision },
        controller.signal,
      );
      done = true;
    } catch {
      error = true;
    } finally {
      busy = false;
    }
  }
</script>

{#if done}<p role="status">
    已撤销认证。<button type="button" class="underline" onclick={() => location.reload()}>
      刷新查看站点
    </button>
  </p>
{:else}
  <OwnershipPanel
    ownership={{ ...ownership, can_revoke: ownership.can_revoke && !locked }}
    {busy}
    onrevoke={revoke}
  />
  {#if error}<p role="alert" class="text-sm text-danger-fg">
      无法确认撤销结果，请刷新后核对归属和待审申请。
    </p>{/if}
{/if}
