import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import test from 'node:test';

import { compileModule } from 'svelte/compiler';

import { newSchedule } from '../src/application/task-center/model.ts';

const receipt = '11111111-1111-4111-8111-111111111111';
const modules = new Map<string, string>();
for (const name of ['environment', 'task-editor']) {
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
const { TaskEditorController } =
  await import('../src/application/task-center/task-editor.svelte.ts');
hooks.deregister();
for (const outcome of ['loaded', 'unavailable', 'disposed'] as const) {
  test(`a user save waits for an in-flight poll: ${outcome}`, async (t) => {
    // Given a slow poll on an active view.
    const document = Object.assign(new EventTarget(), { hidden: false });
    const original = Object.getOwnPropertyDescriptor(globalThis, 'document');
    Object.defineProperty(globalThis, 'document', { value: document, configurable: true });
    const pending = Promise.withResolvers<Response>();
    const input = { ...newSchedule(), name: 'new schedule' };
    const saved = {
      ...input,
      id: '11111111-1111-4111-8111-111111111111',
      revision: 1,
      next_at: null,
    };
    let writes = 0;
    let scheduleReads = 0;
    t.mock.method(globalThis, 'fetch', async (url: string, init?: RequestInit) => {
      if (init?.method === 'POST') {
        writes++;
        return Response.json(saved);
      }
      const path = new URL(url, 'https://example.test').pathname;
      if (path.endsWith('/schedules')) {
        if (scheduleReads++ === 0) return pending.promise;
        return Response.json([saved]);
      }
      return Response.json([]);
    });
    const controller = new TaskEditorController({ section: 'schedules' });
    const stop = controller.startPolling();
    t.after(() => {
      stop();
      if (original) Object.defineProperty(globalThis, 'document', original);
      else Reflect.deleteProperty(globalThis, 'document');
    });
    document.dispatchEvent(new Event('visibilitychange'));
    assert.equal(scheduleReads, 1);
    // When a save arrives before the poll settles.
    const saving = controller.save(input);
    assert.equal(controller.busy, true);
    assert.equal(writes, 0);
    if (outcome === 'disposed') stop();
    pending.resolve(
      outcome === 'unavailable'
        ? Response.json({ code: 'service_unavailable' }, { status: 503 })
        : Response.json([]),
    );
    // Then the action runs once after the read, unless its page was disposed.
    assert.equal(await saving, outcome !== 'disposed');
    assert.equal(writes, outcome === 'disposed' ? 0 : 1);
    assert.equal(controller.busy, false);
    if (outcome !== 'disposed') {
      assert.equal(controller.schedules[0]?.id, saved.id);
      assert.equal(controller.refreshError, '');
    }
  });
}
test('successful creation remains accepted when the following refresh fails', async (t) => {
  // Given a POST that creates a schedule and a subsequent failed list refresh.
  const input = { ...newSchedule(), name: 'hourly' };
  const saved = {
    ...input,
    id: '11111111-1111-4111-8111-111111111111',
    revision: 1,
    next_at: null,
  };
  let writes = 0;
  t.mock.method(globalThis, 'fetch', async (_url: string, init?: RequestInit) => {
    if (init?.method === 'POST') {
      writes++;
      return Response.json(saved);
    }
    return Response.json({ code: 'service_unavailable' }, { status: 503 });
  });
  const controller = new TaskEditorController({ section: 'schedules' });
  // When creation succeeds but its refresh does not.
  const accepted = await controller.save(input);
  // Then the editor may close, the returned identity is retained, and no retry is sent.
  assert.equal(accepted, true);
  assert.equal(controller.schedules[0]?.id, saved.id);
  assert.equal(controller.schedules[0]?.revision, 1);
  assert.equal(writes, 1);
  assert.equal(controller.error, '');
  assert.notEqual(controller.refreshError, '');
});

test('a rejected save preserves its draft and existing revision', async (t) => {
  // Given a conflicting edit rejected by the authoritative API.
  const saved = {
    ...newSchedule(),
    name: 'hourly',
    id: '11111111-1111-4111-8111-111111111111',
    revision: 3,
    next_at: null,
    builtin: false,
    blocked_count: 0,
    blocked_at: null,
    blocked_reason: '',
  };
  t.mock.method(globalThis, 'fetch', async () =>
    Response.json({ code: 'conflict' }, { status: 409 }),
  );
  const controller = new TaskEditorController({ section: 'schedules' });
  controller.schedules = [saved];
  // When saving against a stale revision.
  const accepted = await controller.save({ ...saved, name: 'changed' }, saved.id);
  // Then the editor remains open and the displayed schedule is not replaced by the draft.
  assert.equal(accepted, false);
  assert.equal(controller.schedules[0]?.name, 'hourly');
  assert.equal(controller.schedules[0]?.revision, 3);
});
test('accepted manual creation is retained when subsequent reads fail', async (t) => {
  // Given an accepted task whose post-creation refresh is unavailable.
  let writes = 0;
  t.mock.method(globalThis, 'fetch', async (_url: string, init?: RequestInit) => {
    if (init?.method === 'POST') {
      writes++;
      return Response.json({ id: '11111111-1111-4111-8111-111111111111' }, { status: 202 });
    }
    return Response.json({ code: 'service_unavailable' }, { status: 503 });
  });
  const controller = new TaskEditorController({ section: 'runs', id: 'new' });
  // When creating once.
  const accepted = await controller.create({
    kind: 'monitor',
    configuration: newSchedule().configuration,
  });
  // Then a stale list does not turn the accepted operation into a failed creation.
  assert.equal(accepted, true);
  assert.ok(controller.notice.includes(receipt));
  assert.equal(await controller.refresh(), false);
  assert.ok(controller.notice.includes(receipt));
  assert.equal(writes, 1);
  assert.equal(controller.error, '');
  assert.notEqual(controller.refreshError, '');
});

test('degraded task creation keeps a stable key for an unchanged payload only', async (t) => {
  const keys: string[] = [];
  const draft = { kind: 'monitor', configuration: newSchedule().configuration } as const;
  t.mock.method(globalThis, 'fetch', async (_url: string, init: RequestInit) => {
    if (init.method === 'GET') return new Response(null, { status: 503 });
    keys.push(new Headers(init.headers).get('Idempotency-Key') ?? '');
    if (keys.length === 1) return new Response(null, { status: 504 });
    if (keys.length === 2) return Response.json({ id: 'invalid receipt' });
    if (keys.length === 3) return Response.json({ code: 'invalid_task' }, { status: 422 });
    return Response.json({ id: receipt });
  });
  const controller = new TaskEditorController({ section: 'runs', id: 'new' });
  assert.equal(await controller.create(draft), false);
  assert.equal(keys.length, 1);
  assert.equal(await controller.create(draft), false);
  draft.configuration.concurrency++;
  assert.equal(await controller.create(draft), false);
  assert.equal(await controller.create(draft), true);
  assert.ok(keys[0]);
  assert.equal(keys[1], keys[0]);
  assert.notEqual(keys[2], keys[0]);
  assert.notEqual(keys[3], keys[2]);
  assert.ok(controller.notice.includes(receipt));
  assert.equal(controller.error, '');
  assert.equal(controller.destination, '/tasks/runs/' + receipt);
  assert.equal(await controller.refresh(), false);
  assert.ok(controller.refreshError);
});

test('manual tasks load the environment independently and retry without resetting the draft', async (t) => {
  const urls: string[] = [];
  const pending = Promise.withResolvers<Response>();
  t.mock.method(globalThis, 'fetch', async (url: string) => {
    urls.push(url);
    if (url.endsWith('/readiness')) return pending.promise;
    return Response.json([]);
  });
  const config = new TaskEditorController({ section: 'configs', id: 'new' });
  await config.refresh();
  assert.equal(config.configDraft?.revision, 0);
  assert.deepEqual(urls, []);
  const manual = new TaskEditorController({ section: 'runs', id: 'new' });
  await manual.refresh();
  assert.ok(manual.scheduleDraft);
  assert.equal(manual.environment.loading, true);
  manual.scheduleDraft.configuration.concurrency = 7;
  pending.resolve(new Response(null, { status: 503 }));
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(manual.environment.loading, false);
  assert.equal(manual.environment.readiness?.mode, undefined);
  assert.equal(manual.error, '');
  assert.deepEqual(urls.sort(), [
    '/api/web/management/tasks/readiness',
    '/api/web/management/tasks/request-configs',
  ]);
  for (const mode of ['mock', 'live', 'cloud']) {
    const read = t.mock.method(globalThis, 'fetch', async () =>
      Response.json({
        mode,
        workers: 1,
        dual_workers: 1,
        platforms: [],
        edge_jwks_url: 'https://example.test/.well-known/heyblog-edge-jwks.json',
        proof_jwks_url: 'https://example.test/.well-known/heyblog-proof-jwks.json',
      }),
    );
    await manual.environment.refresh();
    assert.equal(read.mock.callCount(), 1);
    assert.equal(read.mock.calls[0]?.arguments[0], '/api/web/management/tasks/readiness');
    assert.equal(manual.environment.readiness?.mode, mode);
    assert.equal(manual.scheduleDraft.configuration.concurrency, 7);
    read.mock.restore();
  }
});
test('configuration copies drop identity and bindings, then replace the form with the saved detail', async (t) => {
  const source = {
    id: '22222222-2222-4222-8222-222222222222',
    name: '当前认证',
    purpose: 'verification',
    enabled: true,
    archived: false,
    revision: 5,
    parameters: newSchedule().configuration,
    references: [],
    verification_default: true,
  };
  const methods: string[] = [];
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    methods.push(init.method ?? 'GET');
    assert.equal(url, '/api/web/management/tasks/request-configs');
    if (init.method === 'GET') return Response.json([source]);
    return Response.json({
      ...source,
      name: '当前认证 副本',
      id: receipt,
      revision: 1,
      enabled: false,
      verification_default: false,
    });
  });
  const editor = new TaskEditorController({ section: 'configs', id: 'new' });
  editor.readQuery(new URLSearchParams('archived=true&page=2&copy=' + source.id));
  await editor.refresh();
  const draft = editor.configDraft;
  assert.ok(draft);
  assert.equal(draft.enabled, false);
  assert.equal(draft.revision, 0);
  assert.equal('id' in draft, false);
  assert.equal('verification_default' in draft, false);
  assert.equal(await editor.saveConfig(draft), true);
  assert.equal(editor.destination, '/tasks/configs/' + receipt + '?archived=true&page=2');
  assert.deepEqual(methods, ['GET', 'POST']);
});
test('archived filters and page survive detail navigation and direct access', async (t) => {
  const schedules = Array.from({ length: 21 }, (_, index) => ({
    ...newSchedule(),
    name: '计划',
    id: String(index),
    archived: index === 20,
    next_at: null,
  }));
  t.mock.method(globalThis, 'fetch', async (url: string) =>
    Response.json(url.endsWith('/schedules') ? schedules : []),
  );
  const editor = new TaskEditorController({ section: 'schedules' });
  editor.readQuery(new URLSearchParams('archived=true&page=2'));
  assert.ok(await editor.refresh());
  assert.equal(editor.schedulePage.items[0]?.id, '20');
  const href = editor.href('/20');
  assert.equal(href, '/tasks/schedules/20?archived=true&page=2');
  const detail = new TaskEditorController({ section: 'schedules', id: '20' });
  detail.readQuery(new URL(href, 'https://example.test').searchParams);
  assert.ok(await detail.refresh());
  assert.equal(detail.schedulePage.items.length, 1);
  assert.equal(detail.schedulePage.items[0]?.archived, true);
  assert.equal(detail.backHref, '/tasks/schedules?archived=true&page=2#schedules-20');
  const returned = new TaskEditorController({ section: 'schedules' });
  const target = new URL(detail.backHref, 'https://example.test');
  returned.readQuery(target.searchParams, target.hash);
  const removed = schedules.shift();
  assert.ok(removed);
  assert.ok(await returned.refresh());
  assert.equal(returned.schedulePage.page, 1);
  assert.equal(returned.schedulePage.items.at(-1)?.id, '20');
  assert.equal(returned.href(), '/tasks/schedules?archived=true');
  schedules.unshift(removed);
  assert.ok(await returned.refresh());
  assert.equal(returned.schedulePage.page, 1);
  assert.equal(returned.schedulePage.items.at(-1)?.id, '19');
});
test('a direct request configuration link locates its page and ignores filtered or missing records', async (t) => {
  const configs = Array.from({ length: 41 }, (_, index) => ({
    id: String(index),
    name: '配置',
    purpose: 'monitor',
    revision: 1,
    enabled: false,
    archived: index === 40,
    parameters: newSchedule().configuration,
    references: [],
    verification_default: false,
  }));
  t.mock.method(globalThis, 'fetch', async (url: string) =>
    Response.json(url.endsWith('/request-configs') ? configs : []),
  );
  for (const [id, query, expected] of [
    ['32', '', 2],
    ['40', '', 1],
    ['40', 'archived=true', 3],
    ['missing', 'page=8', 2],
  ] as const) {
    const detail = new TaskEditorController({ section: 'configs', id });
    detail.readQuery(new URLSearchParams(query));
    const back = new URL(detail.backHref, 'https://example.test');
    const list = new TaskEditorController({ section: 'configs' });
    list.readQuery(back.searchParams, back.hash);
    assert.ok(await list.refresh());
    assert.equal(list.configPage.page, expected);
    assert.equal(list.archived, query === 'archived=true');
  }
});
test('builtin schedules cannot be duplicated or edited via direct links', async (t) => {
  const builtin = { ...newSchedule(), id: receipt, builtin: true, next_at: null };
  t.mock.method(globalThis, 'fetch', async (url: string) =>
    Response.json(url.endsWith('/schedules') ? [builtin] : []),
  );
  for (const mode of ['edit', 'copy']) {
    const editor = new TaskEditorController({
      section: 'schedules',
      id: mode === 'edit' ? receipt : 'new',
      edit: mode === 'edit',
    });
    editor.readQuery(new URLSearchParams('copy=' + receipt));
    assert.ok(await editor.refresh());
    assert.equal(editor.scheduleDraft, null);
  }
});
test('run now sends the overrides once and goes directly to the accepted run', async (t) => {
  const editor = new TaskEditorController({ section: 'schedules' });
  const request = t.mock.method(globalThis, 'fetch', async () =>
    Response.json({ id: receipt }, { status: 202 }),
  );
  const schedule = {
    ...newSchedule(),
    id: receipt,
    next_at: null,
    builtin: false,
    blocked_count: 0,
    blocked_at: null,
    blocked_reason: '',
  };
  const config = {
    id: receipt,
    purpose: 'monitor',
    revision: 4,
    name: '检测',
    parameters: newSchedule().configuration,
    enabled: true,
    archived: false,
    references: [],
    verification_default: false,
  } satisfies import('../src/api/task-center/configuration.types.ts').RequestConfig;
  schedule.revision = 2;
  schedule.configuration.request_config_id = config.id;
  editor.schedules = [schedule];
  editor.configs = [config];
  const options = { include_hidden: true, force_dual: true, exclude_sample: true };
  editor.configs = [{ ...config, revision: 5 }];
  assert.equal(await editor.run(schedule, config, options), false);
  assert.match(editor.error, /配置已更新/u);
  editor.configs = [config];
  editor.schedules = [{ ...schedule, revision: 3 }];
  assert.equal(await editor.run(schedule, config, options), false);
  assert.equal(request.mock.callCount(), 0);
  editor.schedules = [schedule];
  assert.ok(await editor.run(schedule, config, options));
  assert.equal(editor.destination, '/tasks/runs/' + receipt);
  assert.equal(request.mock.callCount(), 1);
  assert.equal(
    request.mock.calls[0]?.arguments[1]?.body,
    JSON.stringify({ ...options, revision: 2, request_config_revision: 4 }),
  );
});

