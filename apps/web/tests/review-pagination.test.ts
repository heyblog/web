import assert from 'node:assert/strict';
import test from 'node:test';

import { claimListQuery } from '../src/application/site-management/claims-query.ts';
import {
  auditLabel,
  auditSourceSiteLabel,
  auditSubmitterLabel,
} from '../src/application/site-management/messages.ts';
import { listPageNumber } from '../src/application/site-management/pagination.ts';
import {
  reviewListPath,
  reviewListQuery,
} from '../src/application/site-submission/review-list-query.ts';

test('review pagination preserves explicit empty filters across forward and back navigation', () => {
  for (const status of ['', 'PENDING', 'APPROVED', 'REJECTED']) {
    for (const intent of ['', 'CREATE', 'UPDATE', 'DELETE', 'RESTORE', 'RELIST', 'RECLASSIFY']) {
      const filters = { status, intent };
      for (const page of [2, 3, 1]) {
        const destination = new URL(reviewListPath(filters, page), 'https://web.example.test');
        assert.equal(destination.pathname, '/management/site-submissions');
        assert.equal(destination.searchParams.get('status'), status);
        assert.equal(destination.searchParams.get('intent'), intent);
        const resolved = reviewListQuery(destination.searchParams);
        assert.equal(resolved.status, status);
        assert.equal(resolved.intent, intent);
        assert.equal(resolved.page, page);
        assert.equal(resolved.query.get('status'), status || null);
        assert.equal(resolved.query.get('intent'), intent || null);
      }
    }
  }
});

test('legacy review bookmarks select edits without including relists', () => {
  const resolved = reviewListQuery(new URLSearchParams('action=UPDATE'));
  assert.equal(resolved.intent, 'UPDATE');
  assert.equal(resolved.query.get('intent'), 'UPDATE');
  assert.equal(resolved.query.has('action'), false);
});

test('review entry defaults to pending only when status is absent', () => {
  assert.equal(reviewListQuery(new URLSearchParams()).status, 'PENDING');
  assert.equal(reviewListQuery(new URLSearchParams('status=')).status, '');
});

test('list pages use the API page range', () => {
  for (const [value, expected] of [
    ['', 1],
    ['invalid', 1],
    ['-3', 1],
    ['1001', 1001],
    ['1000000', 1_000_000],
    ['1000001', 1_000_000],
  ] as const) {
    assert.equal(listPageNumber(new URLSearchParams({ page: value })), expected);
  }
});

test('claim pagination reaches page 1001 for account and management lists', () => {
  for (const management of [false, true]) {
    const result = claimListQuery(new URLSearchParams('page=1001&status=&method='), {
      management,
    });
    assert.equal(result.page, 1001);
    assert.equal(result.query.get('page'), '1001');
  }
});

test('intent filters keep closed relists and ordinary edits separate across pages', () => {
  for (const intent of ['RELIST', 'RECLASSIFY', 'UPDATE']) {
    const initial = reviewListQuery(
      new URLSearchParams({ status: 'CLOSED', intent, action: 'UPDATE' }),
    );
    const path = new URL(reviewListPath(initial, 2), 'https://web.example.test');
    const next = reviewListQuery(path.searchParams);
    assert.equal(next.page, 2);
    assert.equal(next.query.get('status'), 'CLOSED');
    assert.equal(next.query.get('intent'), intent);
    assert.equal(next.query.has('action'), false);
  }
});

test('audit labels reflect the same relist on public and review receipts', () => {
  assert.equal(auditLabel({ action: 'CREATE', intent: 'RELIST' }), '重新收录');
  assert.equal(auditLabel({ action: 'UPDATE', intent: 'RELIST' }), '重新收录');
  assert.equal(auditLabel({ action: 'UPDATE', intent: 'RECLASSIFY' }), '收录为博客');
  assert.equal(auditLabel({ action: 'UPDATE' }), '资料修改');
  assert.equal(auditLabel({ action: 'DELETE' }), '下架站点');
});

test('review shows related names and handles missing references without using IDs as labels', () => {
  const user = { username: 'owner', display_name: '站长' };
  assert.equal(auditSubmitterLabel({ submitter: user, submitter_name: '旧昵称' }), '站长 (@owner)');
  assert.equal(auditSubmitterLabel({ submitter_user_id: 'user-id' }), '账号不可用');
  assert.equal(auditSubmitterLabel({ source_channel: 'ACCOUNT_SUBMISSION' }), '账号已注销');
  assert.equal(auditSubmitterLabel({ source_channel: 'ANONYMOUS' }), '匿名');
  assert.equal(auditSubmitterLabel({ source_channel: 'FRIEND_ANNOTATION' }), '标注管理员');
  const site = { host: 'example.test', name: '测试站' };
  assert.equal(auditSourceSiteLabel({ source_site: site }), '测试站 · example.test');
  assert.equal(auditSourceSiteLabel({ source_site: { host: site.host } }), site.host);
  assert.equal(auditSourceSiteLabel({ source_site_id: 'site-id' }), '站点不可用');
  assert.equal(auditSourceSiteLabel({}), '无');
});
