import type { ExecutionOptions, RequestConfig } from '../../api/task-center/configuration.types.ts';
import type { TaskSite } from '../../api/task-center/edge.types.ts';
import type {
  Configuration,
  RetrySelection,
  Run,
  Schedule,
} from '../../api/task-center/tasks.types.ts';

export const selectionLabels = {
  failed: '失败或超时目标',
  unfinished: '未完成目标',
  all: '原任务全部目标',
  configured: '按计划配置',
};

export function canCopyRun(
  run: Run,
): run is Run & { kind: 'monitor' | 'rss'; snapshot: Configuration } {
  return (
    !!run.snapshot &&
    !run.cleaned_at &&
    run.kind !== 'verification' &&
    !(run.source === 'event' && run.snapshot.exclude_sample)
  );
}

export function retryChoices(run: Run) {
  if (!canCopyRun(run)) return [];
  const { failed, pending, cancelled, total } = run.counts;
  const choices: { selection: RetrySelection; count: number }[] = [];
  if (run.allowed_actions.includes('retry')) {
    if (failed) choices.push({ selection: 'failed', count: failed });
    const unfinished = failed + cancelled + pending;
    if (unfinished) choices.push({ selection: 'unfinished', count: unfinished });
  }
  if (total && run.allowed_actions.includes('rerun'))
    choices.push({ selection: 'all', count: total });
  return choices;
}

export type ExecutionSource =
  | { type: 'retry'; run: Run }
  | { type: 'schedule'; schedule: Schedule; config: RequestConfig }
  | { type: 'site'; site: TaskSite; configs: RequestConfig[] };

export function executionDraft(source: ExecutionSource) {
  const config =
    source.type === 'retry'
      ? source.run.snapshot
      : source.type === 'schedule'
        ? source.schedule.configuration
        : null;
  const choices = source.type === 'retry' ? retryChoices(source.run) : [];
  return {
    choices,
    selection: choices[0]?.selection,
    configId: source.type === 'site' ? source.configs[0]?.id : undefined,
    includeHidden: config?.include_hidden ?? false,
    options: {
      force_dual: config?.force_dual ?? false,
      exclude_sample: config?.exclude_sample ?? false,
    },
  };
}
export type ExecutionDraft = ReturnType<typeof executionDraft>;

export function executionOptions(kind: Run['kind'], draft: ExecutionDraft): ExecutionOptions {
  return { include_hidden: draft.includeHidden, ...(kind === 'monitor' ? draft.options : {}) };
}
