import assert from 'node:assert/strict';
import test from 'node:test';

import { createBackupTransport } from '../src/api/database-backup/database-backup.browser.ts';
import { backupMessage } from '../src/application/database-backup/database-backup.messages.ts';

import { createTestBackupController } from './database-backup.controller-loader.ts';
import {
  inspectionFixture,
  jobFixture,
  multiAdminFixture,
  restorationFixture,
  sourceAdmin,
  uploadsFixture,
} from './database-backup.fixture.ts';

function testTransport(fetcher: typeof fetch) {
  return createBackupTransport(async (input, init) => {
    if (String(input).includes('/uploads/')) return Response.json(uploadsFixture);
    return fetcher(input, init);
  });
}

test('an unknown outcome retains uncertainty even when its error code describes a failed restore', async () => {
  const controller = createTestBackupController(
    testTransport(async () =>
      Response.json({
        job: { ...jobFixture, status: 'unknown', error_code: 'database_backup_restore_failed' },
      }),
    ),
  );
  await controller.refresh();
  assert.equal(controller.error, backupMessage('restore_outcome_unknown'));
  assert.equal(controller.restoration, null);
  assert.equal(controller.acceptanceUnknown, true);
  controller.dispose();
});

test('leaving an accepted restore stops polling without sending cancellation', async () => {
  const calls: string[] = [];
  const transport = testTransport(async (input, init) => {
    calls.push(`${init?.method} ${String(input)}`);
    if (String(input).endsWith('/current')) return Response.json({ job: null });
    if (String(input).endsWith('/inspect')) return Response.json(inspectionFixture);
    return Response.json(jobFixture, { status: 202 });
  });
  const controller = createTestBackupController(transport);
  await controller.refresh();
  controller.upload.select(new File(['{}'], 'fixture.json'));
  await controller.upload.inspect();
  await controller.restore(sourceAdmin, '确认覆盖');
  assert.equal(controller.active, true);
  controller.dispose();
  assert.equal(calls.filter((call) => call.endsWith('/restore')).length, 1);
  assert.equal(
    calls.some((call) => call.endsWith('/cancel')),
    false,
  );
});
test('page reentry retrieves a completed task without uploading a file', async () => {
  const result = { ...jobFixture, status: 'succeeded', result: restorationFixture };
  const controller = createTestBackupController(
    testTransport(async (input) => {
      assert.ok(String(input).endsWith('/current'));
      return Response.json({ job: result });
    }),
  );
  await controller.refresh();
  assert.deepEqual(controller.restoration, restorationFixture);
  assert.equal(controller.blocked, false);
  controller.dispose();
});
test('uncertain restore acceptance is recovered through current task instead of repeating upload', async () => {
  let uploads = 0;
  let currentReads = 0;
  const controller = createTestBackupController(
    testTransport(async (input) => {
      if (String(input).endsWith('/current')) {
        currentReads += 1;
        return Response.json({ job: currentReads === 1 ? null : jobFixture });
      }
      if (String(input).endsWith('/inspect')) return Response.json(inspectionFixture);
      uploads += 1;
      throw new TypeError('connection interrupted');
    }),
  );
  await controller.refresh();
  controller.upload.select(new File(['{}'], 'fixture.json'));
  await controller.upload.inspect();
  await controller.restore(sourceAdmin, '确认覆盖');
  assert.equal(uploads, 1);
  assert.equal(currentReads, 2);
  assert.equal(controller.active, true);
  assert.equal(controller.acceptanceUnknown, false);
  controller.dispose();
});

test('an older completed task cannot resolve uncertainty about a newly uploaded restore', async () => {
  const previous = { ...jobFixture, status: 'succeeded', result: restorationFixture };
  const controller = createTestBackupController(
    testTransport(async (input) => {
      if (String(input).endsWith('/current')) return Response.json({ job: previous });
      if (String(input).endsWith('/inspect')) return Response.json(inspectionFixture);
      throw new TypeError('connection interrupted');
    }),
  );
  await controller.refresh();
  controller.upload.select(new File(['{}'], 'fixture.json'));
  await controller.upload.inspect();
  await controller.restore(sourceAdmin, '确认覆盖');
  assert.equal(controller.acceptanceUnknown, true);
  assert.equal(controller.restoration, null);
  assert.equal(controller.blocked, true);
  controller.dispose();
});

