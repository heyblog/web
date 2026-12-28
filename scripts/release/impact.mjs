import { execFileSync } from 'node:child_process';
import { posix as path } from 'node:path';
import { isDeepStrictEqual } from 'node:util';

const maxBuffer = 32 * 1024 * 1024;
const git = (...args) =>
  execFileSync('git', args, { maxBuffer, stdio: ['ignore', 'pipe', 'pipe'] });

export function snapshot(sha) {
  const input = git(
    'archive',
    sha,
    '--',
    '*.go',
    '*/go.mod',
    '*/package.json',
    'package.json',
    'pnpm-lock.yaml',
    'pnpm-workspace.yaml',
  );
  return JSON.parse(
    execFileSync('go', ['run', './scripts/release'], {
      input,
      maxBuffer,
      env: { ...process.env, GOWORK: 'off' },
      stdio: ['pipe', 'pipe', 'pipe'],
    }),
  );
}

function goPackages({ Modules, Imports }) {
  const modules = Object.entries(Modules).sort((a, b) => b[1].length - a[1].length);
  if (!Modules['apps/api'] || !Modules['apps/worker'] || modules.some(([, mod]) => !mod))
    throw new Error('Incomplete Go module graph');
  const used = new Set(['apps/api', 'apps/worker']);
  for (const dir of used) {
    for (const name of Imports[dir] ?? []) {
      const owner = modules.find(([, mod]) => name === mod || name.startsWith(mod + '/'));
      if (owner) used.add(path.join(owner[0], name.slice(owner[1].length)));
    }
  }
  return used;
}

// Web declares some checking tools as dependencies. Edge builds and deploys with
// devDependencies. Keep unknown tools in the build until classified otherwise.
const tooling =
  /^(?:@heyblog\/configs|@astrojs\/check|@types\/.*|@typescript-eslint\/.*|.*eslint.*|prettier.*|stylelint.*|postcss-html|jsqr|pngjs|vitest|jest)$/u;
const filtered = (object, accept) =>
  Object.fromEntries(Object.entries(object ?? {}).filter(([name]) => accept(name)));

function nodeInputs({ Lock, Manifests }, app) {
  if (Lock.lockfileVersion !== '9.0') throw new Error('Unsupported pnpm lockfile');
  const inputs = new Map();
  const workspaces = new Set(['.', app]);
  const dependencies = new Set();
  for (const dir of workspaces) {
    const manifest = Manifests[dir];
    const importer = Lock.importers[dir];
    if (!manifest || !importer) throw new Error('Missing workspace');
    const metadata = filtered(
      manifest,
      (key) =>
        !['scripts', 'dependencies', 'optionalDependencies', 'devDependencies'].includes(key),
    );
    const { scripts } = manifest;
    const build = filtered(scripts, (name) =>
      /^(?:pre|post)?(?:build|deploy|install|prepare)(?:$|:)/u.test(name),
    );
    inputs.set(dir, { metadata, build });
    for (const group of ['dependencies', 'optionalDependencies', 'devDependencies']) {
      const include = (name) =>
        !tooling.test(name) &&
        (dir !== '.' ||
          group !== 'devDependencies' ||
          /^(?:esbuild|vite|rollup|webpack|@edgeone\/makers-sdk)$/u.test(name));
      const declared = filtered(manifest[group], include);
      const locked = filtered(importer[group], include);
      inputs.set(dir + ':' + group, { declared, locked });
      for (const [name, { version }] of Object.entries(locked)) {
        if (version.startsWith('link:')) workspaces.add(path.join(dir, version.slice(5)));
        else dependencies.add(name + '@' + version);
      }
    }
  }
  // Snapshot keys include peer contexts. Integrity and platform metadata live
  // under the corresponding unqualified package key.
  for (const key of dependencies) {
    const record = Lock.snapshots[key];
    const pkg = Lock.packages[key.split('(')[0]];
    if (!record || !pkg) throw new Error('Incomplete pnpm graph');
    inputs.set(key, { record, pkg });
    for (const group of [record.dependencies, record.optionalDependencies]) {
      for (const [name, version] of Object.entries(group ?? {})) {
        dependencies.add(name + '@' + version);
      }
    }
  }
  return { inputs, workspaces };
}

function sharedSettings({ Lock, Workspace }) {
  // pnpm resolves overrides into the graph. Allowlist and audit policy edits
  // alone do not change what is bundled.
  return [
    filtered(Lock, (key) => !['importers', 'packages', 'snapshots', 'overrides'].includes(key)),
    filtered(
      Workspace,
      (key) => !/^(?:overrides|minimumReleaseAge.*|trustPolicy.*|packages)$/u.test(key),
    ),
  ];
}

