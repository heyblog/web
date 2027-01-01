import assert from 'node:assert/strict';
import test from 'node:test';

import type { SessionUser } from '../src/api/auth/auth.types.ts';
import { requestAnnotation } from '../src/api/site-annotation/annotation.browser.ts';
import { forwardAnnotation } from '../src/api/site-annotation/annotation.server.ts';
import { annotationTarget } from '../src/api/site-annotation/annotation-contract.ts';
import {
  parseAnnotationPatch,
  parseFriendAdmission,
} from '../src/api/site-annotation/annotation-patch.ts';
import {
  parseAnnotationDetail,
  parseAnnotationOptions,
} from '../src/api/site-annotation/annotation-responses.ts';
import { managementNavigation } from '../src/application/management/navigation.ts';
import { canAnnotateSites } from '../src/application/site-annotation/annotation-access.ts';
import {
  annotationChanges,
  annotationDraft,
} from '../src/application/site-annotation/annotation-draft.ts';
import {
  attachFriendIssues,
  friendChoices,
  friendMessages,
  stageFriend,
} from '../src/application/site-annotation/annotation-friends.ts';
import { validateBasicAnnotation } from '../src/application/site-annotation/annotation-validation.ts';
import { annotationValues } from '../src/application/site-annotation/annotation-values.ts';
import {
  annotationProgressLabel,
  canAnnotateMode,
  eligiblePending,
  restorableArchivedLink,
} from '../src/application/site-annotation/annotation-view.ts';
import {
  buildSubmissionPayload,
  emptySubmission,
} from '../src/application/site-submission/site-submission.browser.ts';

test('an administrator can have annotation access without management workspace access', () => {
  const user: Pick<SessionUser, 'role' | 'permissions'> = {
    role: 'ADMIN',
    permissions: ['site_annotation.manage'],
  };
  assert.equal(canAnnotateSites(user), true);
  assert.deepEqual(managementNavigation(user), []);
  assert.equal(canAnnotateSites({ ...user, permissions: ['site.manage'] }), false);
});

const detail = parseAnnotationDetail({
  short_id: 'site123',
  name: 'Example',
  url: 'https://example.test',
  summary: 'About',
  blog_status: 'BLOG',
  quick_annotated: true,
  basic_annotated: false,
  friends_annotated: false,
  is_ai_operated: false,
  non_blog_reference: null,
  access_scope: 'ALL',
  revision: 7,
  updated_at: '2026-11-18T12:00:00Z',
  friend_version: 'a'.repeat(64),
  tags: [
    { id: 'primary', name: '一级分类', role: 'PRIMARY', level: 1 },
    { id: 'topic', name: '主题标签', role: 'TERTIARY', level: 3 },
    { id: 'warning', name: '待核实', role: 'WARNING', level: 3 },
  ],
  feeds: [
    {
      id: 'feed123',
      name: 'Example RSS',
      url: 'https://example.test/rss',
      format: 'RSS',
      is_default: true,
      is_enabled: true,
    },
  ],
  components: [],
  resources: [],
  outgoing: [
    {
      target_host: 'other.test',
      target_url: 'https://other.test',
      link_status: 'ACTIVE',
      target_site: {
        short_id: 'other123',
        name: 'Other site',
        summary: 'About other site',
        url: 'https://other.test',
        blog_status: 'HYBRID',
      },
    },
  ],
  incoming: [
    {
      source_short_id: 'source123',
      source_name: 'Other',
      source_url: 'https://source.test',
      source_summary: 'About the source',
      source_blog_status: 'BLOG',
      link_status: 'ACTIVE',
    },
  ],
});