test('a recovered result with a different administrator mapping does not display success', async () => {
  let reads = 0;
  const controller = createTestBackupController(
    testTransport(async (input) => {
      if (String(input).endsWith('/current')) {
        reads += 1;
        return Response.json({
          job:
            reads === 1
              ? null
              : {
                  ...jobFixture,
                  status: 'succeeded',
                  result: {
                    ...restorationFixture,
                    admin_mapping: {
                      ...restorationFixture.admin_mapping,
                      target_id: jobFixture.id,
                    },
                  },
                },
        });
      }
      if (String(input).endsWith('/inspect')) return Response.json(inspectionFixture);
      throw new TypeError('connection interrupted');
    }),
  );
  await controller.refresh();
  controller.upload.select(new File(['{}'], 'fixture.json'));
  await controller.upload.inspect();
  await controller.restore(sourceAdmin, '确认覆盖');
  assert.equal(controller.restoration, null);
  assert.equal(controller.acceptanceUnknown, true);
  controller.dispose();
});

test('inspection conflicts query and resume an active restore without repeating the upload', async () => {
  // Given
  const calls: string[] = [];
  let reads = 0;
  const controller = createTestBackupController(
    testTransport(async (input) => {
      calls.push(String(input));
      if (String(input).endsWith('/current'))
        return Response.json({ job: ++reads === 1 ? null : jobFixture });
      return Response.json({ code: 'database_backup_busy' }, { status: 409 });
    }),
  );
  await controller.refresh();
  controller.upload.select(new File(['{}'], 'fixture.json'));
  try {
    // When
    await controller.upload.inspect();
    // Then
    assert.equal(controller.active, true);
    assert.equal(reads, 2);
    assert.equal(calls.filter((call) => call.endsWith('/inspect')).length, 1);
  } finally {
    controller.dispose();
  }
});

test('a null current restore preserves the inspection conflict instead of implying an idle service', async () => {
  // Given
  let reads = 0;
  const controller = createTestBackupController(
    testTransport(async (input) => {
      if (String(input).endsWith('/current')) {
        reads++;
        return Response.json({ job: null });
      }
      return Response.json({ code: 'database_backup_busy' }, { status: 409 });
    }),
  );
  await controller.refresh();
  controller.upload.select(new File(['{}'], 'fixture.json'));
  try {
    // When
    await controller.upload.inspect();
    // Then
    assert.equal(reads, 2);
    assert.equal(controller.job, null);
    assert.equal(controller.upload.error, backupMessage('database_backup_busy'));
    assert.equal(controller.acceptanceUnknown, false);
  } finally {
    controller.dispose();
  }
});

test('only an eligible source identity and exact typed confirmation can authorize overwrite', async () => {
  const selected = multiAdminFixture.source_admins[1];
  assert.ok(selected);
  const calls: unknown[] = [];
  const controller = createTestBackupController(
    testTransport(async (input, init) => {
      if (String(input).endsWith('/current')) return Response.json({ job: null });
      if (String(input).endsWith('/inspect')) return Response.json(multiAdminFixture);
      calls.push(JSON.parse(String(init?.body)));
      return Response.json({
        ...jobFixture,
        status: 'succeeded',
        result: {
          ...restorationFixture,
          admin_mapping: { ...restorationFixture.admin_mapping, source_id: selected.id },
        },
      });
    }),
  );
  try {
    await controller.refresh();
    await controller.upload.inspect();
    await controller.restore(sourceAdmin, '确认覆盖');
    await controller.restore(jobFixture.id, '确认覆盖');
    await controller.restore(selected.id, 'RESTORE');
    await controller.restore(selected.id, '确认覆盖 ');
    await controller.initializeTasks();
    assert.equal(calls.length, 0);
    await controller.restore(selected.id, '确认覆盖');
    assert.deepEqual(calls, [
      {
        upload_id: jobFixture.upload_id,
        sha256: inspectionFixture.sha256,
        source_admin_id: selected.id,
        confirmation: '确认覆盖',
      },
    ]);
    assert.equal(controller.restoration?.admin_mapping.source_id, selected.id);
    assert.equal(controller.initialized, false);
  } finally {
    controller.dispose();
  }
});