test('the saved configuration keeps its protected bindings when refreshing fails', async (t) => {
  const original = {
    id: receipt,
    name: '监测',
    purpose: 'monitor',
    revision: 1,
    enabled: true,
    archived: false,
    verification_default: false,
    references: ['builtin'],
    parameters: newSchedule().configuration,
  } as const;
  const schedule = {
    ...newSchedule(),
    id: 'builtin',
    builtin: true,
    next_at: null,
    configuration: { ...newSchedule().configuration, request_config_id: receipt },
  };
  let written = false;
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    if (init.method === 'PUT') {
      written = true;
      return Response.json({ ...original, revision: 2, name: '新名称', references: [] });
    }
    if (written) return new Response(null, { status: 503 });
    return Response.json(url.endsWith('/schedules') ? [schedule] : [original]);
  });
  const editor = new TaskEditorController({ section: 'configs', id: receipt });
  assert.ok(await editor.refresh());
  assert.ok(editor.config);
  assert.ok(editor.protectedConfig(editor.config));
  assert.ok(await editor.saveConfig({ ...editor.config, name: '新名称' }, receipt));
  assert.ok(editor.refreshError);
  assert.equal(editor.config.revision, 2);
  assert.equal(editor.config.references[0], 'builtin');
  assert.ok(editor.protectedConfig(editor.config));
});