test('AI operation can be set and cleared independently of classification and stage progress', () => {
  const pending = { ...detail, blog_status: 'UNREVIEWED' as const, quick_annotated: false };
  const draft = annotationDraft(pending);
  draft.is_ai_operated = true;
  const version = { expected_revision: detail.revision, friend_version: detail.friend_version };
  assert.deepEqual(annotationChanges(draft, pending, '').patch, {
    ...version,
    is_ai_operated: true,
  });

  const annotated = parseAnnotationDetail({ ...detail, is_ai_operated: true });
  const basic = annotationDraft(annotated);
  assert.equal(basic.is_ai_operated, true);
  basic.is_ai_operated = false;
  const { patch } = annotationChanges(basic, annotated, '');
  assert.deepEqual(parseAnnotationPatch(patch), { ...version, is_ai_operated: false });
  assert.throws(() => parseAnnotationPatch({ ...version, is_ai_operated: 'false' }));
  assert.deepEqual(annotationValues({ is_ai_operated: false }), [
    { name: '全站由 AI 或机器人运营', entries: ['否'] },
  ]);
});

test('partial annotation requests preserve saved versions and send explicit removals', () => {
  const annotated = { ...detail, friends_annotated: true };
  const draft = annotationDraft(annotated);
  assert.equal(annotationChanges(draft, annotated, 'reason alone').patch, null);

  const tag = draft.tags.find((tag) => tag.role === 'TERTIARY');
  const [feed] = draft.feeds;
  assert.ok(tag && feed);
  draft.tags = draft.tags.filter((item) => item !== tag);
  feed.name = 'RSS';
  draft.outgoing = [];
  assert.deepEqual(annotationChanges(draft, annotated, '  Reviewed  ').patch, {
    expected_revision: annotated.revision,
    friend_version: annotated.friend_version,
    reason: 'Reviewed',
    tags: [{ id: 'warning', role: 'WARNING' }],
    feeds: [
      {
        id: 'feed123',
        name: 'RSS',
        url: 'https://example.test/rss',
        format: 'RSS',
        is_default: true,
        is_enabled: true,
      },
    ],
    outgoing: [],
  });
});

test('partial friend edits survive reload and completion only removes explicitly deleted links', () => {
  const saved = parseAnnotationDetail({
    ...detail,
    outgoing: [
      ...detail.outgoing,
      {
        target_host: 'new.test',
        target_url: 'https://new.test/',
        link_status: 'ACTIVE',
        target_site: null,
      },
      {
        target_host: 'old.test',
        target_url: 'https://old.test/',
        link_status: 'INACTIVE',
        target_site: null,
      },
    ],
  });
  const draft = annotationDraft(saved);
  assert.deepEqual(
    draft.outgoing.map((link) => link.target_url),
    ['https://other.test', 'https://new.test/'],
  );
  assert.equal(annotationChanges(draft, saved, '').patch, null);
  draft.complete.friends = true;
  assert.equal(annotationChanges(draft, saved, '').patch?.outgoing, undefined);
  draft.outgoing.splice(0, 1);
  assert.deepEqual(annotationChanges(draft, saved, '').patch?.outgoing, [
    { target_url: 'https://new.test/', link_status: 'ACTIVE' },
  ]);
  draft.outgoing = [];
  assert.deepEqual(annotationChanges(draft, saved, '').patch?.outgoing, []);
});

test('staged confirmations and edited data can save together, even when fields are unchanged', () => {
  const pending = { ...detail, blog_status: 'UNREVIEWED' as const, quick_annotated: false };
  const draft = annotationDraft(pending);
  draft.blog_status = 'NON_BLOG';
  draft.blog_status = 'URL_INVALID';
  assert.deepEqual(annotationChanges(draft, pending, '').patch, {
    expected_revision: pending.revision,
    friend_version: pending.friend_version,
    blog_status: 'URL_INVALID',
  });

  draft.blog_status = 'BLOG';
  draft.complete.friends = true;
  draft.complete.basic = true;
  assert.deepEqual(annotationChanges(draft, pending, ''), {
    hasIneligibleChanges: false,
    unsavedClassification: false,
    patch: {
      expected_revision: pending.revision,
      friend_version: pending.friend_version,
      blog_status: 'BLOG',
      complete_stages: ['friends', 'basic'],
    },
  });
});