test('task initialization is separate, confirmed, and manually retryable without losing restore success', async () => {
  let calls = 0;
  const controller = createTestBackupController(
    testTransport(async (input, init) => {
      if (String(input).endsWith('/current'))
        return Response.json({
          job: {
            ...jobFixture,
            status: 'succeeded',
            result: restorationFixture,
            initialization: 'pending',
          },
        });
      assert.equal(input, '/api/web/management/database-backup/initialize-tasks');
      assert.equal(init?.method, 'POST');
      assert.deepEqual(JSON.parse(String(init?.body)), {
        restore_job_id: jobFixture.id,
        confirmation: '初始化任务系统',
      });
      calls++;
      if (calls === 1) return Response.json({ code: 'database_backup_busy' }, { status: 409 });
      if (calls === 2)
        return Response.json({ code: 'database_backup_initialize_failed' }, { status: 409 });
      if (calls === 3) return Response.json({ status: 'unexpected' });
      return Response.json({ status: 'initialized' });
    }),
  );
  try {
    await controller.refresh();
    assert.equal(calls, 0);
    await controller.initializeTasks();
    assert.equal(calls, 1);
    assert.equal(controller.initialized, false);
    assert.equal(controller.error, backupMessage('database_backup_busy'));
    await controller.initializeTasks();
    assert.equal(controller.error, backupMessage('database_backup_initialize_failed'));
    assert.deepEqual(controller.restoration, restorationFixture);
    await controller.initializeTasks();
    assert.equal(controller.error, backupMessage('initialize_outcome_unknown'));
    assert.deepEqual(controller.restoration, restorationFixture);
    await Promise.all([controller.initializeTasks(), controller.initializeTasks()]);
    await controller.initializeTasks();
    assert.equal(calls, 4);
    assert.equal(controller.initialized, true);
    assert.deepEqual(controller.restoration, restorationFixture);
    assert.equal(controller.error, null);
  } finally {
    controller.dispose();
  }
});

test('a failed reinspection invalidates the previously reviewed overwrite', async () => {
  const calls: string[] = [];
  const controller = createTestBackupController(
    testTransport(async (input) => {
      if (String(input).endsWith('/current')) return Response.json({ job: null });
      calls.push(String(input));
      return Response.json({ code: 'database_backup_invalid' }, { status: 422 });
    }),
  );
  try {
    await controller.refresh();
    assert.ok(controller.upload.inspection?.can_restore);
    await controller.upload.inspect();
    assert.equal(controller.upload.inspection, null);
    await controller.restore(sourceAdmin, '确认覆盖');
    assert.deepEqual(calls, ['/api/web/management/database-backup/inspect']);
  } finally {
    controller.dispose();
  }
});

test('a lost initialization response and page reload recover the committed result without another reset', async () => {
  let posts = 0;
  const transport = testTransport(async (input, init) => {
    if (init?.method === 'POST') {
      posts++;
      throw new TypeError('response lost');
    }
    assert.ok(String(input).endsWith('/current'));
    return Response.json({
      job: {
        ...jobFixture,
        status: 'succeeded',
        result: restorationFixture,
        initialization: posts ? 'initialized' : 'pending',
      },
    });
  });
  for (let visit = 0; visit < 2; visit++) {
    const controller = createTestBackupController(transport);
    await controller.refresh();
    assert.equal(controller.canInitialize, visit === 0);
    await controller.initializeTasks();
    assert.equal(controller.initialized, true);
    assert.equal(controller.error, null);
    controller.dispose();
  }
  assert.equal(posts, 1);
});

test('a late cancellation shows the committed job and refreshes the upload', async () => {
  let committed = false;
  const controller = createTestBackupController(
    createBackupTransport(async (input) => {
      if (String(input).includes('/uploads/'))
        return Response.json({
          ...uploadsFixture,
          upload: {
            ...uploadsFixture.upload,
            job_id: jobFixture.id,
            state: committed ? 'succeeded' : 'restoring',
          },
        });
      if (String(input).endsWith('/current')) return Response.json({ job: jobFixture });
      assert.ok(String(input).endsWith('/cancel'));
      committed = true;
      return Response.json({
        ...jobFixture,
        status: 'succeeded',
        initialization: 'pending',
        result: restorationFixture,
      });
    }),
  );
  await controller.refresh();
  await controller.cancel();
  assert.equal(controller.upload.session?.state, 'succeeded');
  assert.deepEqual(controller.restoration, restorationFixture);
  assert.equal(controller.canInitialize, true);
  controller.dispose();
});
