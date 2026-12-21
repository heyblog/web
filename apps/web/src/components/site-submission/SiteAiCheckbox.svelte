<script lang="ts">
  let { checked = $bindable() }: { checked: boolean | undefined } = $props();
</script>

<label class="flex min-h-11 cursor-pointer items-center gap-3 text-sm sm:min-h-10">
  <input
    type="checkbox"
    class="size-4 shrink-0 accent-primary"
    checked={checked ?? false}
    onchange={(event) => (checked = event.currentTarget.checked)}
  />
  全站由 AI 或机器人运营
</label>