test('invalid sites have one classification and no eligible editing stages', () => {
  const invalid = parseAnnotationDetail({ ...detail, blog_status: 'URL_INVALID' });
  assert.deepEqual(annotationValues({ blog_status: invalid.blog_status }), [
    { name: '站点分类', entries: ['网址失效'] },
  ]);
  assert.equal(annotationProgressLabel(invalid, 'quick'), '已完成');
  for (const mode of ['basic', 'friends'] as const) {
    assert.equal(annotationProgressLabel(invalid, mode), '不适用');
    assert.equal(eligiblePending(invalid, mode), false);
  }
  const draft = annotationDraft(invalid);
  draft.blog_status = 'BLOG';
  draft.url = 'https://replacement.test/';
  const patch = annotationChanges(draft, invalid, '').patch;
  assert.deepEqual(patch, {
    expected_revision: invalid.revision,
    friend_version: invalid.friend_version,
    blog_status: 'BLOG',
    url: 'https://replacement.test/',
  });
  assert.throws(() => parseAnnotationPatch({ ...patch, url_invalid: true }));
});

test('changing a draft to hybrid excludes blog details and friend edits while retaining saved resources', () => {
  const saved = {
    ...detail,
    resources: [{ kind: 'SITEMAP' as const, url: 'https://example.test/sitemap.xml' }],
  };
  const draft = annotationDraft(saved);
  draft.resources = [{ key: -1, kind: 'LINK_PAGE', url: 'https://example.test/links' }];
  draft.name = 'Draft blog name';
  draft.complete.basic = true;
  draft.complete.friends = true;
  draft.blog_status = 'HYBRID';
  const { patch, hasIneligibleChanges } = annotationChanges(draft, saved, '');
  assert.equal(hasIneligibleChanges, true);
  assert.equal(patch?.name, undefined);
  assert.equal(patch?.complete_stages, undefined);
  assert.equal(patch?.resources, undefined);
  assert.equal(patch?.outgoing, undefined);
  assert.equal(patch?.blog_status, 'HYBRID');
});

const primary = { id: 'primary', name: '技术', level: 1 as const };
const secondary = { id: 'secondary', name: '实践', level: 2 as const, parent_id: primary.id };
const options = parseAnnotationOptions({
  tags: [primary, secondary],
  cascades: [{ id: 'cascade', level1: primary, level2: secondary }],
  components: [{ id: 'existing', name: 'Existing', is_open_source: true }],
  program_dependencies: [{ program_id: 'existing', component_id: 'runtime', role: 'RUNTIME' }],
  private_program_id: '',
});

test('partial details can be saved while the first completion requires a classification and program', () => {
  const draft = annotationDraft(detail, options);
  draft.name = 'Partial edit';
  const partial = annotationChanges(draft, detail, '', options).patch;
  assert.ok(partial);
  assert.equal(validateBasicAnnotation(draft, detail, options, partial), null);

  draft.complete.basic = true;
  const incomplete = annotationChanges(draft, detail, '', options).patch;
  assert.ok(incomplete);
  assert.equal(
    validateBasicAnnotation(draft, detail, options, incomplete)?.field,
    'classification',
  );

  draft.tags.push({ ...secondary, role: 'SECONDARY' });
  const classified = annotationChanges(draft, detail, '', options).patch;
  assert.ok(classified);
  assert.equal(classified.tag_cascade_id, 'cascade');
  assert.equal(
    validateBasicAnnotation(draft, detail, options, classified)?.field,
    'program-search',
  );

  const ready = parseAnnotationDetail({
    ...detail,
    tag_cascade_id: 'cascade',
    tags: [
      { ...primary, role: 'PRIMARY' },
      { ...secondary, role: 'SECONDARY' },
    ],
    components: [{ id: 'existing', name: 'Existing', role: 'SITE_PROGRAM' }],
  });
  const completed = annotationDraft(ready, options);
  completed.complete.basic = true;
  const completion = annotationChanges(completed, ready, '', options).patch;
  assert.ok(completion);
  assert.deepEqual(completion.complete_stages, ['basic']);
  assert.equal(completion.tag_cascade_id, undefined);
  assert.equal(completion.program, undefined);
  assert.equal(validateBasicAnnotation(completed, ready, options, completion), null);
});

