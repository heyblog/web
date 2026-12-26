import assert from 'node:assert/strict';
import test, { type TestContext } from 'node:test';

import { parseAnnotationDetail } from '../src/api/site-annotation/annotation-responses.ts';
import {
  annotationChanges,
  annotationDraft,
} from '../src/application/site-annotation/annotation-draft.ts';
import {
  protectAnnotationExit,
  savePrompt,
} from '../src/application/site-annotation/annotation-navigation.browser.ts';
import {
  clearAnnotationDrafts,
  readAnnotationDraft,
  storeAnnotationDraft,
} from '../src/application/site-annotation/annotation-session.browser.ts';
import { addFeed } from '../src/application/site-submission/site-submission.browser.ts';

function stub(t: TestContext, key: string, value: unknown) {
  const previous = Object.getOwnPropertyDescriptor(globalThis, key);
  Object.defineProperty(globalThis, key, { configurable: true, value });
  t.after(() => {
    if (previous) Object.defineProperty(globalThis, key, previous);
    else Reflect.deleteProperty(globalThis, key);
  });
}

function session(t: TestContext) {
  const storage = new Map<string, string>();
  stub(t, 'sessionStorage', {
    get length() {
      return storage.size;
    },
    key: (index: number) => [...storage.keys()][index],
    getItem: (key: string) => storage.get(key) ?? null,
    setItem: (key: string, value: string) => storage.set(key, value),
    removeItem: (key: string) => storage.delete(key),
  });
  const site = parseAnnotationDetail({
    short_id: 'site123',
    revision: 5,
    friend_version: 'v1',
    name: 'Example',
    url: 'https://example.test',
    updated_at: '2026-11-18T12:00:00Z',
    summary: '',
    blog_status: 'BLOG',
    quick_annotated: true,
    basic_annotated: false,
    friends_annotated: true,
    is_ai_operated: false,
    non_blog_reference: null,
    access_scope: null,
    outgoing: [
      {
        target_url: 'https://other.test',
        target_host: 'other.test',
        link_status: 'ACTIVE',
        target_site: {
          name: 'Target profile',
          short_id: 'other123',
          url: 'https://other.test',
          summary: '',
          blog_status: 'BLOG',
        },
      },
    ],
  });
  const draft = annotationDraft(site);
  draft.name = 'Unsaved name';
  const value = { draft, reason: 'Review', mode: 'basic' as const };
  return { storage, site, draft, value };
}

test('refresh restores editable draft fields without persisting friend profiles or reusing row identifiers', (t) => {
  const { storage, site, draft, value } = session(t);
  draft.tags = [{ id: 'primary', name: 'First level', role: 'PRIMARY', level: 1 }];
  draft.outgoing.push({ key: -1, target_url: 'https://new.test', link_status: 'ACTIVE' });
  draft.complete.friends = true;
  draft.program = {
    kind: 'custom',
    name: 'Example',
    homepageURL: '',
    repositoryURL: '',
    isOpenSource: null,
    dependencies: [],
  };
  addFeed(draft);
  assert.ok(storeAnnotationDraft('actor', site, value));
  assert.doesNotMatch([...storage.values()].join(''), /Target profile/u);
  const baseline = annotationDraft(site);
  const saved = readAnnotationDraft('actor', site, baseline);
  assert.ok(saved);
  assert.equal(saved.mode, value.mode);
  assert.equal(saved.reason, value.reason);
  assert.equal(baseline.name, site.name);
  assert.equal(saved.draft.outgoing[0]?.target_site?.name, 'Target profile');
  assert.deepEqual(
    annotationChanges(saved.draft, site, saved.reason),
    annotationChanges(draft, site, value.reason),
  );
  assert.ok(saved.draft.outgoing.every((row) => row.key >= 0));
  addFeed(saved.draft);
  assert.notEqual(saved.draft.feeds[0]?.id, saved.draft.feeds[1]?.id);
});

test('a restored invalid URL classification cannot submit unfinished basic changes', (t) => {
  const { site, draft, value } = session(t);
  draft.tags = [{ id: 'first', name: 'First', role: 'PRIMARY' }];
  draft.blog_status = 'URL_INVALID';
  storeAnnotationDraft('actor', site, { ...value, mode: 'quick' });
  const saved = readAnnotationDraft('actor', site, annotationDraft(site));
  assert.ok(saved);
  const changes = annotationChanges(saved.draft, site, saved.reason);
  assert.equal(changes.patch?.blog_status, 'URL_INVALID');
  assert.equal(changes.patch?.name, undefined);
  assert.equal(changes.patch?.tag_cascade_id, undefined);
  assert.ok(changes.hasIneligibleChanges);
  assert.equal(changes.unsavedClassification, false);
});

