import assert from 'node:assert/strict';
import test from 'node:test';

import type { SubmissionOptions } from '../src/api/site-submission/site-submission.types.ts';
import {
  buildSubmissionPayload,
  emptySubmission,
} from '../src/application/site-submission/site-submission.browser.ts';
import { applySnapshot } from '../src/application/site-submission/site-submission.snapshot.browser.ts';

const options: SubmissionOptions = {
  tags: [{ id: 'tag-primary', name: '中文博客' }],
  components: [
    {
      id: 'component-program',
      name: 'Astro',
      homepage_url: 'https://astro.build',
      repository_url: 'https://github.com/withastro/astro',
      is_open_source: true,
    },
  ],
  program_dependencies: [],
  private_program_id: 'private-program',
};

test('applies a complete aggregate snapshot to editable state', () => {
  const form = emptySubmission();
  applySnapshot(
    form,
    {
      short_id: 'A1b2C3d4E',
      revision: 4,
      name: 'Example',
      scheme: 'https',
      normalized_host: 'example.test',
      base_path: '/blog',
      summary: 'Summary',
      is_ai_operated: true,
      access_scope: 'CN_ONLY',
      visibility: 'VISIBLE',
      feeds: [{ name: 'Main', url: '/feed.xml', format: 'RSS', is_default: true }],
      resources: [{ kind: 'LINK_PAGE', url: '/friends' }],
      tags: [
        {
          id: 'tag-primary',
          name: '中文博客',
          suggested_name: '',

          description: '',
          role: 'PRIMARY',
        },
      ],
      components: [
        {
          id: 'component-program',
          name: 'Astro',
          suggested_name: '',
          role: 'SITE_PROGRAM',
          homepage_url: 'https://astro.build',
          repository_url: 'https://github.com/withastro/astro',
          is_open_source: true,
        },
      ],
      program_dependencies: [],
    },
    options,
  );
  assert.equal(form.siteShortId, 'A1b2C3d4E');
  assert.equal(form.isAiOperated, true);
  form.isAiOperated = false;
  assert.equal(buildSubmissionPayload(form).site.is_ai_operated, false);
  assert.equal(Object.hasOwn(form, 'accessScope'), false);
  assert.equal(Object.hasOwn(buildSubmissionPayload(form).site, 'access_scope'), false);
  assert.equal(form.url, 'https://example.test/blog');
  assert.equal(form.feeds[0]?.url, '/feed.xml');
  assert.equal(form.linkPage, '/friends');
  assert.equal(form.tags[0]?.name, '中文博客');
  assert.deepEqual(form.program, {
    kind: 'existing',
    id: 'component-program',
    name: 'Astro',
    dependencies: [],
  });
});

test('does not clear an existing AI flag when correcting a legacy snapshot', () => {
  const form = emptySubmission();
  form.isAiOperated = true;
  assert.equal(buildSubmissionPayload(form, 'CREATE').site.is_ai_operated, true);
  assert.equal(Object.hasOwn(buildSubmissionPayload(form, 'DELETE').site, 'is_ai_operated'), false);
  applySnapshot(
    form,
    {
      name: 'Legacy',
      scheme: 'https',
      normalized_host: 'legacy.test',
      base_path: '/',
      summary: '',
      access_scope: 'ALL',
      visibility: 'VISIBLE',
      feeds: [],
      resources: [],
      tags: [],
      components: [],
      program_dependencies: [],
    },
    options,
  );
  assert.equal(Object.hasOwn(buildSubmissionPayload(form).site, 'is_ai_operated'), false);
});

test('restores a custom program and its dependencies from an audit snapshot', () => {
  const form = emptySubmission();
  applySnapshot(
    form,
    {
      name: 'Example',
      scheme: 'https',
      normalized_host: 'example.test',
      base_path: '/',
      summary: '',
      access_scope: 'ALL',
      visibility: 'VISIBLE',
      feeds: [],
      resources: [],
      tags: [
        {
          id: 'tag-primary',
          name: '中文博客',
          suggested_name: '',

          description: '',
          role: 'PRIMARY',
        },
      ],
      components: [
        {
          id: '',
          name: '',
          suggested_name: 'Custom Engine',
          role: 'SITE_PROGRAM',
          homepage_url: 'https://engine.example',
          repository_url: 'https://code.example/engine',
          is_open_source: true,
        },
      ],
      program_dependencies: [
        {
          id: '',
          name: '',
          suggested_name: 'Custom Runtime',
          role: 'LANGUAGE',
          homepage_url: 'https://runtime.example',
          repository_url: 'https://code.example/runtime',
          is_open_source: true,
        },
      ],
    },
    options,
  );

  assert.deepEqual(form.program, {
    kind: 'custom',
    name: 'Custom Engine',
    isOpenSource: true,
    homepageURL: 'https://engine.example',
    repositoryURL: 'https://code.example/engine',
    dependencies: [
      {
        id: '',
        name: 'Custom Runtime',
        role: 'LANGUAGE',
        isOpenSource: true,
        homepageURL: 'https://runtime.example',
        repositoryURL: 'https://code.example/runtime',
      },
    ],
  });
});

test('restores editable taxonomy metadata while excluding warning tags', () => {
  const form = emptySubmission();

  applySnapshot(
    form,
    {
      name: 'Example',
      scheme: 'https',
      normalized_host: 'example.test',
      base_path: '/',
      summary: '',
      access_scope: 'ALL',
      visibility: 'VISIBLE',
      feeds: [],
      resources: [],
      tags: [
        {
          id: 'computer',
          name: '计算机',
          suggested_name: '',

          description: '',
          role: 'PRIMARY',
          level: 1,
          parent_id: null,
        },
        {
          id: 'warning',
          name: '待复核',
          suggested_name: '',

          description: '',
          role: 'WARNING',
          level: 3,
          parent_id: null,
        },
        {
          id: '',
          name: '',
          suggested_name: '编译器',

          description: '编译器相关内容',
          role: 'TERTIARY',
          level: 3,
          parent_id: null,
        },
        {
          id: '',
          name: '',
          suggested_name: '网络研究',

          description: '',
          role: 'TERTIARY',
          level: 3,
          parent_id: null,
        },
      ],
      components: [],
      program_dependencies: [],
    },
    options,
  );

  assert.deepEqual(
    form.tags.map((tag) => tag.role),
    ['PRIMARY', 'TERTIARY', 'TERTIARY'],
  );
  assert.notEqual(form.tags[1]?.id, form.tags[2]?.id);
  assert.ok(form.tags[1]?.id);
  assert.deepEqual(
    { ...form.tags[1], id: 'local-draft' },
    {
      id: 'local-draft',
      name: '编译器',
      role: 'TERTIARY',
      level: 3,
      parent_id: null,
      suggestedName: '编译器',

      description: '编译器相关内容',
    },
  );
});
