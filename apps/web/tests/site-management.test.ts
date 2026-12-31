import assert from 'node:assert/strict';
import test from 'node:test';

import {
  acceptsSiteManagementRoute,
  forwardSiteManagement,
} from '../src/api/site-management/proxy.server.ts';
import {
  parseChallenge,
  parseClaim,
  parseFriendLinks,
} from '../src/api/site-management/site-management.types.ts';
import { friendWorkspace } from '../src/application/site-management/friends.model.ts';

import { claimFixture as claim } from './site-claims.fixture.ts';

test('account forwarding permits only purpose-built methods and paths', () => {
  for (const management of [false, true]) {
    assert.equal(acceptsSiteManagementRoute('sites/abc123456/deletions', 'POST', management), true);
    assert.equal(
      acceptsSiteManagementRoute('sites/abc123456/restorations', 'POST', management),
      true,
    );
    assert.equal(acceptsSiteManagementRoute('sites/abc123456', 'PATCH', management), management);
    assert.equal(
      acceptsSiteManagementRoute('sites/abc123456/changes', 'GET', management),
      management,
    );
    assert.equal(
      acceptsSiteManagementRoute(
        'sites/abc123456/changes/11111111-1111-4111-8111-111111111111/revert',
        'POST',
        management,
      ),
      management,
    );
    assert.equal(acceptsSiteManagementRoute('sites/abc123456', 'DELETE', management), false);
  }
  assert.equal(acceptsSiteManagementRoute('sites/abc123456/updates', 'POST'), true);
  assert.equal(acceptsSiteManagementRoute('sites/abc123456/friend-links/def123456', 'PUT'), true);
  assert.equal(
    acceptsSiteManagementRoute('sites/abc123456/friend-links/by-host/blog.example.test', 'DELETE'),
    true,
  );
  assert.equal(
    acceptsSiteManagementRoute('sites/abc123456/friend-links/by-host/blog.example.test', 'PUT'),
    false,
  );
  assert.equal(
    acceptsSiteManagementRoute('sites/abc123456/friend-links/by-host/../users', 'DELETE'),
    false,
  );
  assert.equal(acceptsSiteManagementRoute('site-claims/claim-id/check', 'POST'), true);
  assert.equal(acceptsSiteManagementRoute('../management/users', 'GET'), false);
  assert.equal(acceptsSiteManagementRoute('site-claims/claim-id/review', 'POST'), false);
  assert.equal(acceptsSiteManagementRoute('site-claims/claim-id/review', 'POST', true), true);
  assert.equal(acceptsSiteManagementRoute('site-ownership/abc123456', 'PUT', true), false);
  assert.equal(acceptsSiteManagementRoute('sites/abc123456', 'DELETE'), false);
  assert.equal(acceptsSiteManagementRoute('site-ownership/abc123456', 'GET', true), true);
  assert.equal(acceptsSiteManagementRoute('site-claims/claim-id', 'GET'), true);
  assert.equal(acceptsSiteManagementRoute('site-claims/claim-id/regenerate', 'POST'), true);
  assert.equal(acceptsSiteManagementRoute('site-claim-attachments', 'POST'), true);
  assert.equal(
    acceptsSiteManagementRoute('site-claim-attachments/attachment-id/complete', 'POST'),
    true,
  );
  assert.equal(acceptsSiteManagementRoute('site-claim-attachments/attachment-id', 'DELETE'), true);
  assert.equal(acceptsSiteManagementRoute('site-claim-attachments/attachment-id', 'GET'), false);
  assert.equal(acceptsSiteManagementRoute('sites/abc123456/claim-context', 'GET'), true);
});
test('mutations reject cross-origin, malformed and oversized requests before forwarding', async () => {
  const request = (headers: HeadersInit, body = '{}') =>
    new Request('https://web.test/api/web/account/site-claims', { method: 'POST', headers, body });
  assert.equal(
    (
      await forwardSiteManagement(
        request({ 'Sec-Fetch-Site': 'cross-site', 'Content-Type': 'application/json' }),
        'site-claims',
      )
    ).status,
    403,
  );
  assert.equal(
    (
      await forwardSiteManagement(
        request({
          'Sec-Fetch-Site': 'same-origin',
          Origin: 'https://other.test',
          'Content-Type': 'application/json',
        }),
        'site-claims',
      )
    ).status,
    403,
  );
  assert.equal(
    (
      await forwardSiteManagement(
        request({ 'Sec-Fetch-Site': 'same-origin', 'Content-Type': 'text/plain' }),
        'site-claims',
      )
    ).status,
    415,
  );
  assert.equal(
    (
      await forwardSiteManagement(
        request({ 'Sec-Fetch-Site': 'same-origin', 'Content-Type': 'application/json' }, '{'),
        'site-claims',
      )
    ).status,
    400,
  );
  assert.equal(
    (
      await forwardSiteManagement(
        request(
          { 'Sec-Fetch-Site': 'same-origin', 'Content-Type': 'application/json' },
          JSON.stringify({ evidence: 'x'.repeat(65536) }),
        ),
        'site-claims',
      )
    ).status,
    413,
  );
});
test('authenticated forwarding keeps cookies, cancellation, no-store and strips redirect', async () => {
  Object.assign(process.env, {
    AUTH_API_BASE_URL: 'http://auth.internal:10006',
    API_AUTH_WEB_TOKEN: 'auth-test-service-token-0123456789abcdef',
    WEB_API_BASE_URL: 'http://api.internal:10106',
    API_WEB_TOKEN: 'test-web-service-token-0123456789abcdef',
  });
  const original = globalThis.fetch;
  let upstream: Request | undefined;
  globalThis.fetch = async (input, init) => {
    upstream = new Request(input, init);
    return new Response('{}', {
      headers: {
        'Content-Type': 'application/json',
        Location: 'https://other.test',
        'Set-Cookie': 'session=renewed; HttpOnly',
      },
    });
  };
  try {
    const response = await forwardSiteManagement(
      new Request('https://web.test/api/web/account/sites?page=2&extra=secret', {
        headers: { Cookie: 'session=current' },
      }),
      'sites',
    );
    assert.equal(upstream?.url, 'http://api.internal:10106/api/web/account/sites?page=2');
    assert.equal(upstream?.headers.get('Cookie'), 'session=current');
    assert.equal(
      upstream?.headers.get('X-HeyBlog-Web-Token'),
      'test-web-service-token-0123456789abcdef',
    );
    assert.equal(response.headers.get('Cache-Control'), 'private, no-store');
    assert.equal(response.headers.get('Location'), null);
    assert.equal(response.headers.getSetCookie().length, 1);
  } finally {
    globalThis.fetch = original;
  }
});
test('claim parser accepts all methods and rejects invalid discriminants', () => {
  for (const method of ['DNS_TXT', 'META', 'FILE', 'MANUAL'])
    assert.equal(parseClaim({ ...claim, method }).method, method);
  assert.throws(() => parseClaim({ ...claim, method: 'UNKNOWN' }));
  assert.throws(() => parseClaim({ ...claim, status: 'APPROVED' }));
  assert.throws(() => parseClaim({ ...claim, id: 42 }));
  assert.equal(
    parseChallenge({
      claim,
      token: 'one-time-token',
      instructions: {
        dns_name: '_heyblog.example.test',
        dns_value: 'token',
        meta: '',
        file_url: '',
        file_content: '',
      },
    }).token,
    'one-time-token',
  );
});
test('friend parser rejects malformed success payloads', () => {
  const pending = [
    {
      id: '1',
      audit_id: 'a',
      target_name: 'Name',
      target_url: 'https://example.test',
      status: 'DEFERRED',
    },
  ];
  for (const can_edit of [true, false]) {
    const links = { can_edit, items: [], pending };
    assert.deepEqual(parseFriendLinks(links), links);
  }
  assert.throws(() => parseFriendLinks({ items: [], pending }));
  assert.throws(() => parseFriendLinks({ can_edit: 'false', items: [], pending }));
  assert.throws(() =>
    parseFriendLinks({
      can_edit: true,
      items: [],
      pending: [{ ...pending[0], status: 'unknown' }],
    }),
  );
  assert.throws(() =>
    parseFriendLinks({
      can_edit: true,
      items: [{ target_short_id: 'id', is_reciprocal: 'true' }],
      pending: [],
    }),
  );
  assert.throws(() => parseFriendLinks({ can_edit: true, items: [], pending: [{ id: 'id' }] }));
});

test('pending owners can see existing links and withdraw pending or deferred recommendations only', () => {
  const links = parseFriendLinks({
    can_edit: false,
    items: ['ACTIVE', 'ARCHIVED'].map((link_status) => ({
      link_status,
      target_host: 'example.test',
      target_url: 'https://example.test',
      target_name: 'Example',
      target_short_id: 'example',
      is_reciprocal: false,
    })),
    pending: ['PENDING', 'DEFERRED', 'CANCELLED', 'APPLIED', 'REJECTED'].map((status) => ({
      id: status,
      status,
      audit_id: 'audit',
      target_name: 'Target',
      target_url: 'https://target.test',
    })),
  });
  const view = friendWorkspace(links, false);
  assert.equal(view.editable, false);
  assert.deepEqual(
    view.active.map((link) => link.link_status),
    ['ACTIVE'],
  );
  assert.deepEqual(
    view.withdrawable.map((request) => request.status),
    ['PENDING', 'DEFERRED'],
  );
  const unlocked = { ...links, can_edit: true };
  assert.equal(friendWorkspace(unlocked, true).editable, false);
  assert.equal(friendWorkspace(unlocked, false).editable, true);
});
