import { execFileSync, spawn } from 'node:child_process';
import { once } from 'node:events';
import { existsSync, readFileSync } from 'node:fs';
import { createServer } from 'node:net';
import { join } from 'node:path';
import { parseEnv } from 'node:util';

const root = join(import.meta.dirname, '..');
const host = '127.0.0.1';
const applicationPorts = [10001, 10006, 10101, 10106, 10201, 10206, 10301];
const session = join(root, 'apps/edge/.dev/session.json');

export function developmentPorts(env) {
  const ports = ['api', 'cf', 'eo'].map((name, i) => {
    const key = `EDGE_DEV_${name.toUpperCase()}_PORT`;
    const raw = env[key] || ['8443', '10401', '10406'][i];
    if (!/^\d{4,5}$/u.test(raw) || Number(raw) < 1024 || Number(raw) > 65535)
      throw new Error(`${key} must be a port from 1024 to 65535.`);
    return Number(raw);
  });
  if (new Set([...ports, ...applicationPorts]).size !== ports.length + applicationPorts.length)
    throw new Error('Use distinct development ports for all listeners.');
  return ports;
}

export function applicationEnvironment(app, env, local) {
  const selected = Object.fromEntries(
    Object.entries(env).filter(([key]) => {
      switch (app) {
        case 'api':
          return key.startsWith('API_') || key.startsWith('AWS_');
        case 'worker':
          return ['TASK_WORKER_API_URL', 'API_TASK_WORKER_TOKEN', 'HEYBLOG_BUILD_COMMIT'].includes(
            key,
          );
        case 'web':
          return (
            [
              'WEB_API_BASE_URL',
              'AUTH_API_BASE_URL',
              'API_AUTH_WEB_TOKEN',
              'API_WEB_TOKEN',
              'GITHUB_TOKEN',
            ].includes(key) || key.startsWith('WEB_BUILD_')
          );
        case 'compose':
          return /^(POSTGRES_|REDIS_HOST_PORT$|MAILPIT_|DOCKER_)/u.test(key);
        default:
          return false;
      }
    }),
  );
  if (local && (app === 'api' || app === 'worker')) {
    selected.EDGE_DEV_MODE = local.mode;
    selected.EDGE_DEV_CERT = local.cert;
    selected.EDGE_DEV_CF_PORT = String(local.ports.CF);
    selected.EDGE_DEV_EO_PORT = String(local.ports.EO);
    if (app === 'api') selected.API_PUBLIC_ORIGIN = `https://${host}:${local.ports.api}`;
  }
  return selected;
}

async function checkPort(port) {
  const server = createServer();
  try {
    server.listen(port, host);
    await once(server, 'listening');
  } catch {
    throw new Error(
      `Cannot bind ${host}:${port}. Stop the conflicting service or change the development port.`,
    );
  } finally {
    server.close();
  }
}

function currentEdge() {
  if (!existsSync(session)) return;
  try {
    const info = JSON.parse(readFileSync(session, 'utf8'));
    if (!Number.isSafeInteger(info.pid) || info.pid <= 0 || !['mock', 'live'].includes(info.mode))
      throw new Error();
    process.kill(info.pid, 0);
    return info;
  } catch (error) {
    if (error?.code === 'ENOENT' || error?.code === 'ESRCH') return;
    throw new Error('Cannot read the local Edge session. Restart the Edge development server.', {
      cause: error,
    });
  }
}

async function run() {
  const [task, flag] = process.argv.slice(2);
  const full = task === 'full';
  const edge = full || task === 'edge';
  if (
    !['api', 'web', 'preview', 'worker', 'full', 'edge'].includes(task) ||
    (flag && (!edge || flag !== '--live'))
  )
    throw new Error('Unknown development task or option.');
  const file = join(root, '.env.development');
  const env = {
    ...parseEnv(readFileSync(existsSync(file) ? file : file + '.example', 'utf8')),
    ...process.env,
  };
  const base = Object.fromEntries(
    Object.entries(process.env).filter(([key]) =>
      /^(PATH|HOME|USER|SHELL|LANG|LC_.*|TERM|COLORTERM|TZ|TMPDIR|XDG_.*|PNPM_HOME|GOPATH|GOROOT|GOCACHE|GOMODCACHE|MISE_.*)$/u.test(
        key,
      ),
    ),
  );
  const children = new Set();
  let stopping = false;
  const stop = () => {
    if (stopping) return;
    stopping = true;
    for (const child of children) {
      if (child.pid)
        try {
          process.kill(-child.pid, 'SIGTERM');
        } catch (error) {
          if (error?.code !== 'ESRCH') console.error('Unable to stop a development process group.');
        }
    }
  };
  process.once('SIGINT', stop);
  process.once('SIGTERM', stop);
  function launch(app, cmd, args, extra = {}) {
    const child = spawn(cmd, args, {
      cwd: join(root, 'apps', app),
      env: { ...base, ...extra },
      stdio: app === 'edge' ? ['inherit', 'inherit', 'inherit', 'ipc'] : 'inherit',
      detached: true,
    });
    children.add(child);
    child.on('error', () => {
      console.error(`Unable to start ${app}.`);
      process.exitCode = 1;
      stop();
    });
    child.once('exit', (code) => {
      children.delete(child);
      if (!stopping) {
        process.exitCode = code ?? 1;
        stop();
      }
    });
    return child;
  }
  let local;
  if (edge) {
    const ports = developmentPorts(env);
    for (const port of full ? [...applicationPorts, ...ports] : ports) await checkPort(port);
    if (full) {
      execFileSync(
        'docker',
        [
          'compose',
          '-f',
          'infra/docker/docker-compose.env.yaml',
          'up',
          '-d',
          '--wait',
          '--wait-timeout',
          '120',
        ],
        {
          cwd: root,
          stdio: 'inherit',
          env: {
            ...base,
            ...applicationEnvironment('compose', env),
            COMPOSE_DISABLE_ENV_FILE: '1',
          },
        },
      );
    }
    if (stopping) return;
    const child = launch('edge', process.execPath, [
      'dev/main.mjs',
      flag ? 'live' : 'mock',
      ...ports.map(String),
    ]);
    local = await Promise.race([
      once(child, 'message').then(([info]) => info),
      once(child, 'exit').then(() => null),
    ]);
    if (!local || stopping) return;
  } else if (task === 'api' || task === 'worker') local = currentEdge();
  for (const name of full ? ['api', 'worker', 'web'] : edge ? [] : [task]) {
    const app = name === 'preview' ? 'web' : name;
    const settings = applicationEnvironment(app, env, local);
    if (app === 'web') launch(app, 'pnpm', [name === 'preview' ? 'preview' : 'dev'], settings);
    else launch(app, 'go', ['run', '.'], settings);
  }
}

if (import.meta.main) {
  try {
    await run();
  } catch (error) {
    console.error(
      error instanceof Error && !('code' in error) && !('cmd' in error)
        ? error.message
        : 'Development startup failed. Check the scenario configuration and Docker services.',
    );
    process.exitCode = 1;
  }
}
