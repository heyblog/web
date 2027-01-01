import assert from 'node:assert/strict';
import { access, readFile } from 'node:fs/promises';
import test from 'node:test';

import { aboutConfig } from '../src/about.config.ts';
import { siteConfig } from '../src/site.config.ts';

test('aligns the management sidebar CSS with its 80rem desktop controller', async () => {
  const source = await readFile(
    new URL('../src/layouts/WorkspaceLayout.astro', import.meta.url),
    'utf8',
  );

  assert.doesNotMatch(source, /\bxl:/u);
  assert.match(source, /lg:grid-cols-\[17rem_minmax\(0,1fr\)\]/u);
});

test('keeps documents available without exposing them in the public navigation', () => {
  assert.deepEqual(
    siteConfig.navigation.primary.map((item) => item.label),
    ['博客列表', '友链图谱', '随机前往', '项目动态', '关于', '公告', '成员'],
  );
  assert.equal(
    siteConfig.navigation.primary.some((item) => item.href === '/docs' || item.href === '/'),
    false,
  );
});

test('links the project introduction from public navigation and footer', () => {
  const about = siteConfig.navigation.primary.find((item) => item.label === '关于');
  assert.equal(about?.href, '/about');
  assert.equal(about?.match, 'exact');
  assert.ok(siteConfig.footer.statementLinks.some((item) => item.href === '/about'));
});

test('separates direct blog submission from collection actions', () => {
  assert.deepEqual(siteConfig.navigation.submission.primary, {
    label: '提交博客',
    href: '/site/submissions/new',
    match: 'exact',
    sort: 10,
  });
  assert.deepEqual(
    siteConfig.navigation.submission.menu.map(({ label, href }) => ({ label, href })),
    [
      { label: '更新收录信息', href: '/site/submissions/update' },
      { label: '下架站点', href: '/site/submissions/delete' },
      { label: '恢复上架', href: '/site/submissions/restore' },
      { label: '查询提交进度', href: '/site/submissions/query' },
    ],
  );
  assert.equal('hub' in siteConfig.navigation.submission, false);
});

test('permanently redirects the retired submission hub', async () => {
  const source = await readFile(
    new URL('../src/pages/site/submissions/index.astro', import.meta.url),
    'utf8',
  );

  assert.match(source, /return Astro\.redirect\('\/site\/submissions\/new', 308\);/u);
});

test('bundles the QR dependency for dist-only production deployment', async () => {
  const source = await readFile(new URL('../astro.config.ts', import.meta.url), 'utf8');

  assert.match(source, /noExternal:\s*\[[^\]]*'qrcode'[^\]]*\]/u);
});

test('random navigation opens editor mode without prefetching', () => {
  const random = siteConfig.navigation.primary.find((item) => item.label === '随机前往');
  assert.equal(random?.href, '/site/go?preview=true');
  assert.equal(random?.prefetch, false);
});

test('about uses public navigation destinations and available link icons', async () => {
  assert.equal(aboutConfig.submit.href, siteConfig.navigation.submission.primary.href);
  assert.ok(siteConfig.navigation.primary.some(({ href }) => href === aboutConfig.browse.href));
  for (const { icon } of [...siteConfig.footer.friendLinks, ...aboutConfig.socialLinks]) {
    if ('src' in icon) await access(new URL(`../public${icon.src}`, import.meta.url));
  }
});
