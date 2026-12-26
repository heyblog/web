import assert from 'node:assert/strict';
import test from 'node:test';

import { copyRequestConfig, newSchedule } from '../src/application/task-center/model.ts';
import { invalidScheduleField } from '../src/application/task-center/schedule-form.ts';

const input = { ...newSchedule(), name: '检测' };
test('form accepts request limits at the API boundary', () => {
  // Given the maximum API-supported timeout/concurrency.
  const value = {
    ...input,
    configuration: {
      ...input.configuration,
      timeout_seconds: 30,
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
    ['timeout_seconds', 31],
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