test('recovery isolates actors and sites, flags stale drafts and drops read-only drafts', (t) => {
  const { storage, site, draft, value } = session(t);
  storeAnnotationDraft('actor', site, value);
  assert.equal(readAnnotationDraft('other', site, draft), null);
  assert.equal(readAnnotationDraft('actor', { ...site, short_id: 'elsewhere' }, draft), null);
  assert.ok(readAnnotationDraft('actor', site, draft));
  for (const change of [{ revision: 6 }, { friend_version: 'v2' }]) {
    assert.equal(readAnnotationDraft('actor', { ...site, ...change }, draft)?.stale, true);
  }
  assert.equal(readAnnotationDraft('actor', { ...site, blocker: 'owned' }, draft), null);
  assert.equal(storage.size, 0);
  storeAnnotationDraft('actor', site, value);
  storeAnnotationDraft('actor', site, null);
  assert.equal(storage.size, 0);
  storeAnnotationDraft('actor', site, value);
  storeAnnotationDraft('actor', { ...site, short_id: 'other' }, value);
  storage.set('unrelated', 'preserve');
  clearAnnotationDrafts();
  assert.deepEqual([...storage.entries()], [['unrelated', 'preserve']]);
});

test('corrupt or disabled session storage does not prevent editing', (t) => {
  const { storage, site, draft, value } = session(t);
  storeAnnotationDraft('actor', site, value);
  const [key] = storage.keys();
  assert.ok(key);
  const raw = storage.get(key);
  assert.ok(raw);
  for (const input of ['{', raw.replace('"BLOG"', '"unknown"')]) {
    storage.set(key, input);
    assert.equal(readAnnotationDraft('actor', site, draft), null);
    assert.equal(storage.size, 0);
  }
  Object.defineProperty(globalThis, 'sessionStorage', {
    configurable: true,
    get() {
      throw new Error('Unavailable');
    },
  });
  assert.equal(storeAnnotationDraft('actor', site, value), false);
  assert.equal(readAnnotationDraft('actor', site, draft), null);
  clearAnnotationDrafts();
});

test('classification risks appear together only when applicable', () => {
  assert.equal(savePrompt(false, false), null);
  assert.match(savePrompt(true, true)?.message ?? '', /入链.*出链.*不适用/u);
  assert.doesNotMatch(savePrompt(false, true)?.message ?? '', /入链/u);
  assert.doesNotMatch(savePrompt(true, false)?.message ?? '', /不适用/u);
});

test('annotation links and logout wait for a single choice, leaving previews and local anchors alone', async (t) => {
  const location = Object.assign(new URL('https://web.test/annotation/site123'), {
    assign: t.mock.fn(),
  });
  const document = new EventTarget();
  class Link {
    href = 'https://web.test/annotation/sites';
    target = '';
    download = false;
    closest() {
      return this;
    }
    hasAttribute() {
      return this.download;
    }
  }
  class Logout {
    action = 'https://web.test/api/web/auth/logout';
    requestSubmit = t.mock.fn();
  }
  stub(t, 'location', location);
  stub(t, 'document', document);
  stub(t, 'Element', Link);
  stub(t, 'HTMLFormElement', Logout);
  const state = { busy: false, dirty: true };
  const confirm = t.mock.fn(async () => false);
  const cleanup = protectAnnotationExit(() => state, confirm);
  function attempt(target: Link | Logout) {
    const event = new Event(target instanceof Link ? 'click' : 'submit', { cancelable: true });
    Object.defineProperties(event, { target: { value: target }, button: { value: 0 } });
    document.dispatchEvent(event);
    return event.defaultPrevented;
  }
  for (const props of [
    { target: '_blank' },
    { download: true },
    { href: location.href + '#local' },
  ]) {
    assert.equal(attempt(Object.assign(new Link(), props)), false);
  }
  state.busy = true;
  assert.equal(attempt(new Link()), true);
  state.busy = false;
  assert.equal(confirm.mock.callCount(), 0);
  assert.equal(attempt(new Link()), true);
  assert.equal(attempt(new Link()), true);
  await Promise.resolve();
  assert.equal(confirm.mock.callCount(), 1);
  assert.equal(location.assign.mock.callCount(), 0);
  confirm.mock.mockImplementation(async () => true);
  const logout = new Logout();
  assert.equal(attempt(logout), true);
  await Promise.resolve();
  assert.equal(logout.requestSubmit.mock.callCount(), 1);
  assert.equal(attempt(new Link()), true);
  await Promise.resolve();
  assert.equal(location.assign.mock.callCount(), 1);
  cleanup();
  assert.equal(attempt(new Link()), false);
});
