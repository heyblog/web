import assert from 'node:assert/strict';
import test from 'node:test';

import { baselines, initial, select, validate, verifyGate } from './decide.mjs';
import { checkPlatform } from './edge.mjs';

const sha = 'a'.repeat(40);
const env = {
  GITHUB_EVENT_NAME: 'workflow_run',
  GITHUB_REF: 'refs/heads/main',
  GITHUB_REPOSITORY: 'owner/repo',
  CI_RUN_ID: '11',
  CI_ATTEMPT: '2',
  CI_SHA: sha,
};
const success = { status: 'completed', conclusion: 'success' };
const repo = { full_name: env.GITHUB_REPOSITORY };
const run = {
  ...success,
  id: 11,
  head_branch: 'main',
  repository: repo,
  head_repository: repo,
  head_sha: sha,
  run_attempt: 2,
  path: '.github/workflows/ci.yaml',
  event: 'push',
};

test('bind the successful main push, workflow, repository, SHA and exact gate attempt', () => {
  validate(run, env);
  for (const change of [
    { id: 12 },
    { event: 'pull_request' },
    { event: 'workflow_dispatch' },
    { status: 'in_progress' },
    { path: 'other.yaml' },
    { head_branch: 'other' },
    { head_sha: initial },
    { run_attempt: 1 },
    { conclusion: 'cancelled' },
    { conclusion: 'failure' },
    { repository: {} },
    { head_repository: {} },
  ])
    assert.throws(() => validate({ ...run, ...change }, env));
  const gate = { ...success, run_id: 11, run_attempt: 2, head_sha: sha, name: 'CI gate' };
  verifyGate(run, [gate]);
  for (const jobs of [
    [],
    [gate, gate],
    [{ ...gate, head_sha: initial }],
    [{ ...gate, run_attempt: 1 }],
    [{ ...gate, conclusion: 'skipped' }],
  ])
    assert.throws(() => verifyGate(run, jobs));
  validate(
    { ...run, event: 'workflow_dispatch' },
    { ...env, GITHUB_EVENT_NAME: 'workflow_dispatch' },
  );
});

test('each target retains its last successful publication across failures, cancellations, dry runs and stale skips', () => {
  const history = [1, 2, 3].map((id) => ({
    id,
    head_branch: 'main',
    path: '.github/workflows/release.yaml',
    event: 'workflow_run',
    updated_at: String(id),
  }));
  const job = (target, n, step = 'success') => ({
    ...success,
    name: target + ' / Release ' + target + ' ' + String(n).repeat(40),
    completed_at: String(n),
    steps: [
      {
        ...success,
        name: target === 'container' ? 'Publish latest images' : 'Smoke test deployed executor',
        conclusion: step,
      },
    ],
  });
  const jobs = {
    1: [job('cf', 1), job('container', 1)],
    2: [job('cf', 2), job('eo', 2, 'failure'), job('container', 2, 'skipped')],
    3: [
      { ...job('cf', 3), conclusion: 'cancelled' },
      job('eo', 3, 'skipped'),
      { ...job('container', 3), conclusion: 'failure' },
    ],
  };
  const bases = baselines(history, (id) => jobs[id]);
  assert.deepEqual(bases, { container: '1'.repeat(40), cf: '2'.repeat(40), eo: initial });
  assert.deepEqual(
    baselines([], () => []),
    { container: initial, cf: initial, eo: initial },
  );
  const decisions = select(sha, 'auto', bases, sha, (from, to) => {
    assert.equal(to, sha);
    return {
      container: new Set(['site content']),
      edge: new Set(from === bases.cf ? [] : ['missed change']),
    };
  });
  assert.ok(decisions.container.run && !decisions.cf.run && decisions.eo.run);
});

test('manual retries select one provider without consulting history', () => {
  for (const name of ['cf', 'eo', 'container']) {
    const results = select(sha, name, {});
    assert.deepEqual(
      Object.keys(results).filter((key) => results[key].run),
      [name],
    );
  }
});

test('block missing credentials, empty Makers project IDs and pre-Makers code before provider calls', () => {
  const settings = {
    EDGE_JWKS_URL: 'url',
    MAKERS_API_TOKEN: 'token',
    MAKERS_PROJECT_NAME: 'name',
    MAKERS_PROJECT_ID: 'id',
  };
  const manifest = { devDependencies: { '@edgeone/makers-sdk': '1' } };
  checkPlatform('eo', settings, manifest, true);
  for (const key of Object.keys(settings))
    assert.throws(
      () => checkPlatform('eo', { ...settings, [key]: ' ' }, manifest, true),
      new RegExp(key, 'u'),
    );
  assert.throws(() => checkPlatform('eo', settings, {}, true), /Makers/u);
  assert.throws(() => checkPlatform('cf', settings, {}, false), /smoke/u);
  assert.throws(() => checkPlatform('cf', settings, {}, true), /CLOUDFLARE_ACCOUNT_ID/u);
  assert.throws(() => checkPlatform('other', settings, manifest, true), /Choose/u);
});

test('stale sources cannot deploy either executor even on manual publish', () => {
  const decisions = select(sha, 'all', {}, initial);
  assert.ok(decisions.container.run);
  assert.equal(decisions.cf.run, false);
  assert.equal(decisions.eo.run, false);
});