test('basic edits carry direct catalog suggestions through the patch without dropping warnings or ancillary components', () => {
  const saved = parseAnnotationDetail({
    ...detail,
    components: [{ id: 'extra', role: 'OTHER', name: 'Existing extension' }],
  });
  const draft = annotationDraft(saved, options);
  draft.tags.push({
    id: 'draft-tag',
    role: 'TERTIARY',
    name: '新标签',
    suggestedName: '新标签',
    description: '说明',
  });
  draft.program = {
    kind: 'custom',
    name: 'Custom',
    homepageURL: 'https://program.test/',
    repositoryURL: '',
    isOpenSource: true,
    dependencies: [{ id: 'existing', name: 'Existing', role: 'LANGUAGE' }],
  };
  const [feed] = draft.feeds;
  assert.ok(feed);
  feed.url = '/feed';
  draft.sitemap = '/sitemap.xml';
  const patch = parseAnnotationPatch(annotationChanges(draft, saved, '', options).patch);
  assert.deepEqual(patch.tags, [
    { id: 'topic', role: 'TERTIARY' },
    { name: '新标签', description: '说明', role: 'TERTIARY' },
    { id: 'warning', role: 'WARNING' },
  ]);
  assert.equal(patch.program?.[0]?.suggested_name, 'Custom');
  assert.equal(patch.program_dependencies?.[0]?.id, 'existing');
  assert.equal(patch.additional_components, undefined);
  assert.equal(patch.feeds?.[0]?.url, '/feed');
  assert.deepEqual(patch.resources, [{ kind: 'SITEMAP', url: '/sitemap.xml' }]);
  assert.equal(validateBasicAnnotation(draft, saved, options, patch), null);
  draft.sitemap = '/feed';
  const collision = annotationChanges(draft, saved, '', options).patch;
  assert.ok(collision);
  assert.equal(
    validateBasicAnnotation(draft, saved, options, collision)?.field,
    'feed-url-feed123',
  );
  draft.sitemap = '/sitemap.xml';

  draft.name = '汉'.repeat(54);
  const tooLong = annotationChanges(draft, saved, '', options).patch;
  assert.ok(tooLong);
  assert.equal(validateBasicAnnotation(draft, saved, options, tooLong)?.field, 'name');
});

const browserHeaders = {
  Accept: 'application/json',
  'Sec-Fetch-Site': 'same-origin',
  'Sec-Fetch-Mode': 'same-origin',
  'Sec-Fetch-Dest': 'empty',
};

test('annotation HTTP boundary denies cross-origin reads, navigation, unsupported paths and unbounded writes', async () => {
  const url = 'https://web.test/api/web/management/site-annotations';
  assert.equal((await forwardAnnotation(new Request(url), '')).status, 403);
  assert.equal(
    (
      await forwardAnnotation(
        new Request(url, {
          headers: {
            ...browserHeaders,
            Origin: 'https://elsewhere.test',
          },
        }),
        '',
      )
    ).status,
    403,
  );
  assert.equal(
    (
      await forwardAnnotation(
        new Request(url, {
          headers: {
            ...browserHeaders,
            'Sec-Fetch-Dest': 'document',
          },
        }),
        '',
      )
    ).status,
    403,
  );
  assert.equal(
    (
      await forwardAnnotation(
        new Request(url, { headers: browserHeaders }),
        'site123/history/extra',
      )
    ).status,
    404,
  );
  const patch = (body: string) =>
    new Request(`${url}/site123`, {
      method: 'PATCH',
      headers: {
        ...browserHeaders,
        Origin: 'https://web.test',
        'Content-Type': 'application/json',
      },
      body,
    });
  assert.equal((await forwardAnnotation(patch('{}'), 'options')).status, 404);
  assert.equal((await forwardAnnotation(patch('[]'), 'site123')).status, 400);
  assert.equal(
    (
      await forwardAnnotation(
        patch(
          JSON.stringify({
            expected_revision: detail.revision,
            friend_version: detail.friend_version,
            access_scope: 'CN',
          }),
        ),
        'site123',
      )
    ).status,
    400,
  );
  assert.equal(parseAnnotationDetail({ ...detail, access_scope: null }).access_scope, null);
  assert.equal(parseAnnotationDetail({ ...detail, access_scope: 'GL' }).access_scope, 'GL');
  assert.equal(
    (await forwardAnnotation(patch(JSON.stringify({ summary: '接'.repeat(100_000) })), 'site123'))
      .status,
    413,
  );
});

