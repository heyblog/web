import assert from 'node:assert/strict';
import test from 'node:test';

import type {
  BlogSummary,
  MemberSummary,
} from '../src/application/static-content/static-content.models.ts';
import {
  getDocRoutePath,
  selectContributors,
  shouldSuppressLeadingContentTitle,
  sortBlogSummaries,
  sortMemberSummaries,
} from '../src/application/static-content/static-content.models.ts';

const blog = (input: Partial<BlogSummary> & Pick<BlogSummary, 'id'>): BlogSummary => {
  const { id, ...overrides } = input;

  return {
    id,
    title: id,
    description: '',
    createTime: new Date('2026-01-01T00:00:00Z'),
    category: '公告',
    editors: [],
    tags: [],
    top: false,
    ...overrides,
  };
};

const member = (input: Partial<MemberSummary> & Pick<MemberSummary, 'id'>): MemberSummary => {
  const { id, ...overrides } = input;

  return {
    id,
    displayName: id,
    homepageUrl: `https://example.test/${id}`,
    githubUrl: `https://github.com/${id}`,
    title: '贡献者',
    description: '',
    tags: [],
    status: 'ACTIVE',
    ...overrides,
  };
};

test('orders each pin group newest first even when only older posts have explicit sort values', () => {
  const newest = new Date('2026-12-31T00:00:00Z');
  const items = sortBlogSummaries([
    blog({ id: 'older', sort: 1 }),
    blog({ id: 'newer', createTime: newest }),
    blog({ id: 'pinned-old', top: true, sort: 1 }),
    blog({ id: 'pinned-new', top: true, createTime: new Date('2026-08-12T00:00:00Z') }),
  ]);

  assert.deepEqual(
    items.map((item) => item.id),
    ['pinned-new', 'pinned-old', 'newer', 'older'],
  );
});

test('breaks equal publication times by explicit sort then numeric id, missing sort last', () => {
  const items = sortBlogSummaries([
    blog({ id: '1' }),
    blog({ id: '10', sort: 2 }),
    blog({ id: '2', sort: 2 }),
    blog({ id: '3', sort: 1 }),
  ]);
  assert.deepEqual(
    items.map((item) => item.id),
    ['3', '2', '10', '1'],
  );
});

test('sorts current members before inactive and alumni entries', () => {
  const items = sortMemberSummaries([
    member({ id: 'alumni', status: 'ALUMNI' }),
    member({ id: 'inactive', status: 'INACTIVE' }),
    member({ id: 'second', sort: 2 }),
    member({ id: 'first', sort: 1 }),
  ]);

  assert.deepEqual(
    items.map((item) => item.id),
    ['first', 'second', 'inactive', 'alumni'],
  );
});

test('sorts members with same status and sort by missing joinTime first then earliest joinTime', () => {
  const items = sortMemberSummaries([
    member({ id: 'GeonasZ', joinTime: '2026-08-03' }),
    member({ id: 'stcheng', joinTime: '2026-06-28' }),
    member({ id: 'ligeaaa', joinTime: '2026-06-14' }),
    member({ id: 'MYXXTS' }),
  ]);

  assert.deepEqual(
    items.map((item) => item.id),
    ['MYXXTS', 'ligeaaa', 'stcheng', 'GeonasZ'],
  );
});

test('reserves logins for all members before historical and external contributors', () => {
  const members = [
    member({ id: 'Current', displayName: '昵称' }),
    member({ id: 'Away', status: 'INACTIVE' }),
    member({ id: 'Past', status: 'ALUMNI' }),
  ];
  const historical = ['current', 'AWAY', 'First', 'past', 'Second'].map((name) => ({
    name,
    github: `https://github.com/${name}`,
  }));
  const external = ['CURRENT', 'Away', 'Past', 'first', 'Other', 'other'].map((login) => ({
    login,
    htmlUrl: `https://github.com/${login}`,
    avatarUrl: '',
    contributions: 1,
    repositoryCount: 1,
  }));
  const result = selectContributors(members, historical, external);
  assert.deepEqual(
    result.historicalContributors.map(({ name }) => name),
    ['First', 'Second'],
  );
  assert.deepEqual(
    result.githubContributors.map(({ login }) => login),
    ['Other'],
  );
});

test('filters the frozen history even when GitHub is unavailable', () => {
  const historical = [{ name: 'Former', github: 'https://github.com/Former' }];
  const members = [member({ id: 'former', status: 'ALUMNI' })];
  assert.deepEqual(selectContributors(members, historical), {
    historicalContributors: [],
    githubContributors: [],
  });
  assert.deepEqual(selectContributors([], historical).historicalContributors, [
    { name: 'Former', github: 'https://github.com/Former' },
  ]);
});

test('maps the docs index to its canonical route', () => {
  assert.equal(getDocRoutePath('index'), '/docs');
  assert.equal(getDocRoutePath('guides/start'), '/docs/guides/start');
});

test('suppresses only a single leading H1 matching the frontmatter title', () => {
  assert.equal(
    shouldSuppressLeadingContentTitle('HeyBlog 文档', [
      { depth: 1, slug: 'heyblog-文档', text: 'HeyBlog 文档' },
      { depth: 2, slug: 'start', text: '开始' },
    ]),
    true,
  );
  assert.equal(
    shouldSuppressLeadingContentTitle('关于我们', [
      { depth: 2, slug: 'about', text: '关于 HeyBlog' },
    ]),
    false,
  );
  assert.throws(
    () =>
      shouldSuppressLeadingContentTitle('HeyBlog 文档', [
        { depth: 1, slug: 'different', text: '其他标题' },
      ]),
    /frontmatter title/u,
  );
});
