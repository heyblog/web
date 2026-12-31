// @ts-check
import mdx from '@astrojs/mdx';
import svelte from '@astrojs/svelte';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig } from 'astro/config';

import { buildMetadataIntegration } from './src/integrations/build/build-metadata';
import { webNodeAdapter } from './src/integrations/build/node-adapter';
import { webPort } from './src/shared/origins.server';
import { siteConfig } from './src/site.config';

// https://astro.build/config
export default defineConfig({
  adapter: webNodeAdapter(),
  server: {
    host: '127.0.0.1',
    port: webPort,
  },
  output: 'server',
  site: siteConfig.url,
  markdown: {
    syntaxHighlight: 'prism',
  },
  prefetch: {
    prefetchAll: true,
    defaultStrategy: 'hover',
  },
  security: {
    // HTTPS default ports normalize to an empty string in Astro's URL matching.
    allowedDomains: [
      { protocol: 'https', hostname: 'www.heyblog.net' },
      { protocol: 'https', hostname: 'auth.heyblog.net' },
      { protocol: 'http', hostname: '127.0.0.1', port: '10001' },
      { protocol: 'http', hostname: '127.0.0.1', port: '10101' },
    ],
    csp: {
      directives: [
        "default-src 'self'",
        "base-uri 'none'",
        "connect-src 'self' https://cloudflareinsights.com https://*.google-analytics.com https://*.analytics.google.com https://*.googletagmanager.com",
        "font-src 'self' data:",
        "form-action 'self'",
        "frame-ancestors 'none'",
        "frame-src 'none'",
        "img-src 'self' data: https://*.google-analytics.com https://*.googletagmanager.com",
        "manifest-src 'self'",
        "object-src 'none'",
        'upgrade-insecure-requests',
      ],
      scriptDirective: {
        resources: [
          "'self'",
          'https://static.cloudflareinsights.com/beacon.min.js',
          'https://www.googletagmanager.com/gtag/js',
        ],
      },
    },
  },
  vite: {
    // Both sites use the Vite WebSocket on the main development server.
    server: { strictPort: true, ws: { clientPort: webPort } },
    optimizeDeps: {
      // Worker imports are not discovered by the initial page scan.
      // Prebundle them before late discovery can invalidate the dev toolbar's module ID.
      include: [
        '@tabler/icons-svelte',
        'd3-force-3d',
        'graphology',
        'graphology-shortest-path/unweighted.js',
        'marked',
      ],
    },
    plugins: [
      tailwindcss(),
      {
        name: 'heyblog:qrcode-dev',
        apply: 'serve',
        // Keep Astro's dev runtime in one module graph; bundle QRCode only for deployment.
        config: () => ({ ssr: { external: ['qrcode'] } }),
      },
    ],
    ssr: {
      noExternal: ['@resvg/resvg-wasm', 'qrcode', 'pngjs', 'marked'],
    },
  },
  integrations: [buildMetadataIntegration(), svelte(), mdx()],
});
