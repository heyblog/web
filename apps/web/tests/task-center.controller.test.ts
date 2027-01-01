import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import test from 'node:test';

import { compileModule } from 'svelte/compiler';

import { parseRun } from '../src/api/task-center/tasks.types.ts';
import {
  executionDraft,
  executionOptions,
  retryChoices,
} from '../src/application/task-center/execution.ts';
import { configurationRows, newSchedule } from '../src/application/task-center/model.ts';

const receipt = '11111111-1111-4111-8111-111111111111';
const modules = new Map<string, string>();
for (const name of [
  'page',
  'runs.controller',
  'run-details',
  'signing.controller',
  'tracker',
  'environment',
  'task-editor',
]) {
  const url = new URL(`../src/application/task-center/${name}.svelte.ts`, import.meta.url);
  modules.set(
    url.href,
    compileModule(stripTypeScriptTypes(await readFile(url, 'utf8')), {
      filename: url.pathname,
      generate: 'client',
    }).js.code,
  );
}
const hooks = registerHooks({
  load(path, context, next) {
    const source = modules.get(path);
    return source !== undefined
      ? { source, format: 'module', shortCircuit: true }
      : next(path, context);
  },
});

const { RunsController } = await import('../src/application/task-center/runs.controller.svelte.ts');
const { SigningController } =
  await import('../src/application/task-center/signing.controller.svelte.ts');
const { TaskTracker } = await import('../src/application/task-center/tracker.svelte.ts');
const { TaskEditorController } =
  await import('../src/application/task-center/task-editor.svelte.ts');
hooks.deregister();

test('signing retains an accepted policy revision and key receipt across a failed refresh', async (t) => {
  let writes = 0;
  const policy = { enabled: true, rotation_days: 90, ttl_seconds: 300, revision: 2 } as const;
  t.mock.method(globalThis, 'fetch', async (_url: string, init: RequestInit) => {
    if (init.method === 'GET') throw new TypeError('offline');
    writes++;
    return Response.json(init.method === 'PUT' ? { ...policy, revision: 3 } : { id: receipt });
  });
  const controller = new SigningController();
  await controller.save(policy);
  assert.equal(controller.policy?.revision, 3);
  assert.equal(controller.error, '');
  assert.ok(controller.refreshError);
  assert.ok(controller.notice);
  await controller.publish();
  assert.equal(writes, 2);
  assert.equal(controller.error, '');
  assert.ok(controller.notice.includes(receipt));
  assert.ok(controller.refreshError);
  await controller.refresh();
  assert.ok(controller.notice.includes(receipt));
  assert.equal(writes, 2);
});

test('only explicit retries of unresolved signing operations reuse their keys', async (t) => {
  const keys: string[] = [];
  t.mock.method(globalThis, 'fetch', async (_url: string, init: RequestInit) => {
    if (init.method === 'GET') return new Response(null, { status: 503 });
    keys.push(new Headers(init.headers).get('Idempotency-Key') ?? '');
    if (keys.length === 1) throw new TypeError('offline');
    if (keys.length === 2) return Response.json({ code: 'forbidden' }, { status: 403 });
    if (keys.length === 3) return new Response('invalid JSON');
    return Response.json({ id: receipt });
  });
  const controller = new SigningController();
  await controller.publish();
  assert.equal(keys.length, 1);
  assert.ok(controller.error);
  assert.equal(controller.notice, '');
  await controller.refresh();
  await controller.rotate();
  await controller.publish();
  await controller.publish();
  await controller.publish();
  assert.equal(keys.length, 5);
  assert.ok(keys[0]);
  assert.notEqual(keys[1], keys[0]);
  assert.equal(keys[2], keys[0]);
  assert.equal(keys[3], keys[0]);
  assert.notEqual(keys[4], keys[0]);
});

