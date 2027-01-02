import assert from 'node:assert/strict';
import test from 'node:test';

import { parseRecentBlogs } from '../src/api/home/recent-blogs.server.ts';

const site = { shortId: '38FycC0ow', name: '吾柯的数字花园' };
const approvedAt = '2026-12-31T16:30:00Z';
const blog = { ...site, host: 'example.com', approvedAt };

test('recent blogs preserve approval order and enforce the ten-blog limit', () => {
  for (const count of [0, 1, 5, 9, 10]) {
    const recentBlogs = Array.from({ length: count }, (_, i) => ({ ...blog, name: String(i) }));
    assert.deepEqual(parseRecentBlogs({ recentBlogs }), recentBlogs);
  }
  assert.equal(parseRecentBlogs({ recentBlogs: Array(11).fill(blog) }), null);
});

test('reject incomplete or malformed recent blogs', () => {
  for (const invalid of [
    { shortId: '../' },
    { name: ' ' },
    { host: '' },
    { approvedAt: 'invalid' },
  ]) {
    assert.equal(parseRecentBlogs({ recentBlogs: [blog, { ...blog, ...invalid }] }), null);
  }
  assert.equal(parseRecentBlogs({}), null);
});
