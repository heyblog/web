import { mkdirSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

import { localCertificate } from './certificate.ts';
import { start } from './server.ts';

const [mode, apiPort, cf, eo] = process.argv.slice(2);
const ports = { api: Number(apiPort), CF: Number(cf), EO: Number(eo) };
const directory = join(import.meta.dirname, '../.dev');
const session = join(directory, 'session.json');

try {
  if (!['mock', 'live'].includes(mode)) throw new Error();
  const { key, cert } = localCertificate();
  const stop = await start({
    mode,
    ports,
    api: { internal: 'http://127.0.0.1:10206', external: 'http://127.0.0.1:10201' },
    directory,
    cert,
    key,
  });
  mkdirSync(directory, { recursive: true, mode: 0o700 });
  const info = { pid: process.pid, mode, ports, cert };
  writeFileSync(session, JSON.stringify(info), { mode: 0o600 });
  process.on('exit', () => rmSync(session, { force: true }));
  function close() {
    stop();
    process.disconnect?.();
  }
  process.once('SIGINT', close);
  process.once('SIGTERM', close);
  process.once('disconnect', stop);
  process.send?.(info);
  console.log(
    `Edge ${mode} · API https://127.0.0.1:${ports.api} · CF https://127.0.0.1:${ports.CF}/v1/execute · EO https://127.0.0.1:${ports.EO}/v1/execute`,
  );
} catch {
  console.error(
    'Cannot start local Edge. Check the HTTPS ports, OpenSSL and write access to apps/edge/.dev.',
  );
  process.exit(1);
}