test('an accepted probe stays attached to the same receipt across a failed status read', async () => {
  let reads = 0,
    starts = 0;
  const tracker = new TaskTracker(async (id) => {
    assert.equal(id, receipt);
    if (++reads === 1) throw new Error('read unavailable');
    return { state: reads === 2 ? 'running' : 'succeeded' };
  });
  const create = async () => {
    starts++;
    return receipt;
  };
  await tracker.start(create);
  assert.equal(tracker.paused, true);
  assert.equal(tracker.id, receipt);
  await tracker.refresh();
  assert.equal(tracker.following, true);
  await tracker.start(create);
  await tracker.refresh();
  assert.equal(tracker.following, false);
  assert.equal(tracker.current?.state, 'succeeded');
  assert.equal(starts, 1);
});
const run = {
  id: receipt,
  kind: 'monitor',
  state: 'running',
  snapshot: newSchedule().configuration,
  created_at: '2026-01-01T00:00:00Z',
  scheduled_at: '2026-01-01T00:00:00Z',
  schedule_id: null,
  started_at: null,
  finished_at: null,
  paused_at: null,
  paused_ms: 0,
  timeout_seconds: 60,
  elapsed_ms: 0,
  queue_ms: 0,
  source: 'manual',
  actor_id: null,
  root_run_id: null,
  parent_run_id: null,
  retry_number: 0,
  archived: false,
  cleaned_at: null,
  reason: '',
  allowed_actions: [],
  counts: { total: 1, succeeded: 0, failed: 0, pending: 1, skipped: 0, cancelled: 0, usable: 0 },
};
test('run detail loads the visible section once and polling ends at completion', async (t) => {
  const calls: string[] = [];
  t.mock.method(globalThis, 'fetch', async (url: string) => {
    calls.push(url);
    if (url.endsWith(receipt))
      return Response.json({ ...run, state: calls.length === 1 ? 'running' : 'succeeded' });
    return Response.json({ items: [], page: 2, page_size: 20, total: 20 });
  });
  const controller = new RunsController(receipt, '?section=attempts&page=2&platform=CF');
  assert.ok(await controller.refresh());
  assert.equal(controller.shouldPoll, true);
  assert.deepEqual(calls, [
    '/api/web/management/tasks/runs/' + receipt,
    '/api/web/management/tasks/runs/' + receipt + '/attempts?platform=CF&page=2',
  ]);
  await controller.refresh();
  assert.equal(controller.shouldPoll, false);
  assert.equal(calls.length, 4);
});
test('failed section read preserves the run and successful batch receipts survive failed refresh', async (t) => {
  t.mock.method(globalThis, 'fetch', async (url: string) => {
    if (url.endsWith(receipt)) return Response.json(run);
    if (url.endsWith('/batch'))
      return Response.json([{ id: receipt, state: 'paused', code: 'accepted' }]);
    return new Response(null, { status: 503 });
  });
  const detail = new RunsController(receipt, '');
  await detail.refresh();
  assert.equal(detail.details.selected?.id, receipt);
  assert.ok(detail.details.contentError);
  const list = new RunsController(undefined, '?state=queued&page=2');
  list.checked = [receipt];
  assert.ok(await list.batch('pause'));
  assert.equal(list.batchResults[0].id, receipt);
  assert.ok(list.notice);
  assert.ok(list.refreshError);
  assert.equal(list.checked.length, 0);
});
test('expired probe stops polling and retains its receipt without resubmission', async (t) => {
  t.mock.method(globalThis, 'fetch', async () => new Response(null, { status: 404 }));
  const { taskAPI } = await import('../src/api/task-center/task-center.browser.ts');
  const tracker = new TaskTracker(taskAPI.probe);
  tracker.id = receipt;
  await tracker.refresh();
  assert.equal(tracker.following, false);
  assert.equal(tracker.id, receipt);
  assert.match(tracker.error, /已过期/u);
});

