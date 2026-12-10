import assert from 'node:assert/strict';
import test from 'node:test';

import {
  classifyChanges,
  collectPlan,
  collectStatus,
  parseArguments,
  parseConfig,
  parseRemoteProbe,
  renderReport,
  selectWorkflowRuns,
} from './production-deploy.mjs';

const current = 'e327beb964fdf1a0061defe3198cbcd2c6b23c7d';
const target = '5adb4263d8b724fd0f5ed3ba1fd29a475109fcec';

const config = parseConfig(
  JSON.stringify({
    repository: 'heyblog/web',
    registry: 'registry.example.com',
    namespace: 'heyblog',
    ssh: { target: 'operator@production.example.com', port: 19191, identityFile: '~/.ssh/test' },
    production: {
      composeProject: 'heyblog-production',
      composeFile: '/srv/heyblog/web/docker/docker-compose.yaml',
      envFile: '/srv/heyblog/web/docker/.env.prod',
      database: 'heyblog',
      publicWebUrl: 'https://www.example.com/',
    },
  }),
);

const remoteProbe = [
  `meta\timage_tag\t${current}`,
  'meta\tcompose_config\tok',
  'meta\tcompose_version\t5.8.0',
  'meta\tpostgres\tready',
  'meta\tmigration\t26',
  `worker|${current}|2026-12-09 18:00:00+00|1|2|0|0`,
  `container|api|api-1|registry.example.com/heyblog/api:${current}|running|healthy|0|sha256:${'a'.repeat(64)}`,
  'container|redis|redis-1|redis:8|running|healthy|0|sha256:' + 'b'.repeat(64),
  `container|web|web-1|registry.example.com/heyblog/web:${current}|running|healthy|0|sha256:${'c'.repeat(64)}`,
  `container|worker|worker-1|registry.example.com/heyblog/worker:${current}|running|healthy|0|sha256:${'d'.repeat(64)}`,
  'candidate\tapi\tpresent',
  'candidate\tweb\tpresent',
  'candidate\tworker\tpresent',
  '',
].join('\n');

function success(stdout = '') {
  return { code: 0, signal: null, stderr: '', stdout, timedOut: false };
}

test('validates private operator configuration without embedding secrets', () => {
  assert.equal(config.repository, 'heyblog/web');
  assert.equal(config.ssh.port, 19191);
  assert.match(config.ssh.identityFile, /\.ssh\/test$/u);

  assert.throws(
    () =>
      parseConfig(
        JSON.stringify({
          ...config,
          production: { ...config.production, composeFile: '/srv/project/../secret' },
        }),
      ),
    /normalized absolute path/u,
  );
});

test('accepts only status or an exact main release plan', () => {
  assert.deepEqual(parseArguments(['status', '--config', '/tmp/production.json']), {
    command: 'status',
    configPath: '/tmp/production.json',
    release: 'origin/main',
    json: false,
  });
  assert.equal(
    parseArguments(['plan', target, '--config', '/tmp/production.json', '--json']).release,
    target,
  );
  assert.throws(() => parseArguments(['plan', 'main']), /full 40-character/u);
  assert.throws(() => parseArguments(['deploy']), /Usage/u);
});

test('parses only the fixed production probe record shapes', () => {
  const probe = parseRemoteProbe(remoteProbe);

  assert.equal(probe.imageTag, current);
  assert.equal(probe.migration, 26);
  assert.deepEqual(probe.worker, {
    version: current,
    latestHeartbeatAt: '2026-12-09 18:00:00+00',
    onlineCount: 1,
    knownCount: 2,
    mixedCommits: false,
    draining: false,
  });
  assert.equal(probe.containers.length, 4);
  assert.deepEqual(probe.candidates, { api: 'present', web: 'present', worker: 'present' });
  assert.throws(() => parseRemoteProbe(`${remoteProbe}unknown\tvalue\n`), /unsupported probe/u);
});

test('classifies migration and production configuration changes', () => {
  assert.deepEqual(
    classifyChanges([
      'apps/api/internal/infrastructure/database/migrations/sql/00027_example.sql',
      'apps/api/internal/platform/config/resolve.go',
      'apps/web/src/pages/index.astro',
    ]),
    {
      migrations: ['apps/api/internal/infrastructure/database/migrations/sql/00027_example.sql'],
      productionConfig: ['apps/api/internal/platform/config/resolve.go'],
    },
  );
});

