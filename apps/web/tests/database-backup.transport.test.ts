import assert from 'node:assert/strict';
import test from 'node:test';

import {
  BackupTransportError,
  createBackupTransport,
} from '../src/api/database-backup/database-backup.browser.ts';
import {
  legacyBackupDatasetNames,
  parseBackupInspection,
  parseBackupRestoration,
} from '../src/api/database-backup/database-backup.types.ts';
import { managementNavigation } from '../src/application/management/navigation.ts';

import {
  inspectionFixture,
  jobFixture,
  restorationFixture,
  uploadFixture,
} from './database-backup.fixture.ts';

test('inspection parsing validates the dataset inventory and restoration readiness', () => {
  // Given
  const cases = [
    { ...inspectionFixture, datasets: inspectionFixture.datasets.slice(1) },
    {
      ...inspectionFixture,
      datasets: inspectionFixture.datasets.map(() => inspectionFixture.datasets[0]),
    },
    {
      ...inspectionFixture,
      datasets: inspectionFixture.datasets.map((dataset, index) =>
        index === 0 ? { ...dataset, name: 'directory.unexpected_dataset' } : dataset,
      ),
    },
    { ...inspectionFixture, can_restore: true, target_ready: false },
    { ...inspectionFixture, issues: [{ code: 'target_not_empty' }] },
    { ...inspectionFixture, graph: { vertices: -1, edges: 2 } },
    { ...inspectionFixture, schema_version: 1 },
    { ...inspectionFixture, schema_version: 2 },
    { ...inspectionFixture, schema_version: 6 },
    { ...inspectionFixture, schema_version: 17 },
  ];
  assert.equal(inspectionFixture.datasets.length, 56);
  // When / Then
  assert.deepEqual(parseBackupInspection(inspectionFixture), inspectionFixture);
  const current = { ...inspectionFixture, schema_version: 16 };
  assert.deepEqual(parseBackupInspection(current), current);
  const legacyDatasets = legacyBackupDatasetNames.map((name) => ({ name, count: 0 }));
  for (const schema_version of [12, 13, 14]) {
    const ledger = { ...inspectionFixture, schema_version, datasets: legacyDatasets };
    assert.deepEqual(parseBackupInspection(ledger), ledger);
  }
  for (const schema_version of [3, 4, 5, 6, 7, 8]) {
    const datasets = legacyDatasets.filter(
      ({ name }) =>
        name !== 'directory.site_changes' &&
        !name.startsWith('operations.') &&
        name !== 'directory.site_monitoring_rounds' &&
        (schema_version >= 7 || name !== 'directory.site_annotation_history') &&
        (schema_version >= 6 || name !== 'directory.site_claim_attachments'),
    );
    const legacy = { ...inspectionFixture, schema_version, datasets };
    assert.deepEqual(parseBackupInspection(legacy), legacy);
    const restored = { ...restorationFixture, datasets };
    assert.deepEqual(parseBackupRestoration(restored), restored);
  }
  for (const input of cases) assert.equal(parseBackupInspection(input), null);
  assert.deepEqual(parseBackupRestoration(restorationFixture), restorationFixture);
  assert.equal(
    parseBackupRestoration({
      ...restorationFixture,
      datasets: restorationFixture.datasets.filter(
        ({ name }) => name !== 'site_relations.site_claim_attachments',
      ),
    }),
    null,
  );
  assert.equal(parseBackupRestoration({ ...restorationFixture, admin_mapping: {} }), null);
});

test('registry backups reject mixed or mislabeled inventories', () => {
  const legacy = {
    ...inspectionFixture,
    schema_version: 14,
    datasets: legacyBackupDatasetNames.map((name) => ({ name, count: 0 })),
  };
  assert.deepEqual(parseBackupInspection(legacy), legacy);
  assert.equal(parseBackupInspection({ ...legacy, schema_version: 15 }), null);
  assert.equal(parseBackupInspection({ ...inspectionFixture, schema_version: 14 }), null);
  const mixed = inspectionFixture.datasets.map((dataset) =>
    dataset.name === 'site_registry.sites' ? { ...dataset, name: 'directory.sites' } : dataset,
  );
  assert.equal(parseBackupInspection({ ...inspectionFixture, datasets: mixed }), null);
  assert.equal(parseBackupRestoration({ ...restorationFixture, datasets: mixed }), null);
});

test('schemas 9 through 11 reject earlier inventories and quota datasets', () => {
  // The site change ledger first appears in schema 12.
  const datasets = legacyBackupDatasetNames
    .filter((name) => name !== 'directory.site_changes')
    .map((name) => ({ name, count: 0 }));
  const inspection = { ...inspectionFixture, schema_version: 10, datasets };
  const restoration = { ...restorationFixture, datasets };
  // When both response forms are parsed.
  for (const schema_version of [9, 10, 11]) {
    const response = { ...inspection, schema_version };
    assert.deepEqual(parseBackupInspection(response), response);
  }
  assert.deepEqual(parseBackupRestoration(restoration), restoration);
  // Then intermediate formats and incomplete inventories are rejected.
  assert.equal(parseBackupInspection({ ...inspection, schema_version: 8 }), null);
  assert.equal(parseBackupInspection({ ...inspection, schema_version: 12 }), null);
  assert.equal(parseBackupInspection({ ...inspectionFixture, schema_version: 11 }), null);
  assert.equal(parseBackupInspection({ ...inspection, datasets: datasets.slice(0, 46) }), null);
  assert.equal(parseBackupRestoration({ ...restoration, datasets: datasets.slice(0, 46) }), null);
  assert.equal(parseBackupInspection({ ...inspection, datasets: datasets.slice(1) }), null);
  assert.equal(
    parseBackupInspection({
      ...inspection,
      datasets: [...datasets.slice(1), { name: 'operations.platform_budgets', count: 0 }],
    }),
    null,
  );
});