test('annotation HTTP boundary forwards only permitted query and mutation fields', async (context) => {
  context.mock.method(globalThis, 'fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    requests.push(new Request(input, init));
    return Response.json(
      {},
      { headers: { Location: 'https://elsewhere.test', 'Set-Cookie': 'session=new; HttpOnly' } },
    );
  });
  const requests: Request[] = [];
  const url = 'https://web.test/api/web/management/site-annotations';
  const originalOrigin = process.env.WEB_API_BASE_URL;
  const originalToken = process.env.API_WEB_TOKEN;
  context.after(() => {
    if (originalOrigin === undefined) delete process.env.WEB_API_BASE_URL;
    else process.env.WEB_API_BASE_URL = originalOrigin;
    if (originalToken === undefined) delete process.env.API_WEB_TOKEN;
    else process.env.API_WEB_TOKEN = originalToken;
  });
  process.env.AUTH_API_BASE_URL = 'http://api.internal';
  process.env.API_AUTH_WEB_TOKEN = 'auth-test-service-token-0123456789abcdef';
  process.env.WEB_API_BASE_URL = 'http://api.internal';
  process.env.API_WEB_TOKEN = 'test-web-service-token-0123456789abcdef';
  await forwardAnnotation(
    new Request(`${url}?status=&page=2&q=%E5%8D%9A%E5%AE%A2&extra=x`, {
      headers: browserHeaders,
    }),
    '',
  );
  assert.equal(
    requests[0]?.url,
    'http://api.internal/api/web/management/site-annotations?status=UNREVIEWED&q=%E5%8D%9A%E5%AE%A2&page=2',
  );

  const response = await forwardAnnotation(
    new Request(`${url}/site123?q=wrong`, {
      method: 'PATCH',
      headers: {
        ...browserHeaders,
        Origin: 'https://web.test',
        'Content-Type': 'application/json',
        Cookie: 'session=old',
      },
      body: JSON.stringify({
        expected_revision: 7,
        friend_version: detail.friend_version,
        feeds: [],
        blog_status: 'BLOG',
        complete_stages: ['friends', 'basic'],
        incoming: [],
        visibility: 'REMOVED',
      }),
    }),
    'site123',
  );
  const forwarded = requests[1];
  assert.equal(forwarded?.url, 'http://api.internal/api/web/management/site-annotations/site123');
  assert.equal(forwarded?.method, 'PATCH');
  assert.equal(forwarded?.headers.get('Cookie'), 'session=old');
  assert.deepEqual(await forwarded?.json(), {
    expected_revision: 7,
    friend_version: detail.friend_version,
    feeds: [],
    blog_status: 'BLOG',
    complete_stages: ['friends', 'basic'],
  });
  await forwardAnnotation(
    new Request(`${url}?mode=quick&progress=done&status=URL_INVALID&q=term&extra=x`, {
      headers: browserHeaders,
    }),
    '',
  );
  await forwardAnnotation(
    new Request(`${url}/next?mode=basic&exclude=site123&extra=x`, { headers: browserHeaders }),
    'next',
  );
  assert.equal(
    requests[2]?.url,
    'http://api.internal/api/web/management/site-annotations?mode=quick&progress=done&status=URL_INVALID&q=term',
  );
  assert.equal(
    requests[3]?.url,
    'http://api.internal/api/web/management/site-annotations/next?mode=basic&exclude=site123',
  );
  assert.equal(response.headers.get('Cache-Control'), 'private, no-store');
  assert.equal(response.headers.get('Location'), null);
  assert.deepEqual(response.headers.getSetCookie(), ['session=new; HttpOnly']);
});

