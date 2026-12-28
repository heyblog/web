import { execFileSync } from 'node:child_process';
import { appendFileSync } from 'node:fs';

import { compare } from './impact.mjs';

// Last pre-migration main push, verified by CI run 52314625226.
export const initial = 'ef4559b82500ecba220cf5fee7a6fe020cd886af';
const targets = ['container', 'cf', 'eo'];
const successful = (item) => item.status === 'completed' && item.conclusion === 'success';

function api(path) {
  try {
    return JSON.parse(
      execFileSync('gh', ['api', 'repos/' + process.env.GITHUB_REPOSITORY + '/' + path], {
        encoding: 'utf8',
        maxBuffer: 16 * 1024 * 1024,
        stdio: ['ignore', 'pipe', 'pipe'],
      }),
    );
  } catch {
    throw new Error(
      'Cannot read GitHub release history. Check Actions, contents and pull request read permissions.',
    );
  }
}

function list(path, field) {
  const rows = [];
  for (let page = 1; ; page++) {
    const data = api(path + (path.includes('?') ? '&' : '?') + 'per_page=100&page=' + page);
    const items = field ? data[field] : data;
    rows.push(...items);
    if (items.length < 100) return rows;
  }
}

export function validate(run, env) {
  const automatic = env.GITHUB_EVENT_NAME === 'workflow_run';
  if (
    env.GITHUB_REF !== 'refs/heads/main' ||
    run.path !== '.github/workflows/ci.yaml' ||
    String(run.id) !== env.CI_RUN_ID ||
    run.repository?.full_name !== env.GITHUB_REPOSITORY ||
    run.head_repository?.full_name !== env.GITHUB_REPOSITORY ||
    run.head_branch !== 'main' ||
    !successful(run) ||
    !Number.isSafeInteger(run.run_attempt) ||
    run.run_attempt < 1 ||
    !/^[a-f0-9]{40}$/u.test(run.head_sha) ||
    (automatic
      ? run.event !== 'push' ||
        run.head_sha !== env.CI_SHA ||
        String(run.run_attempt) !== env.CI_ATTEMPT
      : env.GITHUB_EVENT_NAME !== 'workflow_dispatch' ||
        !['push', 'workflow_dispatch'].includes(run.event))
  ) {
    throw new Error(
      'Select a successful main CI run from this repository and its current attempt.',
    );
  }
}

export function verifyGate(run, jobs) {
  const gates = jobs.filter((job) => job.name === 'CI gate');
  const [gate] = gates;
  if (
    gates.length !== 1 ||
    !successful(gate) ||
    gate.head_sha !== run.head_sha ||
    gate.run_id !== run.id ||
    gate.run_attempt !== run.run_attempt
  ) {
    throw new Error(
      'The selected CI attempt must have one successful CI gate for the same commit.',
    );
  }
}

// A reusable job carries the verified source SHA. A workflow_run's own head_sha
// may already point at a different commit. Only the final production step counts.
export function baselines(runs, jobsForRun) {
  const last = {};
  for (const run of runs.toSorted((a, b) => b.updated_at.localeCompare(a.updated_at))) {
    if (targets.every((target) => last[target]?.time >= run.updated_at)) break;
    if (
      run.head_branch !== 'main' ||
      run.path !== '.github/workflows/release.yaml' ||
      !['workflow_run', 'workflow_dispatch'].includes(run.event)
    )
      continue;
    for (const job of jobsForRun(run.id)) {
      const match = /(?:^| \/ )Release (container|cf|eo) ([a-f0-9]{40})$/u.exec(job.name);
      if (!match || !successful(job) || !job.completed_at) continue;
      const [, target, sha] = match;
      const step =
        target === 'container' ? 'Publish latest images' : 'Smoke test deployed executor';
      if (!job.steps?.some((item) => item.name === step && successful(item))) continue;
      if (!last[target] || last[target].time < job.completed_at)
        last[target] = { sha, time: job.completed_at };
    }
  }
  return Object.fromEntries(targets.map((target) => [target, last[target]?.sha ?? initial]));
}

