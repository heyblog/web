<script lang="ts">
  import type { SubmissionResult } from '@/api/site-submission/site-submission.types';
  import { auditLabel } from '@/application/site-management/messages';

  let { result }: { result: SubmissionResult } = $props();
</script>

<div class="grid gap-4" role="status">
  <h2 class="text-xl font-semibold">{auditLabel(result)}申请已提交</h2>
  <a class="text-tint-fg underline" href={`/dashboard/submissions/${result.audit_id}`}>
    查看审核进度
  </a>
</div>