test('a queued annotation must still be writable and incomplete when switching sites', () => {
  assert.equal(eligiblePending(detail, 'basic'), true);
  assert.equal(eligiblePending(detail, 'quick'), false);
  for (const blocker of ['owned', 'pending', 'removed'] as const) {
    assert.equal(eligiblePending({ ...detail, blocker }, 'basic'), false);
  }
  assert.equal(eligiblePending({ ...detail, blog_status: 'NON_BLOG' }, 'basic'), false);
});

test('archived friend restoration requires current blog eligibility without rewriting history', () => {
  const archived = detail.outgoing[0]!;
  const current = {
    ...archived,
    target_host: 'moved.test',
    target_url: 'https://moved.test/blog',
    target_site: {
      ...archived.target_site!,
      blog_status: 'BLOG' as const,
      url: 'https://moved.test/blog',
    },
  };
  const reference = {
    captured_at: detail.updated_at,
    site: {},
    outgoing: [archived],
    incoming: detail.incoming,
    eligible_outgoing: [current],
  };
  const parsed = parseAnnotationDetail({ ...detail, non_blog_reference: reference });
  const recovery = restorableArchivedLink(parsed.non_blog_reference, archived);
  assert.equal(recovery?.target_url, 'https://moved.test/blog');
  assert.equal(recovery?.target_site?.blog_status, 'BLOG');
  assert.deepEqual(parsed.non_blog_reference?.outgoing, [archived]);
  assert.equal(parsed.non_blog_reference?.outgoing[0]?.target_site?.blog_status, 'HYBRID');

  for (const blog_status of ['UNREVIEWED', 'HYBRID', 'NON_BLOG'] as const) {
    const unavailable = parseAnnotationDetail({
      ...detail,
      non_blog_reference: {
        ...reference,
        eligible_outgoing: [{ ...current, target_site: { ...current.target_site, blog_status } }],
      },
    });
    assert.equal(restorableArchivedLink(unavailable.non_blog_reference, archived), undefined);
  }
  const legacy = parseAnnotationDetail({
    ...detail,
    non_blog_reference: { ...reference, eligible_outgoing: undefined },
  });
  assert.equal(restorableArchivedLink(legacy.non_blog_reference, archived), undefined);
  assert.deepEqual(legacy.non_blog_reference?.outgoing, [archived]);
});

test('an archived registered friend cannot be restored onto a replacement record at the same host', () => {
  const archived = detail.outgoing[0]!;
  const replacement = {
    ...archived,
    target_site: {
      ...archived.target_site!,
      short_id: 'replacement123',
      blog_status: 'BLOG' as const,
    },
  };
  const reference = {
    captured_at: detail.updated_at,
    site: {},
    outgoing: [archived],
    incoming: [],
    eligible_outgoing: [replacement],
  };
  assert.equal(restorableArchivedLink(reference, archived), undefined);
  assert.equal(restorableArchivedLink(reference, { ...archived, target_site: null }), replacement);
});

test('only blog records can edit profile and active friend details', () => {
  for (const status of ['UNREVIEWED', 'HYBRID', 'NON_BLOG'] as const) {
    assert.equal(canAnnotateMode('quick', status), true);
    assert.equal(canAnnotateMode('basic', status), false);
    assert.equal(canAnnotateMode('friends', status), false);
  }
  assert.equal(canAnnotateMode('basic', 'BLOG'), true);
  assert.equal(canAnnotateMode('friends', 'BLOG'), true);
});