test('selects only exact main-push CI and workflow-triggered container runs', () => {
  const runs = [
    {
      workflowName: 'CI',
      event: 'pull_request',
      headSha: target,
      status: 'completed',
      conclusion: 'success',
      createdAt: '2026-12-09T00:00:00Z',
    },
    {
      workflowName: 'CI',
      event: 'push',
      headSha: target,
      status: 'completed',
      conclusion: 'success',
      createdAt: '2026-12-09T00:01:00Z',
    },
    {
      workflowName: 'Container',
      event: 'workflow_dispatch',
      headSha: target,
      status: 'completed',
      conclusion: 'success',
      createdAt: '2026-12-09T00:02:00Z',
    },
    {
      workflowName: 'Container',
      event: 'workflow_run',
      headSha: target,
      status: 'completed',
      conclusion: 'success',
      createdAt: '2026-12-09T00:03:00Z',
    },
  ];
  const selected = selectWorkflowRuns(runs, target);

  assert.equal(selected.ci?.event, 'push');
  assert.equal(selected.container?.event, 'workflow_run');
});

test('collects a healthy read-only production status through fake SSH', async () => {
  const calls = [];
  const report = await collectStatus(config, {
    run: async (command, args, options) => {
      calls.push({ command, args, options });
      return success(remoteProbe);
    },
    fetch: async () => new Response(`<html>${current}</html>`, { status: 200 }),
  });

  assert.equal(report.ready, true);
  assert.equal(report.checks.find((item) => item.name === 'Worker heartbeat')?.status, 'pass');
  assert.equal(calls.length, 1);
  assert.equal(calls[0]?.command, 'ssh');
  assert.equal(calls[0]?.args.at(-1), '-');
  assert.match(calls[0]?.options?.input ?? '', /docker manifest inspect/u);
  assert.doesNotMatch(calls[0]?.options?.input ?? '', /docker pull|compose up/u);
});

test('blocks status when the Worker has no recent heartbeat', async () => {
  const offlineProbe = remoteProbe.replace(
    `worker|${current}|2026-12-09 18:00:00+00|1|2|0|0`,
    `worker|${current}|2026-12-09 18:00:00+00|0|2|0|0`,
  );
  const report = await collectStatus(config, {
    run: async () => success(offlineProbe),
    fetch: async () => new Response(`<html>${current}</html>`, { status: 200 }),
  });
  const heartbeat = report.checks.find((item) => item.name === 'Worker heartbeat');

  assert.equal(report.ready, false);
  assert.equal(heartbeat?.status, 'block');
  assert.match(heartbeat?.detail ?? '', /no online Worker/u);
});

test('collects an exact ready plan through fake GitHub, Git, and SSH boundaries', async () => {
  const runs = JSON.stringify([
    {
      databaseId: 1,
      workflowName: 'CI',
      status: 'completed',
      conclusion: 'success',
      event: 'push',
      headSha: target,
      url: 'https://github.test/ci',
      createdAt: '2026-12-09T00:00:00Z',
    },
    {
      databaseId: 2,
      workflowName: 'Container',
      status: 'completed',
      conclusion: 'success',
      event: 'workflow_run',
      headSha: target,
      url: 'https://github.test/container',
      createdAt: '2026-12-09T00:01:00Z',
    },
  ]);
  const run = async (command, args) => {
    if (command === 'ssh') return success(remoteProbe);
    if (command === 'gh') return success(runs);
    if (command !== 'git') return { ...success(), code: 1, stderr: 'unexpected command' };
    if (args[0] === 'fetch' || args[0] === 'cat-file' || args[0] === 'merge-base') return success();
    if (args[0] === 'rev-parse') return success(target);
    if (args[0] === 'log') return success(`${target}\tfix(ci): authenticate Web content sync\n`);
    if (args[0] === 'diff') return success('scripts/sync-web-content.mjs\n');
    return { ...success(), code: 1, stderr: 'unexpected git command' };
  };
  const report = await collectPlan(config, 'origin/main', {
    run,
    fetch: async () => new Response(`<html>${current}</html>`, { status: 200 }),
  });

  assert.equal(report.ready, true);
  assert.equal(report.current, current);
  assert.equal(report.target, target);
  assert.equal(
    report.checks.find((item) => item.name === 'Release advances production')?.status,
    'pass',
  );
  assert.match(renderReport(report), /read-only; no image was pulled/u);
});
