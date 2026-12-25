import { isRecord } from '../announcements/announcements.types.ts';
import {
  type ApiJsonDependencies,
  type ApiJsonResult,
  fetchApiJson,
} from '../transport/client.server.ts';

import { buildSiteDirectorySearchParams } from './site-directory.params.ts';
import type {
  SiteDirectoryOptions,
  SiteDirectoryQuery,
  SiteDirectoryView,
} from './site-directory.types.ts';

export function loadSiteDirectory(
  query: SiteDirectoryQuery,
  request?: Request,
): Promise<ApiJsonResult<SiteDirectoryView>> {
  const parameters = buildSiteDirectorySearchParams(query);
  return fetchApiJson<SiteDirectoryView>(`/api/web/public/sites?${parameters.toString()}`, {
    request,
    signal: request?.signal,
  });
}

function isOption(value: unknown): boolean {
  return (
    isRecord(value) &&
    typeof value.label === 'string' &&
    typeof value.value === 'string' &&
    Number.isSafeInteger(value.normalCount) &&
    Number.isSafeInteger(value.abnormalCount) &&
    (value.id === undefined || typeof value.id === 'string')
  );
}
function isDirectoryOptions(value: unknown): value is SiteDirectoryOptions {
  return (
    isRecord(value) &&
    Array.isArray(value.classifications) &&
    value.classifications.every(
      (item: unknown) =>
        isRecord(item) &&
        isOption(item) &&
        Array.isArray(item.children) &&
        item.children.every(isOption),
    ) &&
    [value.tertiaryTags, value.technologies, value.warnings].every(
      (items) => Array.isArray(items) && items.every(isOption),
    )
  );
}
export async function loadSiteDirectoryOptions(
  request?: Request,
  dependencies: ApiJsonDependencies = {},
): Promise<ApiJsonResult<SiteDirectoryOptions>> {
  const result = await fetchApiJson<unknown>('/api/web/public/sites/options', {
    ...dependencies,
    request,
    signal: request?.signal,
  });
  if (result.kind !== 'success') return result;
  return isDirectoryOptions(result.data)
    ? { kind: 'success', data: result.data }
    : { kind: 'unavailable' };
}