test('returning to a removed last run page keeps filters and subsequent detail links', async (t) => {
  const pages: string[] = [];
  t.mock.method(globalThis, 'fetch', async (url: string) => {
    if (url.endsWith('schedules')) return Response.json([]);
    const params = new URL(url, 'https://example.test').searchParams;
    assert.equal(params.get('state'), 'running');
    const page = params.get('page') ?? '';
    pages.push(page);
    return Response.json({
      items: page === '2' ? [run] : [],
      page: Number(page),
      page_size: 20,
      total: 21,
    });
  });
  const controller = new RunsController(undefined, '?state=running&page=3');
  assert.ok(await controller.refresh());
  assert.deepEqual(pages, ['3', '2']);
  assert.equal(controller.runPage.page, 2);
  assert.equal(new URLSearchParams(controller.back).get('page'), '2');
});
test('an empty run filter resets pagination without a duplicate read', async (t) => {
  let reads = 0;
  t.mock.method(globalThis, 'fetch', async (url: string) => {
    if (url.endsWith('schedules')) return Response.json([]);
    reads++;
    return Response.json({ items: [], page: 3, page_size: 20, total: 0 });
  });
  const controller = new RunsController(undefined, '?state=failed&page=3');
  assert.ok(await controller.refresh());
  assert.equal(reads, 1);
  assert.equal(controller.runPage.page, 1);
  assert.equal(new URLSearchParams(controller.back).has('page'), false);
  assert.equal(new URLSearchParams(controller.back).get('state'), 'failed');
});
test('hidden run pages pause polling and refresh only the active list when visible', async (t) => {
  const document = Object.assign(new EventTarget(), { hidden: true });
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'document');
  Object.defineProperty(globalThis, 'document', { configurable: true, value: document });
  const controller = new RunsController(undefined, '?state=running');
  const stop = controller.mount(3000, () => controller.shouldPoll);
  t.after(() => {
    stop();
    if (previous) Object.defineProperty(globalThis, 'document', previous);
    else Reflect.deleteProperty(globalThis, 'document');
  });
  const calls: string[] = [];
  t.mock.method(globalThis, 'fetch', async (url: string) => {
    calls.push(url.split('?')[0].split('/').at(-1) ?? '');
    return Response.json(
      url.endsWith('schedules') ? [] : { items: [run], page: 1, page_size: 20, total: 1 },
    );
  });
  await controller.refresh();
  document.dispatchEvent(new Event('visibilitychange'));
  assert.deepEqual(calls, ['runs', 'schedules']);
  document.hidden = false;
  document.dispatchEvent(new Event('visibilitychange'));
  assert.deepEqual(calls, ['runs', 'schedules', 'runs']);
});

test('retry scope follows the available targets and each dialog starts with a fresh snapshot', () => {
  const source = parseRun({
    ...run,
    state: 'cancelled',
    allowed_actions: ['retry', 'rerun'],
    counts: { ...run.counts, total: 10, failed: 2, cancelled: 3, pending: 0, succeeded: 5 },
    snapshot: { ...run.snapshot, force_dual: true, exclude_sample: true, include_hidden: true },
  });
  const open = () => executionDraft({ type: 'retry', run: source });
  const first = open();
  assert.deepEqual(first.choices, [
    { selection: 'failed', count: 2 },
    { selection: 'unfinished', count: 5 },
    { selection: 'all', count: 10 },
  ]);
  first.options.force_dual = false;
  first.includeHidden = false;
  first.selection = 'all';
  assert.equal(open().selection, 'failed');
  assert.deepEqual(executionOptions('monitor', open()), {
    include_hidden: true,
    force_dual: true,
    exclude_sample: true,
  });
  assert.deepEqual(executionOptions('rss', open()), { include_hidden: true });
  source.counts.failed = 0;
  assert.equal(open().selection, 'unfinished');
  source.counts.cancelled = 0;
  assert.deepEqual(open().choices, [{ selection: 'all', count: 10 }]);
  assert.equal(open().selection, 'all');
  source.allowed_actions = ['retry'];
  assert.deepEqual(retryChoices(source), []);
  source.allowed_actions = ['rerun'];
  source.counts.total = 0;
  assert.deepEqual(retryChoices(source), []);
});

