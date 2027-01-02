import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';

import { refreshHome } from '../src/api/home/home.browser.ts';
import { parseHomeView } from '../src/api/home/home.responses.ts';
import {
  formatSiteJoinedAt,
  formatSiteUpdatedAt,
  siteDetailPath,
} from '../src/application/site-profile/site-card.shared.ts';
import {
  blogCardClassification,
  createBlogCardTags,
  resolveAnchoredDialogLayout,
  resolveVisibleTagCount,
} from '../src/components/home/blog-card-layout.shared.ts';

import { profile } from './site-og.fixture.ts';

test('blog card expansion does not emit inline styles blocked by the CSP', async () => {
  const source = await readFile(
    new URL('../src/components/home/BlogCardContent.svelte', import.meta.url),
    'utf8',
  );

  assert.doesNotMatch(source, /style:|style=/);
});

test('formats joined dates without depending on the server timezone', () => {
  assert.equal(formatSiteJoinedAt('2025-01-02T23:30:00-08:00'), '2025/01');
  assert.equal(formatSiteJoinedAt('invalid'), '已加入目录');
});

test('formats site information update dates independently from joined dates', () => {
  assert.equal(formatSiteUpdatedAt('2025-02-03T23:30:00-08:00'), '2025/02/04');
  assert.equal(formatSiteUpdatedAt('invalid'), '信息更新时间未知');
});

test('always uses the short ID for internal site detail routes', () => {
  assert.equal(siteDetailPath({ shortId: 'A1b2C3d4E' }), '/site/A1b2C3d4E');
});

test('refreshes home data through the same-origin web endpoint', async () => {
  let requestURL: string | URL | Request | undefined;
  let requestInit: RequestInit | undefined;
  const expected = { siteCount: 0, verifiedSiteCount: 0, announcements: [], sites: [] };

  const result = await refreshHome(undefined, async (input, init) => {
    requestURL = input;
    requestInit = init;
    return Response.json(expected);
  });

  assert.equal(requestURL, '/api/web/public/home');
  assert.equal(requestInit?.cache, 'no-store');
  assert.equal(new Headers(requestInit?.headers).get('Accept'), 'application/json');
  assert.deepEqual(result, expected);
});

test('rejects failed home refresh responses without exposing their body', async () => {
  await assert.rejects(
    refreshHome(undefined, async () => new Response('internal details', { status: 503 })),
    /status 503/,
  );
});

test('home rejects the retired single-announcement shape and unsafe carousel actions', () => {
  assert.equal(
    parseHomeView({ siteCount: 0, verifiedSiteCount: 0, announcement: null, sites: [] }),
    null,
  );
  assert.equal(
    parseHomeView({ siteCount: 0, verifiedSiteCount: 0, announcements: [{}], sites: [] }),
    null,
  );
  assert.deepEqual(
    parseHomeView({ siteCount: 0, verifiedSiteCount: 0, announcements: [], sites: [] }),
    {
      siteCount: 0,
      verifiedSiteCount: 0,
      announcements: [],
      sites: [],
    },
  );
});

test('keeps the classification fallback in the tag row', () => {
  assert.equal(
    blogCardClassification({
      level1: { name: '技术' },
      level2: { name: '写作' },
    }),
    '技术 - 写作',
  );
  assert.equal(blogCardClassification(null), '未分类');
  assert.deepEqual(
    createBlogCardTags({ classification: null, warnings: [], tertiaryTags: [] }).map(
      (tag) => tag.label,
    ),
    ['未分类'],
  );
});

test('gives warnings priority over tertiary tags', () => {
  const tags = createBlogCardTags({
    classification: { level1: { name: '技术' }, level2: { name: '写作' } },
    warnings: [{ name: '访问较慢', description: '部分网络访问较慢。' }],
    tertiaryTags: [{ name: '开源' }],
  });
  assert.deepEqual(
    tags.map((tag) => [tag.label, tag.tone]),
    [
      ['技术 - 写作', 'classification'],
      ['访问较慢', 'warning'],
      ['开源', 'secondary'],
    ],
  );
});

