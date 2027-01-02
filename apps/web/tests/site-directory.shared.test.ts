import assert from 'node:assert/strict';
import test from 'node:test';

import { buildSiteDirectorySearchParams } from '../src/api/sites/site-directory.params.ts';
import { loadSiteDirectoryOptions } from '../src/api/sites/site-directory.server.ts';
import {
  clearDirectoryFilters,
  parseSiteDirectorySearchParams,
  toggleDirectoryFilter,
} from '../src/application/site-directory/site-directory.shared.ts';

test('requests newest joins first by default', () => {
  const query = parseSiteDirectorySearchParams(new URLSearchParams());

  assert.equal(query.sort, 'joined');
  assert.equal(query.order, 'desc');
  assert.equal(
    buildSiteDirectorySearchParams(query).toString(),
    'page=1&q=&feed=any&status=normal&sort=joined&order=desc',
  );
});

test('preserves filters and pagination but drops random ordering from old links', () => {
  const query = parseSiteDirectorySearchParams(
    new URLSearchParams(
      'page=3&q=astro&level1=technology&level2=design&tertiary=go&tertiary=astro&warning=slow-access&technology=astro&access=ALL&feed=with&status=abnormal&sort=random&order=desc&seed=site-directory%3Ashared',
    ),
  );

  assert.equal(
    buildSiteDirectorySearchParams(query).toString(),
    'page=3&q=astro&feed=with&status=abnormal&sort=joined&order=desc&level1=technology&level2=design&tertiary=go&tertiary=astro&warning=slow-access&technology=astro&access=ALL',
  );
});

test('round trips either time sort in both directions', () => {
  for (const sort of ['joined', 'updated']) {
    for (const order of ['asc', 'desc']) {
      const query = parseSiteDirectorySearchParams(new URLSearchParams({ sort, order }));
      const parameters = buildSiteDirectorySearchParams(query);
      assert.equal(parameters.get('sort'), sort);
      assert.equal(parameters.get('order'), order);
    }
  }
});

test('uses safe defaults for unsupported directory query values', () => {
  const query = parseSiteDirectorySearchParams(
    new URLSearchParams(
      'page=0&feed=invalid&status=removed&sort=visits&order=sideways&access=LOCAL',
    ),
  );

  assert.equal(query.page, 1);
  assert.equal(query.feed, 'any');
  assert.equal(query.status, 'normal');
  assert.equal(query.sort, 'joined');
  assert.equal(query.order, 'desc');
  assert.deepEqual(query.access, []);
});

test('directory option outages and malformed classifications are not an empty filter list', async () => {
  const empty = { classifications: [], tertiaryTags: [], technologies: [], warnings: [] };
  const load = (response: Response) =>
    loadSiteDirectoryOptions(undefined, {
      loadConfig: () => ({ apiBaseUrl: 'http://api.test', apiWebToken: 'test-token' }),
      fetch: async () => response,
    });
  assert.deepEqual(await load(Response.json(empty)), { kind: 'success', data: empty });
  for (const response of [
    new Response('unavailable', { status: 503 }),
    Response.json(null),
    Response.json({ ...empty, classifications: [{ children: null }] }),
  ]) {
    assert.deepEqual(await load(response), { kind: 'unavailable' });
  }
});

test('directory filter drafts preserve navigation and the original selection', () => {
  const query = parseSiteDirectorySearchParams(
    new URLSearchParams('q=blog&tertiary=Astro&feed=with&sort=updated'),
  );
  const changed = toggleDirectoryFilter(
    toggleDirectoryFilter(query, 'access', 'NONE', true),
    'tertiary',
    'astro',
    false,
  );
  assert.deepEqual(changed.access, ['NONE']);
  assert.deepEqual(changed.tertiary, []);
  assert.deepEqual(query.tertiary, ['Astro']);
  assert.deepEqual(query.access, []);
  assert.deepEqual(
    clearDirectoryFilters(changed),
    parseSiteDirectorySearchParams(new URLSearchParams('q=blog&sort=updated')),
  );
});
