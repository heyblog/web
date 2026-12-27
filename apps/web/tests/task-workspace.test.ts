import assert from 'node:assert/strict';
import test from 'node:test';

import { isAccountPage, profileRedirect } from '../src/application/auth/profile-routing.ts';
import { managementNavigation } from '../src/application/management/navigation.ts';
import {
  legacyTaskPath,
  taskNavigation,
  taskRoute,
} from '../src/application/task-center/navigation.ts';
import { metrics } from '../src/application/task-center/overview.ts';
import { readRunQuery, runSearch } from '../src/application/task-center/run-query.ts';
import { isIndexablePath } from '../src/shared/indexing.ts';

import { systemActor } from './fixtures/managed-users.ts';

const taskAdmin = { role: 'ADMIN', permissions: ['task.manage'] } as const;
const id = '11111111-1111-4111-8111-111111111111';
test('task routes and links require the task permission, signing requires system access', () => {
  for (const actor of [
    { role: 'USER', permissions: ['task.manage'] },
    { role: 'ADMIN', permissions: ['site.manage'] },
  ] as const) {
    assert.deepEqual(taskNavigation(actor), []);
    assert.equal(taskRoute(actor, 'runs/' + id), null);
  }
  assert.deepEqual(managementNavigation(taskAdmin), []);
  assert.ok(
    managementNavigation(systemActor).every((item) => !item.href.match(/tasks|edge|signing/u)),
  );
  assert.deepEqual(
    taskNavigation(taskAdmin).map((item) => item.href),
    [
      '/tasks',
      '/tasks/runs',
      '/tasks/schedules',
      '/tasks/stats',
      '/tasks/workers',
      '/tasks/edge',
      '/tasks/probes',
      '/tasks/configs',
    ],
  );
  assert.equal(taskRoute(taskAdmin, 'signing'), null);
  assert.equal(taskRoute(systemActor, 'signing')?.section, 'signing');
  for (const path of [
    '',
    'runs/new',
    'runs/' + id,
    'configs/' + id + '/edit',
    'schedules/new',
    'schedules/' + id,
    'workers/' + id,
    'probes/' + id,
    'edge/cf',
    'edge/eo',
  ])
    assert.ok(taskRoute(taskAdmin, path), path);
  for (const path of [
    'runs/other',
    'signing/new',
    'edge/other',
    'configs/new/edit',
    'runs/' + id + '/edit',
    'stats/' + id,
    'workers/new',
  ])
    assert.equal(taskRoute(systemActor, path), null, path);
});
test('legacy links and profile gates retain the correct private destination', () => {
  const urls = [
    ['tasks', '/tasks'],
    ['tasks?run=' + id, '/tasks/runs/' + id],
    ['tasks?run=//other', '/tasks'],
    ['tasks?view=signing', '/tasks/signing'],
    ['edge', '/tasks/edge'],
    ['request-signing', '/tasks/signing'],
  ];
  for (const [from, to] of urls)
    assert.equal(legacyTaskPath(new URL('https://example.test/management/' + from)), to);
  const url = new URL('https://example.test/tasks/runs?state=running&page=2');
  assert.equal(
    profileRedirect(url, null),
    '/login?next=%2Ftasks%2Fruns%3Fstate%3Drunning%26page%3D2',
  );
  assert.equal(
    profileRedirect(url, {
      ...systemActor,
      access_status: 'ACTIVE',
      avatar_url: null,
      auth_version: 1,
      profile_confirmation_required: true,
      username_changes_remaining: 1,
    }),
    '/complete-profile?next=%2Ftasks%2Fruns%3Fstate%3Drunning%26page%3D2',
  );
  for (const path of ['/tasks', '/tasks/edge/cf', '/tasks/signing']) {
    assert.ok(isAccountPage(path));
    assert.equal(isIndexablePath(path), false);
  }
  assert.equal(isAccountPage('/tasks-extra'), false);
});
test('exception metric combines terminal failures and filtered pagination round trips including all archives', () => {
  assert.deepEqual(
    metrics({ partial_failed: 1, timed_out: 2, failed: 3, cancelled: 4, queued: 2 }).map(
      (item) => item.count,
    ),
    [2, 0, 0, 6],
  );
  const search = runSearch({ archived: '', state: 'exceptional', schedule: id }, 3);
  const query = readRunQuery(new URLSearchParams(search), false);
  assert.equal(query.page, 3);
  assert.equal(query.filters.archived, '');
  assert.equal(query.filters.state, 'exceptional');
  assert.equal(query.filters.schedule, id);
});
