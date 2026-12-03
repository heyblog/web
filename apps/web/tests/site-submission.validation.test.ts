import assert from 'node:assert/strict';
import test from 'node:test';

import { emptySubmission } from '../src/application/site-submission/site-submission.browser.ts';
import { selectClassificationTag } from '../src/application/site-submission/site-submission.tags.browser.ts';
import { validateSubmissionStep } from '../src/application/site-submission/site-submission.validation.ts';

test('requires one linked first- and second-level classification', () => {
  const form = emptySubmission();
  form.program = { kind: 'other', id: 'other', name: '其他' };
  selectClassificationTag(form, { id: 'computer', name: '计算机', level: 1 });

  assert.equal(validateSubmissionStep('CREATE', form, 2).valid, false);

  selectClassificationTag(form, {
    id: 'development',
    name: '开发',
    level: 2,
    parent_id: 'different-parent',
  });
  assert.equal(validateSubmissionStep('CREATE', form, 2).valid, false);

  selectClassificationTag(form, {
    id: 'development',
    name: '开发',
    level: 2,
    parent_id: 'computer',
  });
  assert.equal(validateSubmissionStep('CREATE', form, 2).valid, true);
});

test('requires contact name and email to be supplied together', () => {
  const form = emptySubmission({ notifyByEmail: false });

  assert.equal(validateSubmissionStep('CREATE', form, 3).valid, true);

  form.contactName = '站长';
  assert.equal(validateSubmissionStep('CREATE', form, 3).valid, false);

  form.contactName = '';
  form.contactEmail = 'owner@example.test';
  assert.equal(validateSubmissionStep('CREATE', form, 3).valid, false);

  form.contactName = '站长';
  assert.equal(validateSubmissionStep('CREATE', form, 3).valid, true);
});

test('enables email notifications by default and requires paired contact details', () => {
  const form = emptySubmission();

  assert.equal(form.notifyByEmail, true);
  assert.equal(validateSubmissionStep('CREATE', form, 3).valid, false);
});

test('account notifications use the session email without editable contact fields', () => {
  const form = emptySubmission();
  assert.equal(
    validateSubmissionStep('CREATE', form, 3, { email: 'account@example.test' }).valid,
    true,
  );
  assert.deepEqual(validateSubmissionStep('CREATE', form, 3, { email: null }), {
    valid: false,
    message: '账号尚未绑定邮箱，暂时无法接收审核邮件。',
    field: 'notifyByEmail',
  });
  assert.equal(
    validateSubmissionStep('CREATE', emptySubmission({ notifyByEmail: false }), 3, { email: null })
      .valid,
    true,
  );
});

test('reports malformed feed addresses without throwing', () => {
  const form = emptySubmission();
  form.url = 'https://example.test';
  form.feeds.push({
    id: 'feed',
    name: '默认订阅',
    url: 'http://[invalid',
    format: 'RSS',
    isDefault: true,
  });

  assert.deepEqual(validateSubmissionStep('CREATE', form, 1), {
    valid: false,
    message: '请填写有效的 HTTP、HTTPS 或站内相对 Feed 地址。',
    field: 'feed-url-feed',
  });
});

test('rejects every auxiliary URL when it resolves to the homepage', () => {
  const cases = [
    {
      name: 'feed',
      update: (form: ReturnType<typeof emptySubmission>) => {
        form.feeds.push({
          id: 'feed',
          name: '默认订阅',
          url: 'https://example.test/blog#latest',
          format: 'RSS',
          isDefault: true,
        });
      },
      message: 'Feed 地址不能与主页地址相同。',
    },
    {
      name: 'sitemap',
      update: (form: ReturnType<typeof emptySubmission>) => {
        form.sitemap = '/blog';
      },
      message: 'Sitemap 地址不能与主页地址相同。',
      field: 'sitemap',
    },
    {
      name: 'link page',
      update: (form: ReturnType<typeof emptySubmission>) => {
        form.linkPage = 'http://example.test/blog';
      },
      message: '友链页地址不能与主页地址相同。',
    },
  ] as const;

  for (const testCase of cases) {
    const form = emptySubmission();
    form.url = 'https://example.test/blog';
    testCase.update(form);

    assert.deepEqual(
      validateSubmissionStep('CREATE', form, 1),
      {
        valid: false,
        message: testCase.message,
        field:
          testCase.name === 'feed'
            ? 'feed-url-feed'
            : testCase.name === 'sitemap'
              ? 'sitemap'
              : 'linkPage',
      },
      testCase.name,
    );
  }
});

test('rejects sitemap and link-page URLs that normalize to the same resource', () => {
  const form = emptySubmission();
  form.url = 'https://example.test/blog';
  form.sitemap = '/sitemap.xml';
  form.linkPage = 'https://example.test/sitemap.xml#navigation';

  assert.deepEqual(validateSubmissionStep('CREATE', form, 1), {
    valid: false,
    message: 'Sitemap 和友链页不能使用同一地址。',
    field: 'sitemap',
  });
});

test('rejects duplicate external resources whose hosts differ only by a trailing dot', () => {
  const form = emptySubmission();
  form.url = 'https://example.test/blog';
  form.sitemap = 'https://resources.example.test./sitemap.xml';
  form.linkPage = 'https://resources.example.test/sitemap.xml';

  assert.deepEqual(validateSubmissionStep('CREATE', form, 1), {
    valid: false,
    message: 'Sitemap 和友链页不能使用同一地址。',
    field: 'sitemap',
  });
});

test('rejects an auxiliary URL when the homepage host differs only by a trailing dot', () => {
  const form = emptySubmission();
  form.url = 'https://example.test./blog';
  form.sitemap = 'https://example.test/blog';

  assert.deepEqual(validateSubmissionStep('CREATE', form, 1), {
    valid: false,
    message: 'Sitemap 地址不能与主页地址相同。',
    field: 'sitemap',
  });
});

test('allows omitted or distinct auxiliary URLs', () => {
  const form = emptySubmission();
  form.url = 'https://example.test/blog';

  assert.equal(validateSubmissionStep('CREATE', form, 1).valid, true);

  form.sitemap = 'sitemap.xml';
  form.linkPage = '/friends';
  form.feeds.push({
    id: 'feed',
    name: '默认订阅',
    url: 'feed.xml?format=rss',
    format: 'RSS',
    isDefault: true,
  });
  assert.equal(validateSubmissionStep('CREATE', form, 1).valid, true);
});

test('reports the site-name field when multibyte text exceeds the API byte limit', () => {
  // Given: a site name that is fewer than 160 characters but more than 160 UTF-8 bytes.
  const form = emptySubmission();
  form.url = 'https://example.test';
  form.name = '站'.repeat(54);
  // When: the details step is validated.
  const result = validateSubmissionStep('CREATE', form, 0);
  // Then: the invalid field can be focused before any submission.
  assert.equal(result.valid, false);
  assert.equal(result.field, 'name');
});

test('identifies a dynamic Feed name by its stable draft identifier', () => {
  // Given: an overlong multibyte name on an otherwise valid Feed.
  const form = emptySubmission();
  form.url = 'https://example.test';
  form.feeds = [
    { id: 'stable-feed', name: '订'.repeat(34), url: '/feed.xml', format: 'RSS', isDefault: true },
  ];
  // When: the resources step is validated.
  const result = validateSubmissionStep('CREATE', form, 1);
  // Then: feedback targets this Feed rather than an array index.
  assert.equal(result.valid, false);
  assert.equal(result.field, 'feed-name-stable-feed');
});