test('origin links require valid source IDs and only scheduled snapshots include timing', () => {
  for (const origin of [
    { type: 'schedule', id: receipt, selection: 'configured' },
    { type: 'run', id: receipt, selection: 'unfinished' },
  ]) {
    assert.deepEqual(parseRun({ ...run, origin }).origin, origin);
    assert.throws(() => parseRun({ ...run, origin: { ...origin, id: '../' } }));
  }
  assert.equal(parseRun(run).origin, undefined);
  assert.throws(() =>
    parseRun({ ...run, origin: { type: 'run', id: receipt, selection: 'configured' } }),
  );
  const labels = (source: 'manual' | 'retry' | 'scheduled') =>
    configurationRows(run.snapshot, 'monitor', source).map(([label]) => label);
  assert.ok(labels('scheduled').includes('时区'));
  assert.ok(!labels('manual').includes('调度'));
  assert.ok(!labels('retry').includes('时区'));
  assert.ok(labels('retry').includes('来源配置范围'));
});

test('editing or copying preserves names of selected sites outside the search page', async (t) => {
  const siteNames = { [receipt]: '示例博客' };
  const configuration = { ...run.snapshot, scope: 'selected', site_ids: [receipt] };
  t.mock.method(globalThis, 'fetch', async (url: string) => {
    if (url.endsWith('schedules?resolve_sites=' + receipt))
      return Response.json([
        { ...newSchedule(), configuration, id: receipt, next_at: null, site_names: siteNames },
      ]);
    if (url.endsWith(receipt + '?resolve_sites=true'))
      return Response.json({ ...run, snapshot: configuration, site_names: siteNames });
    return Response.json([]);
  });
  for (const section of ['schedules', 'runs'] as const) {
    const editor = new TaskEditorController({ section, id: 'new' });
    editor.readQuery(new URLSearchParams('copy=' + receipt));
    assert.ok(await editor.refresh());
    assert.deepEqual(editor.siteNames, siteNames);
    assert.deepEqual(editor.scheduleDraft?.configuration.site_ids, [receipt]);
  }
});

test('copy links reject candidate checks, verification and cleaned snapshots', async (t) => {
  let input: unknown;
  t.mock.method(globalThis, 'fetch', async (url: string) =>
    Response.json(url.endsWith(receipt + '?resolve_sites=true') ? input : []),
  );
  for (const change of [
    { source: 'event', snapshot: { ...run.snapshot, exclude_sample: true } },
    { kind: 'verification' },
    { cleaned_at: run.created_at },
    { source: 'retry' },
  ]) {
    input = { ...run, ...change };
    const editor = new TaskEditorController({ section: 'runs', id: 'new' });
    editor.readQuery(new URLSearchParams('copy=' + receipt));
    assert.ok(await editor.refresh());
    assert.equal(!!editor.scheduleDraft, change.source === 'retry');
  }
});

test('refresh removes off-page selections before the next batch', async (t) => {
  const removed = '22222222-2222-4222-8222-222222222222';
  let sent: unknown;
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    if (url.endsWith('/schedules')) return Response.json([]);
    if (url.endsWith('/batch')) {
      sent = JSON.parse(String(init.body));
      return Response.json([]);
    }
    return Response.json({ items: [run], page: 1, page_size: 20, total: 1 });
  });
  const list = new RunsController(undefined, '');
  list.checked = [removed, receipt];
  assert.ok(await list.refresh());
  assert.deepEqual([...list.checked], [receipt]);
  assert.ok(await list.batch('cancel'));
  assert.deepEqual(sent, { action: 'cancel', ids: [receipt] });
});
