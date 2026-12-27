import { createHash, createHmac } from 'node:crypto';

import { z } from 'zod';

import {
  checkedBundle,
  deploymentEnvironment,
  providerRequest,
  requiredSetting,
} from './deployment-env.mjs';

const env = deploymentEnvironment({
  TENCENT_SECRET_ID: requiredSetting,
  TENCENT_SECRET_KEY: requiredSetting,
  EDGEONE_ZONE_ID: requiredSetting,
  EDGEONE_FUNCTION_ID: requiredSetting,
});
const bundle = await checkedBundle('edgeone', env.EDGE_JWKS_URL);
const functionBody = JSON.stringify({
  ZoneId: env.EDGEONE_ZONE_ID,
  FunctionId: env.EDGEONE_FUNCTION_ID,
  Content: bundle.toString('utf8'),
});
const digest = (value) => createHash('sha256').update(value).digest('hex');
const hmac = (key, value) => createHmac('sha256', key).update(value).digest();
const success = z.object({ Response: z.object({ Error: z.never().optional() }) });
async function call(action, body) {
  const timestamp = Math.floor(Date.now() / 1000);
  const date = new Date(timestamp * 1000).toISOString().slice(0, 10);
  const canonical = `POST\n/\n\ncontent-type:application/json; charset=utf-8\nhost:teo.tencentcloudapi.com\n\ncontent-type;host\n${digest(body)}`;
  const scope = `${date}/teo/tc3_request`;
  const stringToSign = `TC3-HMAC-SHA256\n${timestamp}\n${scope}\n${digest(canonical)}`;
  const key = hmac(hmac(hmac(`TC3${env.TENCENT_SECRET_KEY}`, date), 'teo'), 'tc3_request');
  const signature = createHmac('sha256', key).update(stringToSign).digest('hex');
  await providerRequest(
    `EdgeOne ${action}`,
    'https://teo.tencentcloudapi.com/',
    {
      method: 'POST',
      headers: {
        Authorization: `TC3-HMAC-SHA256 Credential=${env.TENCENT_SECRET_ID}/${scope}, SignedHeaders=content-type;host, Signature=${signature}`,
        'Content-Type': 'application/json; charset=utf-8',
        'X-TC-Action': action,
        'X-TC-Version': '2022-09-01',
        'X-TC-Timestamp': String(timestamp),
      },
      body,
    },
    (result) => success.safeParse(result).success,
  );
}
await call('ModifyFunction', functionBody);
await call(
  'HandleFunctionRuntimeEnvironment',
  JSON.stringify({
    ZoneId: env.EDGEONE_ZONE_ID,
    FunctionId: env.EDGEONE_FUNCTION_ID,
    Operation: 'setEnvironmentVariable',
    EnvironmentVariables: [{ Key: 'EDGE_JWKS_URL', Value: env.EDGE_JWKS_URL, Type: 'secret' }],
  }),
);
console.log(
  'Updated EdgeOne function and JWKS URL. Verify the HTTPS trigger and execution location before enabling tasks.',
);
