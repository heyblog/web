import type { ScheduleInput } from '../../api/task-center/tasks.types.ts';
import { utf8Length } from '../../shared/text-length.ts';

export const scheduleLimits = {
  nameBytes: 120,
  timeoutSeconds: 60,
  concurrency: 16,
} as const;
export type ScheduleFieldError =
  'name' | 'timeout_seconds' | 'transport_allowance_seconds' | 'retries' | 'concurrency';
export function invalidScheduleField(input: ScheduleInput): ScheduleFieldError | null {
  if (!input.name.trim() || utf8Length(input.name) > scheduleLimits.nameBytes) return 'name';
  const config = input.configuration;
  if (
    !Number.isInteger(config.timeout_seconds) ||
    config.timeout_seconds < 1 ||
    config.timeout_seconds > scheduleLimits.timeoutSeconds
  )
    return 'timeout_seconds';
  if (
    !Number.isInteger(config.transport_allowance_seconds) ||
    config.transport_allowance_seconds < 1 ||
    config.transport_allowance_seconds > 15
  )
    return 'transport_allowance_seconds';
  if (!Number.isInteger(config.retries) || config.retries < 0 || config.retries > 5)
    return 'retries';
  if (
    !Number.isInteger(config.concurrency) ||
    config.concurrency < 1 ||
    config.concurrency > scheduleLimits.concurrency
  )
    return 'concurrency';
  return null;
}
export const scheduleFieldMessages: Readonly<Record<ScheduleFieldError, string>> = {
  name: '名称不能为空，且不能超过 120 字节。',
  timeout_seconds: '请求超时须为 1–60 秒的整数。',
  transport_allowance_seconds: '平台传输余量须为 1–15 秒的整数。',
  retries: '自动重试次数须为 0–5 的整数。',
  concurrency: '并发数须为 1–16 的整数。',
};
