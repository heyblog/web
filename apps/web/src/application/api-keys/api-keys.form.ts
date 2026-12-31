import { isApiClientScope } from '../../api/api-keys/api-keys.types.ts';
import { apiClientScopesByAudience } from '../../api/api-keys/api-keys.types.ts';
import { type ApiClientScope } from '../../api/api-keys/api-keys.types.ts';
import { type ApiClientAudience } from '../../api/api-keys/api-keys.types.ts';

export const apiClientScopeLabels: Readonly<Record<ApiClientScope, string>> = {
  'site_check.read': '站点巡检与预览',
  'site_check.write': '提交站点巡检结果',
  'site_check.edit': '手动编辑站点资料（需同时授权提交站点巡检结果）',
  'example.call': '示例接口调用',
};

export function defaultApiClientScopes(audience: ApiClientAudience): ApiClientScope[] {
  return apiClientScopesByAudience[audience].filter((scope) => scope === 'example.call');
}

export function selectedApiClientScopes(data: FormData): readonly ApiClientScope[] {
  return data.getAll('scopes').filter(isApiClientScope);
}
