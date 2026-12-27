<script lang="ts">
  import { state as stateLabel } from '@/application/task-center/model';

  import { badgeClass } from './styles';
  let { value }: { value: string } = $props();
  const tone = $derived(
    value === 'succeeded'
      ? 'success'
      : ['partial_failed', 'failed', 'timed_out'].includes(value)
        ? 'danger'
        : value === 'running'
          ? 'info'
          : value === 'paused'
            ? 'warning'
            : 'neutral',
  );
</script>

<span class={badgeClass(tone)}>
  <span aria-hidden="true" class="size-1.5 rounded-full bg-current"></span>{stateLabel(value)}
</span>