test('keeps all blog card tags that fit within two rows', () => {
  assert.equal(
    resolveVisibleTagCount({
      containerWidth: 100,
      tagWidths: [40, 40, 40],
      counterWidths: [0, 24, 24, 24],
      gap: 6,
    }),
    3,
  );
});

test('reserves room for a hidden-tag counter on the compact single row', () => {
  assert.equal(
    resolveVisibleTagCount({
      containerWidth: 100,
      tagWidths: [40, 40, 40],
      counterWidths: [0, 24, 24, 24],
      gap: 6,
      maxRows: 1,
    }),
    1,
  );
});

test('reserves room for the hidden-tag counter in the second row', () => {
  assert.equal(
    resolveVisibleTagCount({
      containerWidth: 100,
      tagWidths: [40, 40, 40, 40, 40],
      counterWidths: [0, 24, 24, 24, 24, 24],
      gap: 6,
    }),
    3,
  );
});

test('removes an additional visible tag when a wider counter requires it', () => {
  assert.equal(
    resolveVisibleTagCount({
      containerWidth: 100,
      tagWidths: [45, 45, 45, 45, 45],
      counterWidths: [0, 55, 55, 55, 55, 55],
      gap: 6,
    }),
    2,
  );
});

test('defers blog card tag clipping until a measurable width is available', () => {
  assert.equal(
    resolveVisibleTagCount({
      containerWidth: 0,
      tagWidths: [40, 40, 40],
      counterWidths: [0, 24, 24, 24],
      gap: 6,
    }),
    3,
  );
});

test('anchors an expanded card inside the viewport without changing its source width', () => {
  const layout = resolveAnchoredDialogLayout({
    source: { left: 24, top: 120, width: 320, height: 256 },
    dialogHeight: 480,
    viewport: { width: 375, height: 667 },
  });

  assert.deepEqual(layout, {
    left: 24,
    top: 120,
    width: 320,
    maxHeight: 635,
  });
});

test('clamps an expanded card to the viewport inset when its source is near an edge', () => {
  const layout = resolveAnchoredDialogLayout({
    source: { left: 900, top: 650, width: 420, height: 256 },
    dialogHeight: 620,
    viewport: { width: 1280, height: 720 },
  });

  assert.deepEqual(layout, {
    left: 844,
    top: 84,
    width: 420,
    maxHeight: 688,
  });
});

test('keeps the expanded card over its grid slot after a column change moves it offscreen', () => {
  for (const top of [-180, 950]) {
    const source = { left: 32, top, width: 332, height: 190 };
    const layout = resolveAnchoredDialogLayout({
      source,
      dialogHeight: 410,
      viewport: { width: 1024, height: 700 },
      reflow: true,
    });
    assert.ok(layout.top <= source.top);
    assert.ok(layout.top + 410 >= source.top + source.height);
  }
});

test('home refresh only accepts boolean AI operation flags', () => {
  const view = (isAiOperated: unknown) => ({
    siteCount: 1,
    verifiedSiteCount: 1,
    announcements: [],
    sites: [{ ...profile, defaultFeed: null, sitemapUrl: null, isAiOperated }],
  });
  assert.equal(parseHomeView(view(true))?.sites[0]?.isAiOperated, true);
  assert.equal(parseHomeView(view(false))?.sites[0]?.isAiOperated, false);
  assert.equal(parseHomeView(view('false')), null);
});

test('home refresh rejects missing, negative, and unsafe metric counts', () => {
  const card = { ...profile, defaultFeed: null, sitemapUrl: null };
  const view = { siteCount: 1, verifiedSiteCount: 1, announcements: [], sites: [card] };
  assert.ok(parseHomeView(view));
  for (const metrics of [
    undefined,
    { ...profile.metrics, clickCount: -1 },
    { ...profile.metrics, clickCount: Number.MAX_SAFE_INTEGER + 1 },
  ]) {
    assert.equal(parseHomeView({ ...view, sites: [{ ...card, metrics }] }), null);
  }
});

test('verified sites must be a nonnegative integer subset of visible sites', () => {
  for (const verifiedSiteCount of [undefined, -1, 1.2, 3])
    assert.equal(
      parseHomeView({ siteCount: 2, verifiedSiteCount, announcements: [], sites: [] }),
      null,
    );
});
