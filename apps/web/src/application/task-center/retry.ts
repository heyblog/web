import type { Configuration } from '../../api/task-center/configuration.types.ts';

export function retrySummary(c: Configuration, compact = false) {
  if (!c.retries) return '自动重试已关闭';
  const exponential = c.retry_strategy === 'exponential';
  const strategy = exponential ? '指数退避' : '固定间隔';
  const summary = `最多重试 ${c.retries} 次 · ${strategy}`;
  if (compact) return summary;
  const base = exponential
    ? `初始 ${c.retry_base_delay_ms} 毫秒 · 退避倍数 ${c.backoff_factor}`
    : `${c.retry_base_delay_ms} 毫秒`;
  return `${summary} · ${base} · 上限 ${c.retry_max_delay_ms} 毫秒 · 抖动 ${c.jitter_ratio}%`;
}

export function retryPreview(c: Configuration) {
  const factor = c.retry_strategy === 'fixed' ? 1 : c.backoff_factor;
  const base = c.retry_base_delay_ms;
  const limit = c.retry_max_delay_ms;
  if (
    !Number.isInteger(c.retries) ||
    c.retries < 1 ||
    c.retries > 5 ||
    ![base, limit, factor, c.jitter_ratio].every(Number.isInteger) ||
    base < 0 ||
    limit < base ||
    limit > 60000 ||
    factor < 1 ||
    factor > 5 ||
    c.jitter_ratio < 0 ||
    c.jitter_ratio > 50
  )
    return '';
  return Array.from({ length: c.retries }, (_, index) => {
    const delay = Math.min(limit, base * factor ** index);
    const spread = Math.floor((delay * c.jitter_ratio) / 100);
    const range = spread ? `${delay - spread}–${Math.min(limit, delay + spread)}` : String(delay);
    return `第 ${index + 1} 次 ${range} 毫秒`;
  }).join(' · ');
}
