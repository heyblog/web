import node from '@astrojs/node';
import type { AstroIntegration } from 'astro';

import { loadWebServerConfig } from '../../config.server.ts';
import { authPort } from '../../shared/origins.server.ts';

import { acceptRequest, listen } from './listeners.server.ts';

export function webNodeAdapter(): AstroIntegration {
  const adapter = node({ mode: 'standalone' });
  const configure = adapter.hooks['astro:config:done'];

  return {
    ...adapter,
    hooks: {
      ...adapter.hooks,
      'astro:server:setup': async ({ server }) => {
        loadWebServerConfig();
        if (!server.httpServer) return;
        server.middlewares.use((req, res, next) => {
          if (acceptRequest(req, res, true)) next();
        });
        const auth = await listen(server.middlewares, '127.0.0.1', authPort);
        server.httpServer.once('close', () => auth.close());
      },
      'astro:config:done': (context) =>
        configure?.({
          ...context,
          setAdapter: (settings) =>
            context.setAdapter({
              ...settings,
              serverEntrypoint: new URL('./node-entry.server.ts', import.meta.url),
            }),
        }),
    },
  };
}