test('unknown hosts offer both paths, pending submissions may only be recorded externally', () => {
  const draft = annotationDraft(detail, null);
  const results = { items: [], external_url: 'https://new.test/', pending_create: false };
  const choices = friendChoices(results, draft, null, true);
  assert.deepEqual(
    choices.map((item) => item.kind),
    ['admit', 'external'],
  );
  assert.ok(choices.every((item) => !item.disabled));
  const pending = friendChoices({ ...results, pending_create: true }, draft, null, true);
  assert.ok(pending[0]?.disabled);
  assert.equal(pending[1]?.disabled, undefined);
  stageFriend(draft, 25, results.external_url);
  assert.ok(
    friendChoices({ ...results, external_url: 'http://NEW.test/abc' }, draft, null, true).every(
      (item) => item.disabled,
    ),
  );
  assert.ok(friendChoices(results, draft, 25, true).every((item) => !item.disabled));
  const blocked = friendChoices(
    {
      items: [
        {
          short_id: 'site789',
          url: 'https://delete.test',
          name: '待删除',
          summary: '',
          blog_status: 'BLOG',
          blocker: 'pending_delete',
        },
      ],
      pending_create: false,
    },
    draft,
    null,
    true,
  );
  assert.equal(blocked.length, 1);
  assert.equal(blocked[0]?.disabled, friendMessages.pending_delete);
});

test('save failures identify every affected row and replacing one target preserves other errors', async (t) => {
  const draft = annotationDraft(detail, null);
  stageFriend(draft, 25, 'https://new.test');
  const patch = annotationChanges(draft, detail, '', null).patch;
  assert.ok(patch);
  t.mock.method(globalThis, 'fetch', async () =>
    Response.json(
      {
        code: 'friend_endpoint_excluded',
        invalid_params: [
          { name: 'outgoing[1].target_url', reason: 'hybrid' },
          { name: 'outgoing[0].target_url', reason: 'pending_delete' },
          { name: 'outgoing[0].target_url', reason: 'unsafe detail' },
          { name: 'other', reason: 'removed' },
        ],
      },
      { status: 422 },
    ),
  );
  const result = await requestAnnotation(detail.short_id, patch);
  assert.equal(result.kind, 'error');
  assert.equal(result.issues?.length, 2);
  assert.equal(attachFriendIssues(draft, result.issues ?? []), 25);
  assert.equal(draft.outgoing[0]?.issue, 'pending_delete');
  stageFriend(draft, 25, 'https://replacement.test');
  assert.equal(draft.outgoing[0]?.issue, undefined);
  assert.equal(draft.outgoing[1]?.issue, 'hybrid');
  assert.deepEqual(annotationChanges(draft, detail, '', null).patch?.outgoing?.[0], {
    target_url: 'https://replacement.test',
    link_status: 'ACTIVE',
  });
});

test('friend lookup and admission constrain paths, origin and accepted fields', async () => {
  const path = 'site123/friend-targets';
  const query = new URLSearchParams({ q: 'new.test', extra: 'ignored' });
  assert.equal(annotationTarget(path, 'GET', query), '/site123/friend-targets?q=new.test');
  assert.equal(annotationTarget(path, 'POST', query), '/site123/friend-targets');
  assert.equal(annotationTarget(path, 'PATCH', query), null);
  assert.equal(annotationTarget('next/friend-targets', 'POST', query), null);
  const site = buildSubmissionPayload(emptySubmission({ notifyByEmail: false }), 'CREATE').site;
  assert.deepEqual(parseFriendAdmission({ ...site, reviewer: 'ignored' }), site);
  assert.throws(() => parseFriendAdmission({ ...site, tags: [{ level: 4 }] }));
  const response = await forwardAnnotation(
    new Request('https://admin.test/' + path, {
      method: 'POST',
      headers: { Origin: 'https://other.test' },
      body: JSON.stringify(site),
    }),
    path,
  );
  assert.equal(response.status, 403);
});

test('history hides missing taxonomy and component IDs while keeping resolved names', () => {
  const values = annotationValues({
    tag_cascade_id: 'missing-path',
    tags: [
      { id: 'missing-tag', role: 'TERTIARY' },
      { id: 'resolved', name: '设计', role: 'TERTIARY' },
    ],
    components: [{ id: 'missing-component', role: 'SITE_PROGRAM' }],
  });
  const entries = values.flatMap((item) => item.entries).join(' ');
  assert.doesNotMatch(entries, /missing-|resolved/u);
  assert.match(entries, /分类路径不可用.*标签不可用.*设计.*组件不可用/u);
});
