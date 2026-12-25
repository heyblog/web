<script lang="ts">
  import type { SiteAvailabilityController } from '@/application/site-submission/site-availability.controller.svelte';
  import type { EditableSubmission } from '@/application/site-submission/site-submission.browser';

  import SiteAddressAvailability from './SiteAddressAvailability.svelte';
  import SiteAiCheckbox from './SiteAiCheckbox.svelte';
  import SiteDetailsFields from './SiteDetailsFields.svelte';

  interface Props {
    form: EditableSubmission;
    availability: SiteAvailabilityController;
    allowRelist?: boolean;
    purpose: 'CREATE' | 'UPDATE';
    oncheck: () => Promise<boolean>;
  }
  let { form = $bindable(), availability, allowRelist = false, purpose, oncheck }: Props = $props();
  let addressInput = $state<HTMLInputElement>();
</script>

<div class="grid gap-4">
  <div>
    <h2 class="text-xl font-semibold">站点资料</h2>
    <p class="mt-1 text-sm text-fg-muted">填写站点在目录中展示的基础信息。</p>
  </div>
  <SiteDetailsFields
    bind:name={form.name}
    bind:url={form.url}
    bind:summary={form.summary}
    bind:addressInput
    addressInvalid={(availability.state === 'duplicate' && !availability.relist) ||
      availability.state === 'invalid'}
    addressDescription={availability.state !== 'idle' ? 'site-address-availability' : undefined}
    onAddressInput={() => availability.clear()}
  >
    {#snippet afterAddress()}
      <SiteAddressAvailability
        id="site-address-availability"
        {availability}
        {purpose}
        {allowRelist}
        onretry={oncheck}
        onedit={() => addressInput?.focus()}
      />
    {/snippet}
  </SiteDetailsFields>
  <SiteAiCheckbox bind:checked={form.isAiOperated} />
</div>
