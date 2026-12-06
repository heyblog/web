import node from '@astrojs/node';
import type { AstroIntegration } from 'astro';

import { loadWebServerConfig } from '../../config.server.ts';

export function webNodeAdapter(): AstroIntegration {
  const adapter = node({ mode: 'standalone' });
  const configure = adapter.hooks['astro:config:done'];

  return {
    ...adapter,
    hooks: {
      ...adapter.hooks,
      'astro:server:setup': () => {
        loadWebServerConfig();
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
