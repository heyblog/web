import { readFile } from 'node:fs/promises';

import { z } from 'zod';

import { trustedPublicKeysSchema } from '../src/jwt.ts';

import { deploymentEnvironment, requiredSetting } from './deployment-env.mjs';

const env = deploymentEnvironment({
  CLOUDFLARE_ACCOUNT_ID: requiredSetting.pipe(
    z.string().regex(/^[a-zA-Z0-9]+$/u, 'must contain only letters and digits'),
  ),
  CLOUDFLARE_API_TOKEN: requiredSetting,
  CLOUDFLARE_WORKER_NAME: requiredSetting.pipe(
    z.string().regex(/^[a-z0-9-]+$/u, 'must contain only lowercase letters, digits and hyphens'),
  ),
  EDGE_TRUSTED_PUBLIC_KEYS: requiredSetting.pipe(
    z
      .string()
      .transform((value) => JSON.parse(value))
      .pipe(trustedPublicKeysSchema)
      .transform((value) => JSON.stringify(value)),
  ),
});
const metadata = z
  .object({
    main_module: z.string(),
    compatibility_date: z.string(),
    compatibility_flags: z.array(z.string()),
    bindings: z.array(z.unknown()).length(0),
  })
  .parse(JSON.parse(await readFile('cloudflare.json', 'utf8')));
if (!metadata.compatibility_flags.includes('global_fetch_strictly_public'))
  throw new Error('Cloudflare public-only egress must be enabled.');
const body = new FormData();
body.set(
  'metadata',
  new Blob(
    [
      JSON.stringify({
        ...metadata,
        bindings: [
          {
            type: 'secret_text',
            name: 'EDGE_TRUSTED_PUBLIC_KEYS',
            text: env.EDGE_TRUSTED_PUBLIC_KEYS,
          },
        ],
      }),
    ],
    { type: 'application/json' },
  ),
);
body.set(
  'cloudflare.mjs',
  new Blob([await readFile('dist/cloudflare.mjs')], { type: 'application/javascript+module' }),
  'cloudflare.mjs',
);
const response = await fetch(
  `https://api.cloudflare.com/client/v4/accounts/${env.CLOUDFLARE_ACCOUNT_ID}/workers/scripts/${env.CLOUDFLARE_WORKER_NAME}`,
  {
    method: 'PUT',
    headers: { Authorization: `Bearer ${env.CLOUDFLARE_API_TOKEN}` },
    body,
    signal: AbortSignal.timeout(60000),
    redirect: 'error',
  },
);
const result = z.object({ success: z.boolean() }).safeParse(await response.json());
if (!response.ok || !result.success || !result.data.success)
  throw new Error(
    `Cloudflare deployment rejected (HTTP ${response.status}); inspect the provider dashboard.`,
  );
console.log('Updated Cloudflare worker. Verify its Custom Domain before enabling tasks.');