test('restore upload binds the reviewed checksum and confirmation to the original file', async () => {
  // Given
  const id = uploadFixture.id;
  let calls = 0;
  const transport = createBackupTransport(async (input, init) => {
    calls += 1;
    assert.equal(input, '/api/web/management/database-backup/restore');
    assert.equal(init?.method, 'POST');
    assert.equal(init?.credentials, 'same-origin');
    assert.equal(init?.cache, 'no-store');
    assert.deepEqual(JSON.parse(String(init?.body)), {
      upload_id: id,
      sha256: inspectionFixture.sha256,
      confirmation: 'RESTORE',
    });
    return Response.json(jobFixture, { status: 202 });
  });
  // When
  const result = await transport.restore(
    id,
    inspectionFixture.sha256,
    new AbortController().signal,
  );
  // Then
  assert.deepEqual(result, jobFixture);
  assert.equal(calls, 1);
});

test('failed restore is never automatically retried and preserves unknown outcome', async () => {
  // Given
  let calls = 0;
  const transport = createBackupTransport(async () => {
    calls += 1;
    throw new TypeError('network unavailable');
  });
  // When / Then
  await assert.rejects(
    transport.restore(uploadFixture.id, inspectionFixture.sha256, new AbortController().signal),
    (error: unknown) =>
      error instanceof BackupTransportError && error.code === 'restore_outcome_unknown',
  );
  assert.equal(calls, 1);
});

test('inspection failures never display server diagnostics and malformed successes are rejected', async () => {
  // Given
  const transport = createBackupTransport(async () =>
    Response.json(
      { code: 'database_backup_invalid', detail: 'private SQL diagnostics' },
      { status: 422 },
    ),
  );
  const invalid = createBackupTransport(async () =>
    Response.json({ ...inspectionFixture, datasets: [] }),
  );
  const file = uploadFixture.id;
  // When / Then
  await assert.rejects(
    transport.inspect(file, new AbortController().signal),
    (error: unknown) =>
      error instanceof BackupTransportError && error.message === 'database_backup_invalid',
  );
  await assert.rejects(
    invalid.inspect(file, new AbortController().signal),
    (error: unknown) => error instanceof BackupTransportError && error.code === 'invalid_response',
  );
});

test('backup management navigation is available only to system administrators', () => {
  // Given / When
  const admin = managementNavigation({
    role: 'ADMIN',
    permissions: ['site.manage', 'user.manage'],
  });
  const system = managementNavigation({ role: 'SYS_ADMIN', permissions: [] });
  // Then
  assert.equal(
    admin.some((item) => item.href === '/management/database-backup'),
    false,
  );
  assert.equal(
    system.some((item) => item.href === '/management/database-backup'),
    true,
  );
});

test('job transport queries current and individual tasks and sends cancellation once', async () => {
  const calls: string[] = [];
  const transport = createBackupTransport(async (input, init) => {
    calls.push(`${init?.method} ${String(input)}`);
    assert.equal(init?.credentials, 'same-origin');
    return Response.json(String(input).endsWith('/current') ? { job: jobFixture } : jobFixture);
  });
  const signal = new AbortController().signal;
  assert.deepEqual(await transport.current(signal), { job: jobFixture });
  assert.deepEqual(await transport.job(jobFixture.id, signal), jobFixture);
  await transport.cancel(jobFixture.id, signal);
  assert.deepEqual(calls, [
    'GET /api/web/management/database-backup/restore-jobs/current',
    `GET /api/web/management/database-backup/restore-jobs/${jobFixture.id}`,
    `POST /api/web/management/database-backup/restore-jobs/${jobFixture.id}/cancel`,
  ]);
});

test('restore server failures and malformed acceptance responses require task recovery', async () => {
  for (const response of [
    Response.json({ code: 'bad_gateway' }, { status: 502 }),
    Response.json({ accepted: true }, { status: 202 }),
    Response.json(
      { ...jobFixture, upload_id: '019f033c-2111-7000-9000-000000000005' },
      { status: 202 },
    ),
  ]) {
    let calls = 0;
    const transport = createBackupTransport(async () => {
      calls += 1;
      return response;
    });
    await assert.rejects(
      transport.restore(uploadFixture.id, inspectionFixture.sha256, new AbortController().signal),
      (error: unknown) =>
        error instanceof BackupTransportError && error.code === 'restore_outcome_unknown',
    );
    assert.equal(calls, 1);
  }
});

test('empty and HTML gateway timeouts remain timeouts for inspection and uncertain for restore', async () => {
  // Given
  for (const status of [408, 504, 524]) {
    for (const body of ['', '<html>private gateway diagnostics</html>']) {
      const transport = createBackupTransport(async () => new Response(body, { status }));
      const file = uploadFixture.id;
      // When / Then
      await assert.rejects(
        transport.inspect(file, new AbortController().signal),
        (error: unknown) =>
          error instanceof BackupTransportError &&
          error.code === 'request_timeout' &&
          error.status === status,
      );
      await assert.rejects(
        transport.restore(file, inspectionFixture.sha256, new AbortController().signal),
        (error: unknown) =>
          error instanceof BackupTransportError && error.code === 'restore_outcome_unknown',
      );
    }
  }
});
