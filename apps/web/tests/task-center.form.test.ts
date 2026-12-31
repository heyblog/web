import assert from 'node:assert/strict';
import test from 'node:test';

import {
  parseConfiguration,
  parseRequestConfig,
} from '../src/api/task-center/configuration.types.ts';
import { parseAttempt } from '../src/api/task-center/observability.types.ts';
import {
  applyRequestConfig,
  configurationRows,
  copyRequestConfig,
  newSchedule,
} from '../src/application/task-center/model.ts';
import { retryPreview, retrySummary } from '../src/application/task-center/retry.ts';
import { invalidScheduleField } from '../src/application/task-center/schedule-form.ts';

const input = { ...newSchedule(), name: '检测' };
test('form accepts request limits at the API boundary', () => {
  // Given the maximum API-supported timeout/concurrency.
  const value = {
    ...input,
    configuration: {
      ...input.configuration,
      timeout_seconds: 60,
      transport_allowance_seconds: 15,
      retries: 5,
      concurrency: 16,
    },
  };
  // When validating a draft before sending it.
  const field = invalidScheduleField(value);
  // Then valid boundary values remain available.
  assert.equal(field, null);
});
test('form rejects values that exceed the API limits', () => {
  for (const [field, value] of [
    ['timeout_seconds', 61],
    ['transport_allowance_seconds', 16],
    ['retries', 6],
    ['concurrency', 17],
  ] as const) {
    // Given a value formerly accepted by the HTML control but rejected by Go.
    const draft = { ...input, configuration: { ...input.configuration, [field]: value } };
    // When submitting the draft.
    const error = invalidScheduleField(draft);
    // Then it is caught at the specific field before issuing a request.
    assert.equal(error, field);
  }
});
test('Unicode schedule names respect the API byte limit', () => {
  // Given a 123-byte name that fits the 120-character HTML limit.
  // When validating the schedule draft.
  const field = invalidScheduleField({ ...input, name: '中'.repeat(41) });
  // Then the name is rejected before the request is dispatched.
  assert.equal(field, 'name');
});

test('request config copies reset lifecycle and preserve request settings without offering identity overrides', () => {
  const source = {
    name: 'Custom',
    purpose: 'rss',
    revision: 4,
    enabled: true,
    archived: false,
    parameters: {
      ...input.configuration,
      headers: { Accept: 'text/xml' },
    },
  } as const;
  const draft = copyRequestConfig(source);
  assert.equal(draft.revision, 0);
  assert.equal(draft.enabled, false);
  assert.equal(draft.archived, false);
  assert.equal(draft.purpose, 'rss');
  assert.deepEqual(draft.parameters, source.parameters);
  assert.notEqual(draft.parameters.headers, source.parameters.headers);
  for (const key of ['user_agent', 'signed', 'carrier', 'ttl_seconds'])
    assert.equal(key in draft.parameters, false);
});

test('legacy retry timing defaults differ from an explicit zero wait', () => {
  const old = { headers: {}, timeout_seconds: 8, interval_ms: 50, retries: 2 };
  assert.equal(input.configuration.retries, 1);
  assert.equal(parseConfiguration(old).transport_allowance_seconds, 6);
  assert.equal(parseConfiguration({ ...old, retries: 0 }).retries, 0);
  assert.match(retryPreview(parseConfiguration({ ...old, retries: 5 })), /第 5 次 10000 毫秒/u);
  assert.equal(retryPreview(parseConfiguration(old)), '第 1 次 1000 毫秒 · 第 2 次 2000 毫秒');
  const immediate = parseConfiguration({ ...old, retry_base_delay_ms: 0, retry_max_delay_ms: 0 });
  assert.equal(retryPreview(immediate), '第 1 次 0 毫秒 · 第 2 次 0 毫秒');
  assert.equal(retryPreview({ ...immediate, retries: 0 }), '');
  assert.throws(() => parseConfiguration({ ...old, retry_strategy: 'unknown' }));
});

test('requests use selected retry settings without replacing run concurrency', () => {
  const config = parseRequestConfig({
    id: 'config',
    name: 'RSS',
    purpose: 'rss',
    enabled: true,
    archived: false,
    revision: 2,
    references: [],
    verification_default: false,
    parameters: {
      ...input.configuration,
      concurrency: 1,
      retries: 2,
      retry_strategy: 'exponential',
      retry_base_delay_ms: 500,
      retry_max_delay_ms: 1200,
      backoff_factor: 3,
      jitter_ratio: 20,
    },
  });
  const settings = applyRequestConfig(input.configuration, config);
  assert.equal(settings.concurrency, input.configuration.concurrency);
  assert.equal(retryPreview(settings), '第 1 次 400–600 毫秒 · 第 2 次 960–1200 毫秒');
  assert.equal(
    retryPreview({ ...settings, retry_strategy: 'fixed' }),
    '第 1 次 400–600 毫秒 · 第 2 次 400–600 毫秒',
  );
  assert.equal(retryPreview({ ...settings, retry_max_delay_ms: 499 }), '');
  for (const kind of ['rss', 'monitor', 'verification'] as const) {
    const rows = new Map(configurationRows(settings, kind));
    assert.equal(rows.get('自动重试'), retrySummary(config.parameters));
    assert.match(rows.get('自动重试') ?? '', /指数退避.*500.*3.*1200.*20%/u);
  }
});

test('attempt history distinguishes immediate retry from unavailable waiting time', () => {
  const attempt = {
    id: 'retry',
    target_id: null,
    platform: 'CF',
    signed: true,
    state: 'received',
    url: '',
    method: 'GET',
    retry: 1,
    hop: 0,
    parent_id: null,
    key_id: null,
    policy_revision: 1,
    created_at: '',
    sent_at: null,
    received_at: null,
    accepted: true,
  };
  assert.equal(parseAttempt(attempt).retry_wait_ms, null);
  assert.equal(parseAttempt({ ...attempt, retry_wait_ms: 0 }).retry_wait_ms, 0);
  assert.equal(parseAttempt({ ...attempt, retry_wait_ms: 1523 }).retry_wait_ms, 1523);
});
