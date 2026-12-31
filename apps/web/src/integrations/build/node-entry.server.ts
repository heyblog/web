import '../../check-environment.server.ts';

import { loadRuntimeConfig } from '../../config.server.ts';
import { authPort, webPort } from '../../shared/origins.server.ts';

import { acceptRequest, listen } from './listeners.server.ts';

const { handler } = await import('@astrojs/node/server.js');
const { host } = loadRuntimeConfig();

const serve: Parameters<typeof listen>[0] = (req, res) => {
  if (acceptRequest(req, res)) void handler(req, res);
};

const web = await listen(serve, host, webPort);
try {
  await listen(serve, host, authPort);
} catch (error) {
  web.close();
  throw error;
}
