import { spawn } from 'node:child_process';
import { readFile } from 'node:fs/promises';
import { homedir } from 'node:os';
import { join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const repositoryRoot = resolve(import.meta.dirname, '..');
const defaultConfigPath = join(homedir(), '.config', 'heyblog', 'production-deploy.json');
const gitShaPattern = /^[0-9a-f]{40}$/u;
const expectedServices = ['api', 'redis', 'web', 'worker'];
const applicationServices = ['api', 'web', 'worker'];
const safeRemotePathPattern = /^\/[A-Za-z0-9._/-]+$/u;
const safeIdentifierPattern = /^[A-Za-z_][A-Za-z0-9_]*$/u;

const remoteProbeScript = String.raw`#!/bin/sh
set -eu

compose_file=$1
env_file=$2
project=$3
database=$4
registry=$5
namespace=$6
target=$7
[ "$target" = - ] && target=

test -r "$compose_file"
test -r "$env_file"

tag_count=$(grep -c '^IMAGE_TAG=' "$env_file" || true)
[ "$tag_count" -eq 1 ]
image_tag=$(sed -n 's/^IMAGE_TAG=//p' "$env_file")
[ "$(printf '%s' "$image_tag" | wc -c)" -eq 40 ]
case "$image_tag" in *[!0-9a-f]*) exit 1 ;; esac

if [ -n "$target" ]; then
  IMAGE_TAG="$target" docker compose --project-name "$project" --env-file "$env_file" -f "$compose_file" config --quiet
else
  docker compose --project-name "$project" --env-file "$env_file" -f "$compose_file" config --quiet
fi

printf 'meta\timage_tag\t%s\n' "$image_tag"
printf 'meta\tcompose_config\tok\n'
printf 'meta\tcompose_version\t%s\n' "$(docker compose version --short)"

if /usr/sbin/runuser -u postgres -- /usr/bin/pg_isready --quiet; then
  printf 'meta\tpostgres\tready\n'
else
  printf 'meta\tpostgres\tunavailable\n'
fi

migration=$(/usr/sbin/runuser -u postgres -- /usr/bin/psql --dbname "$database" --no-align --tuples-only --command 'SELECT COALESCE(MAX(version_id), 0) FROM migration.goose_db_version WHERE is_applied')
printf 'meta\tmigration\t%s\n' "$migration"

worker=$(/usr/sbin/runuser -u postgres -- /usr/bin/psql --dbname "$database" --field-separator='|' --no-align --tuples-only --command "WITH online AS (SELECT version,draining FROM operations.workers WHERE heartbeat_at>now()-interval '1 minute') SELECT COALESCE((SELECT version FROM operations.workers ORDER BY heartbeat_at DESC LIMIT 1),''),COALESCE((SELECT heartbeat_at::text FROM operations.workers ORDER BY heartbeat_at DESC LIMIT 1),''),(SELECT count(*) FROM online),(SELECT count(*) FROM operations.workers),CASE WHEN (SELECT count(DISTINCT version) FROM online)>1 THEN 1 ELSE 0 END,CASE WHEN COALESCE((SELECT bool_or(draining) FROM online),false) THEN 1 ELSE 0 END")
printf 'worker|%s\n' "$worker"

container_ids=$(docker ps -aq --filter "label=com.docker.compose.project=$project")
if [ -n "$container_ids" ]; then
  docker inspect --format 'container|{{index .Config.Labels "com.docker.compose.service"}}|{{.Name}}|{{.Config.Image}}|{{.State.Status}}|{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}|{{.RestartCount}}|{{.Image}}' $container_ids
fi

if [ -n "$target" ]; then
  retry_delay=1
  for image in api web worker; do
    (
      reference="$registry/$namespace/$image:$target"
      if docker manifest inspect "$reference" >/dev/null 2>&1 || {
        sleep "$retry_delay"
        docker manifest inspect "$reference" >/dev/null 2>&1
      }; then
        printf 'candidate\t%s\tpresent\n' "$image"
      else
        printf 'candidate\t%s\tunavailable\n' "$image"
      fi
    ) &
    retry_delay=$((retry_delay + 1))
  done
  wait
fi
`;

function requiredString(value, label) {
  if (typeof value !== 'string' || value.trim() === '') {
    throw new Error(`${label} must be a non-empty string.`);
  }

  return value.trim();
}

function safeRemotePath(value, label) {
  const path = requiredString(value, label);

  if (
    !safeRemotePathPattern.test(path) ||
    path.includes('//') ||
    path.split('/').some((segment) => segment === '.' || segment === '..')
  ) {
    throw new Error(`${label} must be a normalized absolute path without whitespace.`);
  }

  return path;
}

function expandHome(path) {
  return path === '~' ? homedir() : path.startsWith('~/') ? join(homedir(), path.slice(2)) : path;
}

export function parseConfig(text, source = 'production deploy config') {
  let input;

  try {
    input = JSON.parse(text);
  } catch (error) {
    throw new Error(`${source} must contain valid JSON.`, { cause: error });
  }

  if (!input || typeof input !== 'object' || Array.isArray(input)) {
    throw new Error(`${source} must contain a JSON object.`);
  }

  const repository = requiredString(input.repository, 'repository');
  const registry = requiredString(input.registry, 'registry');
  const namespace = requiredString(input.namespace, 'namespace');
  const ssh = input.ssh;
  const production = input.production;

  if (!/^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/u.test(repository)) {
    throw new Error('repository must use owner/name form.');
  }
  if (!/^[a-z0-9.-]+(?::[0-9]+)?$/u.test(registry)) {
    throw new Error('registry must be a lowercase registry host with an optional port.');
  }
  if (!/^[a-z0-9]+(?:[._-][a-z0-9]+)*(?:\/[a-z0-9]+(?:[._-][a-z0-9]+)*)*$/u.test(namespace)) {
    throw new Error('namespace must be a lowercase registry path.');
  }
  if (!ssh || typeof ssh !== 'object' || Array.isArray(ssh)) {
    throw new Error('ssh must contain connection settings.');
  }
  if (!production || typeof production !== 'object' || Array.isArray(production)) {
    throw new Error('production must contain host deployment settings.');
  }

  const target = requiredString(ssh.target, 'ssh.target');
  if (!/^[A-Za-z0-9][A-Za-z0-9._:@-]*$/u.test(target)) {
    throw new Error('ssh.target contains unsupported characters.');
  }
  const port = ssh.port ?? 22;
  if (!Number.isInteger(port) || port < 1 || port > 65_535) {
    throw new Error('ssh.port must be an integer from 1 to 65535.');
  }
  const identityFile = ssh.identityFile
    ? resolve(expandHome(requiredString(ssh.identityFile, 'ssh.identityFile')))
    : '';
  const composeProject = requiredString(production.composeProject, 'production.composeProject');
  const database = requiredString(production.database, 'production.database');
  if (!/^[a-z0-9][a-z0-9_-]*$/u.test(composeProject)) {
    throw new Error('production.composeProject contains unsupported characters.');
  }
  if (!safeIdentifierPattern.test(database)) {
    throw new Error('production.database must be a PostgreSQL identifier.');
  }
  const publicWebUrl = new URL(requiredString(production.publicWebUrl, 'production.publicWebUrl'));
  if (
    publicWebUrl.protocol !== 'https:' ||
    publicWebUrl.username ||
    publicWebUrl.password ||
    publicWebUrl.hash
  ) {
    throw new Error('production.publicWebUrl must be an HTTPS URL without credentials or a hash.');
  }

  return {
    repository,
    registry,
    namespace,
    ssh: { target, port, identityFile },
    production: {
      composeProject,
      composeFile: safeRemotePath(production.composeFile, 'production.composeFile'),
      envFile: safeRemotePath(production.envFile, 'production.envFile'),
      database,
      publicWebUrl: publicWebUrl.href,
    },
  };
}

export function parseArguments(args) {
  const [command, ...options] = args;
  if (command !== 'status' && command !== 'plan') {
    throw new Error(
      'Usage: production-deploy.mjs <status|plan> [--release <SHA|origin/main>] [--config <path>] [--json]',
    );
  }

  let configPath = process.env.HEYBLOG_PRODUCTION_CONFIG || defaultConfigPath;
  let release = 'origin/main';
  let json = false;

  for (let index = 0; index < options.length; index += 1) {
    const option = options[index];
    if (option === '--json') {
      json = true;
      continue;
    }
    if (option === '--config' || option === '--release') {
      const value = options[index + 1];
      if (!value) {
        throw new Error(`${option} requires a value.`);
      }
      if (option === '--config') configPath = value;
      if (option === '--release') release = value;
      index += 1;
      continue;
    }
    if (command === 'plan' && release === 'origin/main' && !option.startsWith('-')) {
      release = option;
      continue;
    }
    throw new Error(`Unsupported option: ${option}.`);
  }

  if (command === 'status' && release !== 'origin/main') {
    throw new Error('--release is valid only with plan.');
  }
  if (release !== 'origin/main' && !gitShaPattern.test(release)) {
    throw new Error('--release must be origin/main or a full 40-character lowercase Git SHA.');
  }

  return { command, configPath: resolve(expandHome(configPath)), release, json };
}

export async function runProcess(
  command,
  args,
  { cwd = repositoryRoot, input = '', timeoutMs = 120_000 } = {},
) {
  return new Promise((resolvePromise, reject) => {
    const child = spawn(command, args, { cwd, env: process.env, stdio: ['pipe', 'pipe', 'pipe'] });
    let stdout = '';
    let stderr = '';
    let timedOut = false;
    const timer = setTimeout(() => {
      timedOut = true;
      child.kill('SIGTERM');
    }, timeoutMs);

    child.stdout.setEncoding('utf8');
    child.stderr.setEncoding('utf8');
    child.stdout.on('data', (chunk) => {
      stdout += chunk;
    });
    child.stderr.on('data', (chunk) => {
      stderr += chunk;
    });
    child.on('error', (error) => {
      clearTimeout(timer);
      reject(error);
    });
    child.on('close', (code, signal) => {
      clearTimeout(timer);
      resolvePromise({ code: code ?? 1, signal, stderr, stdout, timedOut });
    });
    child.stdin.end(input);
  });
}

async function requireCommand(run, command, args, options) {
  const result = await run(command, args, options);
  if (result.code !== 0) {
    const detail = result.timedOut ? 'command timed out' : result.stderr.trim() || 'command failed';
    throw new Error(`${command} failed: ${detail}`);
  }
  return result.stdout.trim();
}

function sshArguments(config) {
  const args = ['-o', 'BatchMode=yes', '-o', 'ConnectTimeout=10', '-p', String(config.ssh.port)];
  if (config.ssh.identityFile) args.push('-i', config.ssh.identityFile);
  args.push(config.ssh.target);
  return args;
}

export function parseRemoteProbe(output) {
  const metadata = {};
  const containers = [];
  const candidates = {};
  let worker;

  for (const line of output.trim().split('\n')) {
    if (!line) continue;
    const fields =
      line.startsWith('container|') || line.startsWith('worker|')
        ? line.split('|')
        : line.split('\t');
    if (fields[0] === 'meta' && fields.length === 3) {
      if (Object.hasOwn(metadata, fields[1]))
        throw new Error(`Duplicate remote metadata: ${fields[1]}.`);
      metadata[fields[1]] = fields[2];
      continue;
    }
    if (fields[0] === 'container' && fields.length === 8) {
      const restarts = Number(fields[6]);
      if (!Number.isSafeInteger(restarts) || restarts < 0)
        throw new Error('Invalid container restart count.');
      if (containers.some((container) => container.service === fields[1])) {
        throw new Error(`Duplicate production service: ${fields[1]}.`);
      }
      containers.push({
        service: fields[1],
        name: fields[2].replace(/^\//u, ''),
        image: fields[3],
        state: fields[4],
        health: fields[5],
        restarts,
        imageId: fields[7],
      });
      continue;
    }
    if (fields[0] === 'worker' && fields.length === 7) {
      if (worker) throw new Error('Duplicate Worker heartbeat result.');
      const onlineCount = Number(fields[3]);
      const knownCount = Number(fields[4]);
      if (
        (fields[1] !== '' && !gitShaPattern.test(fields[1])) ||
        (fields[2] !== '' && !Number.isFinite(Date.parse(fields[2]))) ||
        !Number.isSafeInteger(onlineCount) ||
        onlineCount < 0 ||
        !Number.isSafeInteger(knownCount) ||
        knownCount < onlineCount ||
        !['0', '1'].includes(fields[5]) ||
        !['0', '1'].includes(fields[6])
      ) {
        throw new Error('Invalid Worker heartbeat result.');
      }
      worker = {
        version: fields[1],
        latestHeartbeatAt: fields[2],
        onlineCount,
        knownCount,
        mixedCommits: fields[5] === '1',
        draining: fields[6] === '1',
      };
      continue;
    }
    if (fields[0] === 'candidate' && fields.length === 3) {
      if (
        !applicationServices.includes(fields[1]) ||
        !['present', 'unavailable'].includes(fields[2])
      ) {
        throw new Error('Invalid candidate image result.');
      }
      if (Object.hasOwn(candidates, fields[1])) {
        throw new Error(`Duplicate candidate image result: ${fields[1]}.`);
      }
      candidates[fields[1]] = fields[2];
      continue;
    }
    throw new Error('Production host returned an unsupported probe record.');
  }

  if (!gitShaPattern.test(metadata.image_tag ?? ''))
    throw new Error('Production IMAGE_TAG is invalid.');
  if (!/^\d+$/u.test(metadata.migration ?? ''))
    throw new Error('Production migration version is invalid.');
  if (!worker) throw new Error('Production Worker heartbeat result is missing.');

  return {
    imageTag: metadata.image_tag,
    composeConfig: metadata.compose_config,
    composeVersion: metadata.compose_version,
    postgres: metadata.postgres,
    migration: Number(metadata.migration),
    worker,
    containers,
    candidates,
  };
}

export async function probeProduction(config, target, run = runProcess) {
  const args = [
    ...sshArguments(config),
    'sudo',
    '-n',
    '/bin/sh',
    '-s',
    '--',
    config.production.composeFile,
    config.production.envFile,
    config.production.composeProject,
    config.production.database,
    config.registry,
    config.namespace,
    target || '-',
  ];
  const output = await requireCommand(run, 'ssh', args, { input: remoteProbeScript });
  return parseRemoteProbe(output);
}

export function classifyChanges(paths) {
  const migrations = paths.filter((path) =>
    path.startsWith('apps/api/internal/infrastructure/database/migrations/'),
  );
  const productionConfig = paths.filter(
    (path) =>
      path === '.env.production.example' ||
      path === 'infra/docker/docker-compose.production.yaml' ||
      path.startsWith('apps/api/internal/platform/config/') ||
      path.startsWith('apps/worker/internal/config/') ||
      path === 'apps/web/src/config.server.ts',
  );
  return { migrations, productionConfig };
}

export function selectWorkflowRuns(runs, target) {
  const exact = runs.filter((run) => run.headSha === target && run.status === 'completed');
  const newest = (items) =>
    items.toSorted((left, right) => right.createdAt.localeCompare(left.createdAt))[0] ?? null;

  return {
    ci: newest(exact.filter((run) => run.workflowName === 'CI' && run.event === 'push')),
    container: newest(
      exact.filter((run) => run.workflowName === 'Container' && run.event === 'workflow_run'),
    ),
  };
}

function productionHealth(probe) {
  const services = new Map(probe.containers.map((container) => [container.service, container]));
  const serviceFailures = expectedServices.flatMap((service) => {
    const container = services.get(service);
    if (!container) return [`${service} is missing`];
    if (container.state !== 'running') return [`${service} is ${container.state}`];
    if (container.health !== 'healthy') return [`${service} health is ${container.health}`];
    if (container.restarts !== 0) return [`${service} has ${container.restarts} restarts`];
    return [];
  });
  const imageFailures = applicationServices.flatMap((service) => {
    const image = services.get(service)?.image ?? '';
    return image.endsWith(`:${probe.imageTag}`) ? [] : [`${service} does not use IMAGE_TAG`];
  });

  return {
    healthy:
      probe.composeConfig === 'ok' &&
      probe.postgres === 'ready' &&
      serviceFailures.length === 0 &&
      imageFailures.length === 0,
    failures: [...serviceFailures, ...imageFailures],
  };
}

function workerHealth(probe) {
  const worker = probe.worker;
  const failures = [];
  if (worker.onlineCount === 0) failures.push('no online Worker instances');
  if (!worker.latestHeartbeatAt) failures.push('latest heartbeat is unavailable');
  if (worker.version !== probe.imageTag) failures.push('heartbeat commit does not match IMAGE_TAG');
  if (worker.mixedCommits) failures.push('online Workers report mixed commits');
  if (worker.draining) failures.push('an online Worker is draining');

  return {
    healthy: failures.length === 0,
    detail:
      failures.join('; ') ||
      `${worker.onlineCount} online; ${worker.version.slice(0, 9)}; heartbeat ${worker.latestHeartbeatAt}`,
  };
}

async function probePublicWeb(config, currentTag, fetchImpl) {
  try {
    const response = await fetchImpl(config.production.publicWebUrl, {
      headers: { 'Cache-Control': 'no-cache' },
      redirect: 'error',
      signal: AbortSignal.timeout(10_000),
    });
    if (!response.ok) return { ok: false, detail: `HTTP ${response.status}` };
    const body = await response.text();
    if (body.length > 2_000_000) return { ok: false, detail: 'response exceeded 2 MB' };
    return {
      ok: body.includes(currentTag),
      detail: body.includes(currentTag)
        ? `reports ${currentTag.slice(0, 9)}`
        : 'build commit did not match production',
    };
  } catch (error) {
    return { ok: false, detail: error instanceof Error ? error.message : 'request failed' };
  }
}

function check(name, passed, detail) {
  return { name, status: passed ? 'pass' : 'block', detail };
}

async function readDeployConfig(configPath) {
  return parseConfig(await readFile(configPath, 'utf8'), configPath);
}

async function resolveTarget(release, run) {
  await requireCommand(run, 'git', ['fetch', '--quiet', '--prune', 'origin']);
  const remoteMain = await requireCommand(run, 'git', [
    'rev-parse',
    '--verify',
    'origin/main^{commit}',
  ]);
  const target =
    release === 'origin/main'
      ? remoteMain
      : await requireCommand(run, 'git', [
          'rev-parse',
          '--verify',
          '--end-of-options',
          `${release}^{commit}`,
        ]);
  if (!gitShaPattern.test(remoteMain) || !gitShaPattern.test(target)) {
    throw new Error('Git returned an invalid release SHA.');
  }
  return { remoteMain, target };
}

async function collectGitChanges(current, target, run) {
  const currentExists = await run('git', ['cat-file', '-e', `${current}^{commit}`]);
  if (currentExists.code !== 0)
    throw new Error(`Deployed commit ${current} is unavailable locally.`);
  const ancestry = await run('git', ['merge-base', '--is-ancestor', current, target]);
  const log = await requireCommand(run, 'git', [
    'log',
    '--format=%H%x09%s',
    `${current}..${target}`,
  ]);
  const changed = await requireCommand(run, 'git', ['diff', '--name-only', current, target]);
  return {
    isForward: ancestry.code === 0,
    commits: log
      ? log.split('\n').map((line) => {
          const separator = line.indexOf('\t');
          return { sha: line.slice(0, separator), subject: line.slice(separator + 1) };
        })
      : [],
    paths: changed ? changed.split('\n') : [],
  };
}

async function collectWorkflowRuns(config, target, run) {
  const output = await requireCommand(run, 'gh', [
    'run',
    'list',
    '--repo',
    config.repository,
    '--commit',
    target,
    '--limit',
    '100',
    '--json',
    'databaseId,workflowName,status,conclusion,event,headSha,url,createdAt',
  ]);
  const runs = JSON.parse(output);
  if (!Array.isArray(runs)) throw new Error('GitHub returned an invalid workflow run list.');
  return selectWorkflowRuns(runs, target);
}

export async function collectStatus(config, dependencies = {}) {
  const run = dependencies.run ?? runProcess;
  const fetchImpl = dependencies.fetch ?? fetch;
  const production = await probeProduction(config, '', run);
  const health = productionHealth(production);
  const worker = workerHealth(production);
  const publicWeb = await probePublicWeb(config, production.imageTag, fetchImpl);
  const checks = [
    check('Compose configuration', production.composeConfig === 'ok', production.composeVersion),
    check(
      'Production services',
      health.healthy,
      health.failures.join('; ') || 'all four services are healthy',
    ),
    check('Worker heartbeat', worker.healthy, worker.detail),
    check('PostgreSQL', production.postgres === 'ready', `migration ${production.migration}`),
    check('Public Web', publicWeb.ok, publicWeb.detail),
  ];
  return {
    kind: 'status',
    generatedAt: new Date().toISOString(),
    production,
    checks,
    ready: checks.every((item) => item.status === 'pass'),
  };
}

export async function collectPlan(config, release, dependencies = {}) {
  const run = dependencies.run ?? runProcess;
  const fetchImpl = dependencies.fetch ?? fetch;
  const { remoteMain, target } = await resolveTarget(release, run);
  const production = await probeProduction(config, target, run);
  const health = productionHealth(production);
  const worker = workerHealth(production);
  const publicWeb = await probePublicWeb(config, production.imageTag, fetchImpl);
  const git = await collectGitChanges(production.imageTag, target, run);
  const changes = classifyChanges(git.paths);
  const workflows = await collectWorkflowRuns(config, target, run);
  const candidateImages = applicationServices.every(
    (service) => production.candidates[service] === 'present',
  );
  const checks = [
    check(
      'Target is current main',
      target === remoteMain,
      `${target.slice(0, 9)} / main ${remoteMain.slice(0, 9)}`,
    ),
    check(
      'Production services',
      health.healthy,
      health.failures.join('; ') || 'all four services are healthy',
    ),
    check('Worker heartbeat', worker.healthy, worker.detail),
    check('Public Web', publicWeb.ok, publicWeb.detail),
    check(
      'Release advances production',
      git.isForward && target !== production.imageTag,
      `${git.commits.length} commit(s)`,
    ),
    check(
      'Main CI',
      workflows.ci?.conclusion === 'success',
      workflows.ci?.url ?? 'no completed main push CI run',
    ),
    check(
      'Container publication',
      workflows.container?.conclusion === 'success',
      workflows.container?.url ?? 'no completed workflow-triggered Container run',
    ),
    check(
      'Immutable images',
      candidateImages,
      candidateImages
        ? 'api, web and worker are present'
        : 'one or more SHA images could not be verified',
    ),
    check(
      'Database migrations',
      changes.migrations.length === 0,
      changes.migrations.join(', ') || 'no migration changes',
    ),
    check(
      'Production configuration',
      changes.productionConfig.length === 0,
      changes.productionConfig.join(', ') || 'no production config changes',
    ),
  ];

  return {
    kind: 'plan',
    generatedAt: new Date().toISOString(),
    current: production.imageTag,
    target,
    production,
    workflows,
    changes: { ...changes, paths: git.paths },
    commits: git.commits,
    checks,
    ready: checks.every((item) => item.status === 'pass'),
  };
}

export function renderReport(report) {
  const lines = [
    `HeyBlog production ${report.kind}`,
    `Result: ${report.ready ? 'READY' : 'BLOCKED'}`,
  ];
  if (report.kind === 'status') {
    lines.push(`Current: ${report.production.imageTag}`);
  } else {
    lines.push(
      `Current: ${report.current}`,
      `Target:  ${report.target}`,
      `Commits: ${report.commits.length}`,
    );
  }
  lines.push(`Migration: ${report.production.migration}`, '', 'Checks:');
  for (const item of report.checks) {
    lines.push(`[${item.status.toUpperCase()}] ${item.name}: ${item.detail}`);
  }
  if (report.kind === 'plan') {
    lines.push(
      '',
      'This command was read-only; no image was pulled and no production state changed.',
    );
  }
  return lines.join('\n');
}

async function main() {
  try {
    const options = parseArguments(process.argv.slice(2));
    const config = await readDeployConfig(options.configPath);
    const report =
      options.command === 'status'
        ? await collectStatus(config)
        : await collectPlan(config, options.release);
    console.log(options.json ? JSON.stringify(report, null, 2) : renderReport(report));
    if (!report.ready) process.exitCode = 2;
  } catch (error) {
    console.error(
      `Production deploy check failed: ${error instanceof Error ? error.message : error}`,
    );
    process.exitCode = 1;
  }
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  await main();
}
