import { readFile } from 'node:fs/promises';

import { z } from 'zod';

import {
  checkedBundle,
  deploymentEnvironment,
  fail,
  providerRequest,
  requiredSetting,
} from './deployment-env.mjs';

const env = deploymentEnvironment({
  CLOUDFLARE_ACCOUNT_ID: requiredSetting.pipe(
    z.string().regex(/^[a-zA-Z0-9]+$/u, 'must contain only letters and digits'),
  ),
  CLOUDFLARE_API_TOKEN: requiredSetting,
  CLOUDFLARE_WORKER_NAME: requiredSetting.pipe(
    z.string().regex(/^[a-z0-9-]+$/u, 'must contain only lowercase letters, digits and hyphens'),
  ),
});
const metadata = await readFile('cloudflare.json', 'utf8')
  .then((raw) =>
    z
      .strictObject({
        main_module: z.literal('cloudflare.mjs'),
        compatibility_date: z.iso.date(),
        compatibility_flags: z
          .array(z.string())
          .refine((flags) => flags.includes('global_fetch_strictly_public')),
        bindings: z.array(z.unknown()).length(0),
      })
      .parse(JSON.parse(raw)),
  )
  .catch(() =>
    fail(
      'Check cloudflare.json. Use cloudflare.mjs, a compatibility date, global_fetch_strictly_public and no private bindings.',
    ),
  );
const bundle = await checkedBundle('cloudflare', env.EDGE_JWKS_URL);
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
            name: 'EDGE_JWKS_URL',
            text: env.EDGE_JWKS_URL,
          },
        ],
      }),
    ],
    { type: 'application/json' },
  ),
);
body.set(
  'cloudflare.mjs',
  new Blob([bundle], { type: 'application/javascript+module' }),
  'cloudflare.mjs',
);
await providerRequest(
  'Cloudflare deployment',
  `https://api.cloudflare.com/client/v4/accounts/${env.CLOUDFLARE_ACCOUNT_ID}/workers/scripts/${env.CLOUDFLARE_WORKER_NAME}`,
  {
    method: 'PUT',
    headers: { Authorization: `Bearer ${env.CLOUDFLARE_API_TOKEN}` },
    body,
  },
  (result) => result?.success === true,
);
console.log('Updated Cloudflare worker. Verify its Custom Domain before enabling tasks.');
