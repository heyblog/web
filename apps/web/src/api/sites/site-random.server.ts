import {
  type ApiJsonDependencies,
  type ApiJsonResult,
  fetchApiJson,
} from '../transport/client.server.ts';

import { parseRandomSite, type RandomSiteView } from './site-random.types.ts';

export async function loadRandomSite(
  search: string,
  request?: Request,
  dependencies: ApiJsonDependencies = {},
): Promise<ApiJsonResult<RandomSiteView>> {
  const result = await fetchApiJson<unknown>(`/api/web/public/sites/random${search}`, {
    ...dependencies,
    request,
    signal: request?.signal,
  });
  if (result.kind !== 'success') return result;
  const data = parseRandomSite(result.data);
  return data ? { kind: 'success', data } : { kind: 'unavailable' };
}