function development(file) {
  const name = path.basename(file);
  if (
    /^(?:README(?:\..*)?|AGENTS\.md|CLAUDE\.md|\.env.*\.example|\.gitignore|\.?prettier.*|(?:eslint|stylelint|commitlint)\.config\..*)$/u.test(
      name,
    )
  )
    return true;
  if (
    /(^|\/)(?:tests?|__tests__|fixtures|__fixtures__|testdata)\/|_test\.go$|\.(?:spec|test|fixture)\.[^/]+$/u.test(
      file,
    )
  )
    return true;
  if (/^(?:apps\/[^/]+\/|packages\/[^/]+\/[^/]+\/)?(?:docs|dev|examples)\//u.test(file))
    return true;
  if (
    /^(?:\.(?:github|githooks|agents|claude|vscode)\/|skills\/|scripts\/(?:release\/|version\.|development\.|pre-commit))/u.test(
      file,
    )
  )
    return true;
  return /^(?:mise\/tasks\/(?:hooks|project)\.toml|[^/]+\.md|LICENSE|go\.(?:mod|sum)|mise\.development\.toml|\.(?:editorconfig|gitattributes|golangci\.yaml)|(?:renovate|skills-lock)\.json)$/u.test(
    file,
  );
}

// Group generated lock entries by tool so a Go-only update stays container-only.
export function toolChanges(oldText, newText) {
  function sections(text) {
    const tools = new Map();
    let section = '';
    for (const line of text.split('\n')) {
      const header = /^\[\[?tools\.([\w-]+)/u.exec(line);
      if (header) section = header[1];
      if (!line.trim() || line.startsWith('#')) continue;
      const key = /^(go|project_version|golangci-lint|shellcheck)\s*=/u.exec(line)?.[1] ?? section;
      tools.set(key, (tools.get(key) ?? '') + line + '\n');
    }
    return tools;
  }
  const old = sections(oldText);
  const current = sections(newText);
  return [...new Set([...old.keys(), ...current.keys()])].filter(
    (key) => old.get(key) !== current.get(key),
  );
}

export function impact(files, before, after, tools = ['unknown']) {
  const reasons = { container: new Set(), edge: new Set() };
  function both(reason) {
    reasons.container.add(reason);
    reasons.edge.add(reason);
  }
  const shared = new Set();
  for (const file of files) {
    if (file.startsWith('contents/') || file.startsWith('apps/web/public/'))
      reasons.container.add('site content');
    else if (development(file)) continue;
    else if (file === 'mise.toml' || file === 'mise.lock') {
      for (const tool of tools) {
        if (['golangci-lint', 'shellcheck'].includes(tool)) continue;
        if (['project_version', 'go'].includes(tool))
          reasons.container.add('Web version or Go toolchain');
        else both('shared toolchain');
      }
    } else if (
      /^(?:go\.work(?:\.sum)?|\.dockerignore|Dockerfile.*|infra\/docker\/Dockerfile.*|mise\/tasks\/container\.toml)$/u.test(
        file,
      )
    )
      reasons.container.add('container build');
    else if (
      /^(?:pnpm-(?:workspace|lock)\.yaml|(?:.*\/)?package\.json|packages\/(?:node|go)\/.*)$/u.test(
        file,
      )
    )
      shared.add(file);
    else if (/^apps\/(?:api|web|worker)\//u.test(file)) reasons.container.add(file.split('/')[1]);
    else if (file.startsWith('apps/edge/')) reasons.edge.add('Edge');
    else if (!/^infra\/(?:nginx\/|docker\/(?:docker-compose\.|initdb\/))/u.test(file))
      both('unclassified build input');
  }
  if (shared.size) {
    if (!isDeepStrictEqual(sharedSettings(before), sharedSettings(after)))
      both('workspace configuration');
    const go = new Set([...goPackages(before), ...goPackages(after)]);
    for (const file of shared) {
      if (!file.startsWith('packages/go/')) continue;
      const dir = path.dirname(file);
      const moduleFile = /\/go\.(?:mod|sum)$/u.test(file);
      const used = [...go].some((pkg) =>
        moduleFile
          ? pkg.startsWith(dir + '/')
          : !file.endsWith('.go') && file.startsWith(pkg + '/'),
      );
      if (go.has(dir) || used) reasons.container.add('shared Go package');
    }
    for (const [target, app] of [
      ['container', 'apps/web'],
      ['edge', 'apps/edge'],
    ]) {
      const oldGraph = nodeInputs(before, app);
      const newGraph = nodeInputs(after, app);
      if (!isDeepStrictEqual(oldGraph.inputs, newGraph.inputs))
        reasons[target].add('Node dependencies or build scripts');
      for (const file of shared) {
        if (!file.startsWith('packages/node/') || file.endsWith('/package.json')) continue;
        const used = [...oldGraph.workspaces, ...newGraph.workspaces].some((dir) =>
          file.startsWith(dir + '/'),
        );
        if (used) reasons[target].add('shared Node package');
      }
    }
  }
  return reasons;
}

export function compare(base, sha) {
  try {
    const files = git('diff', '--name-only', '--no-renames', '-z', base, sha, '--')
      .toString()
      .split('\0')
      .filter(Boolean);
    const tools = files
      .filter((file) => ['mise.toml', 'mise.lock'].includes(file))
      .flatMap((file) =>
        toolChanges(
          git('show', base + ':' + file).toString(),
          git('show', sha + ':' + file).toString(),
        ),
      );
    return impact(files, snapshot(base), snapshot(sha), tools);
  } catch {
    return {
      container: new Set(['incomplete build graph or history']),
      edge: new Set(['incomplete build graph or history']),
    };
  }
}