export function select(sha, requested, bases, main = sha, diff = compare) {
  const cache = new Map();
  const decisions = {};
  for (const target of targets) {
    // Stale builds may still publish immutable image tags. Recheck main in
    // each publishing job after the build, immediately before mutable writes.
    if (target !== 'container' && main !== sha) {
      decisions[target] = { run: false, reason: 'main has moved' };
      continue;
    }
    if (requested !== 'auto') {
      const run =
        requested === 'all' ||
        requested === target ||
        (requested === 'edge' && target !== 'container');
      decisions[target] = { run, reason: run ? 'manually selected' : 'outside manual selection' };
      continue;
    }
    const base = bases[target];
    if (!cache.has(base)) cache.set(base, diff(base, sha));
    const changes = cache.get(base)[target === 'container' ? 'container' : 'edge'];
    decisions[target] = {
      run: changes.size > 0,
      reason: [...changes].join(', ') || 'no production changes',
    };
  }
  return decisions;
}

function main(env) {
  if (!/^[1-9]\d*$/u.test(env.CI_RUN_ID)) throw new Error('Enter a numeric CI run ID.');
  const path = 'actions/runs/' + env.CI_RUN_ID;
  const run = api(path);
  validate(run, env);
  verifyGate(run, list(path + '/attempts/' + run.run_attempt + '/jobs', 'jobs'));
  const sha = run.head_sha;
  const automatic = env.GITHUB_EVENT_NAME === 'workflow_run';
  const publish = automatic || env.REQUEST_PUBLISH === 'true';
  const requested = automatic ? 'auto' : env.TARGET;
  if (![...targets, 'all', 'edge', 'auto'].includes(requested))
    throw new Error('Choose a valid release target.');
  const bases =
    requested === 'auto'
      ? baselines(list('actions/workflows/release.yaml/runs', 'workflow_runs'), (id) =>
          list('actions/runs/' + id + '/jobs?filter=all', 'jobs'),
        )
      : {};
  const head = publish ? api('git/ref/heads/main').object.sha : sha;
  if (!/^[a-f0-9]{40}$/u.test(head)) throw new Error('Cannot confirm the current main commit.');
  const decisions = select(sha, requested, bases, head);
  const summary = [
    '### ' + (publish ? 'Release' : 'Verification only') + ' · `' + sha + '`',
    '',
    'CI run ' +
      run.id +
      ', attempt ' +
      run.run_attempt +
      ' · ' +
      (automatic ? 'main push' : 'manual request'),
    '',
    '| Target | Baseline | Decision | Reason |',
    '| --- | --- | --- | --- |',
  ];
  const outputs = { sha, publish };
  for (const [target, { run: selected, reason }] of Object.entries(decisions)) {
    outputs[target] = selected;
    summary.push(
      '| ' +
        [
          target,
          bases[target] ?? '—',
          selected ? (publish ? (head === sha ? 'Publish' : 'SHA tags only') : 'Verify') : 'Skip',
          reason,
        ].join(' | ') +
        ' |',
    );
  }
  appendFileSync(env.GITHUB_STEP_SUMMARY, summary.join('\n') + '\n');
  if (outputs.container) {
    const pr = list('commits/' + sha + '/pulls')
      .filter(
        (pr) =>
          pr.merged_at &&
          pr.base.ref === 'main' &&
          pr.base.repo.full_name === env.GITHUB_REPOSITORY,
      )
      .sort((a, b) => b.merged_at.localeCompare(a.merged_at))[0];
    if (pr && !Number.isSafeInteger(pr.number))
      throw new Error('Invalid associated pull request number.');
    outputs['pull-request'] = pr?.number ?? '';
  }
  for (const [name, value] of Object.entries(outputs))
    appendFileSync(env.GITHUB_OUTPUT, name + '=' + value + '\n');
}

if (import.meta.main) {
  try {
    main(process.env);
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}
