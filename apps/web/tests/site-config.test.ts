import assert from 'node:assert/strict';
import { access, readFile } from 'node:fs/promises';
import test from 'node:test';

import { aboutConfig } from '../src/about.config.ts';
import { siteConfig } from '../src/site.config.ts';

test('uses the theme desktop breakpoint for workspace navigation', async () => {
  const source = await readFile(
    new URL('../src/layouts/WorkspaceLayout.astro', import.meta.url),
    'utf8',
  );

  const theme = await readFile(new URL('../src/styles/theme.css', import.meta.url), 'utf8');
  const desktop = theme.match(/--breakpoint-lg:\s*([\d.]+rem)/u)?.[1];
  assert.ok(desktop);
  assert.equal(source.match(/\(\s*(?:min-width\s*:|width\s*>=)\s*([\d.]+rem)\s*\)/u)?.[1], desktop);
});

test('keeps secondary destinations out of the primary navigation', () => {
  const destinations = new Set(siteConfig.navigation.primary.map(({ href }) => href));
  for (const href of ['/site', '/graph', '/blog']) {
    assert.ok(destinations.has(href), href);
  }
  for (const href of ['/docs', '/', '/announcements', '/members']) {
    assert.ok(!destinations.has(href), href);
  }
});

test('links the project introduction from public navigation and footer', () => {
  const about = siteConfig.navigation.primary.find((item) => item.href === '/about');
  assert.equal(about?.match, 'exact');
  assert.ok(siteConfig.footer.statementLinks.some((item) => item.href === '/about'));
});

test('separates direct blog submission from collection actions', () => {
  const { primary, menu } = siteConfig.navigation.submission;
  assert.equal(primary.href, '/site/submissions/new');
  assert.equal(primary.match, 'exact');
  assert.deepEqual(menu.map(({ href }) => href).sort(), [
    '/site/submissions/delete',
    '/site/submissions/query',
    '/site/submissions/restore',
    '/site/submissions/update',
  ]);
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
  const random = siteConfig.navigation.primary.find(
    (item) => item.href === '/site/go?preview=true',
  );
  assert.equal(random?.prefetch, false);
});

test('about uses public navigation destinations and available link icons', async () => {
  assert.equal(aboutConfig.submit.href, siteConfig.navigation.submission.primary.href);
  assert.ok(siteConfig.navigation.primary.some(({ href }) => href === aboutConfig.browse.href));
  for (const { icon } of [...siteConfig.footer.friendLinks, ...aboutConfig.socialLinks]) {
    if ('src' in icon) await access(new URL(`../public${icon.src}`, import.meta.url));
  }
});
