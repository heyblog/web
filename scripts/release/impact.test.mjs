import assert from 'node:assert/strict';
import test from 'node:test';

import { compare, impact, snapshot, toolChanges } from './impact.mjs';

const current = snapshot('HEAD');
const targets = (changes) => Object.keys(changes).filter((key) => changes[key].size);
const check = (files, expected, before = current, after = current, tools) =>
  assert.deepEqual(targets(impact(files, before, after, tools)), expected);

test('application code, Web routes, published content and build inputs', () => {
  for (const file of [
    'apps/api/main.go',
    'apps/web/src/pages/docs/index.astro',
    'apps/worker/main.go',
    'contents/docs/request-signing.md',
    'apps/web/public/docs/README.md',
    'go.work',
    'go.work.sum',
    'apps/api/go.mod',
    'infra/docker/Dockerfile.builder',
    '.dockerignore',
    'mise/tasks/container.toml',
  ])
    check([file], ['container']);
  for (const file of [
    'apps/edge/src/app.ts',
    'apps/edge/scripts/deploy-eo.mjs',
    'apps/edge/cloudflare.json',
  ])
    check([file], ['edge']);
  check(['apps/api/main.go', 'apps/edge/scripts/build.mjs'], ['container', 'edge']);
  check(['new-build-system.config.ts'], ['container', 'edge']);
  assert.deepEqual(targets(compare('0'.repeat(40), 'HEAD')), ['container', 'edge']);
});

test('CI, repository tooling, examples, development, tests and shared fixtures', () => {
  check(
    [
      '.github/workflows/release.yaml',
      'scripts/release/decide.mjs',
      'mise/tasks/project.toml',
      'go.mod',
      'go.sum',
      'README.md',
      '.env.edge.example',
      'apps/edge/README.md',
      'apps/edge/dev/server.ts',
      'apps/edge/examples/site.ts',
      'apps/api/internal/example_test.go',
      'apps/web/tests/server.test.ts',
      'apps/worker/testdata/scale/main.go',
      'packages/go/edgerequest/proof/testdata/site.json',
      'packages/node/configs/shared/eslint.ts',
      'apps/web/prettier.config.ts',
      'apps/edge/eslint.config.ts',
      'apps/edge/tests/app.test.ts',
    ],
    [],
  );
});

test('project version, Go, shared and development tool updates', () => {
  for (const [input, expected] of [
    ['project_version = ', ['container']],
    ['[[tools.go]]\nversion = ', ['container']],
    ['[[tools.node]]\nversion = ', ['container', 'edge']],
    ['[[tools.shellcheck]]\nversion = ', []],
  ]) {
    check(
      ['mise.toml', 'mise.lock'],
      expected,
      current,
      current,
      toolChanges(input + '1', input + '2'),
    );
  }
});

test('Go follows production imports from binaries, including transitive and removed modules', () => {
  for (const file of [
    'packages/go/edgerequest/client.go',
    'packages/go/edgerequest/proof/proof.go',
    'packages/go/taskprotocol/schedule.go',
  ])
    check([file], ['container']);
  const old = structuredClone(current);
  old.Modules['packages/go/helper'] = 'example/helper';
  old.Imports['packages/go/taskprotocol'].push('example/helper/nested');
  const file = 'packages/go/helper/nested/removed.go';
  check([file], ['container'], old, current);
  check([file], [], current, current);
  check(['packages/go/helper/go.mod'], ['container'], current, old);
});

test('Node workspace links, transitive ownership, a deleted file and removed dependency', () => {
  const graph = structuredClone(current);
  function link(dir, name) {
    const pkg = 'packages/node/' + name;
    graph.Manifests[pkg] ??= { name };
    graph.Lock.importers[pkg] ??= {};
    const deps = (graph.Lock.importers[dir].dependencies ??= {});
    deps[name] = { version: dir.startsWith('apps/') ? '../../' + pkg : '../' + name };
    deps[name].version = 'link:' + deps[name].version;
  }
  link('apps/edge', 'library');
  link('packages/node/library', 'shared');
  const deleted = 'packages/node/shared/src/deleted.ts';
  check([deleted], ['edge'], graph, graph);
  check(['packages/node/library/index.ts'], ['edge'], graph, graph);
  check(['packages/node/unrelated/index.ts'], [], graph, graph);
  check(['apps/edge/package.json', 'pnpm-lock.yaml', deleted], ['edge'], graph, current);
  link('apps/web', 'shared');
  check([deleted], ['container', 'edge'], graph, graph);
});

test('pnpm follows snapshots and integrity records, including shared build dependencies', () => {
  for (const [name, expected] of [
    ['hono', ['edge']],
    ['astro', ['container']],
    ['esbuild', ['container', 'edge']],
    ['eslint', []],
  ]) {
    const graph = structuredClone(current);
    const key = Object.keys(graph.Lock.packages).find((key) => key.startsWith(name + '@'));
    graph.Lock.packages[key].resolution.integrity = 'changed';
    check(['pnpm-lock.yaml'], expected, current, graph);
  }
  const graph = structuredClone(current);
  const edge = graph.Lock.importers['apps/edge'];
  graph.Lock.snapshots['hono@' + edge.dependencies.hono.version].dependencies = { helper: '1' };
  graph.Lock.snapshots['helper@1'] = {};
  graph.Lock.packages['helper@1'] = {};
  const next = structuredClone(graph);
  next.Lock.snapshots['helper@1'].optional = true;
  check(['pnpm-lock.yaml'], ['edge'], graph, next);
  next.Manifests['apps/web'].scripts.test = 'node --test';
  next.Manifests['apps/web'].devDependencies.eslint = '1';
  check(['apps/web/package.json'], [], next, { ...next, Manifests: graph.Manifests });
});

test('both sides of a rename count across a multi-commit range, including deletions', () => {
  check(
    ['apps/web/src/removed.ts', 'apps/edge/src/renamed.ts', 'README.md'],
    ['container', 'edge'],
  );
  check(['apps/edge/src/old.ts', 'apps/edge/tests/new.ts'], ['edge']);
  check(['apps/web/tests/old.ts', 'apps/web/src/added.ts'], ['container']);
});
