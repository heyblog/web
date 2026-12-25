import type { AuditAction, AuditIntent } from '../../api/site-submission/site-submission.types.ts';

export const claimMethodLabels = {
  BLOGSCLUB: 'BlogsClub 快速认证',
  DNS_TXT: 'DNS TXT',
  META: '页面 meta',
  FILE: '验证文件',
  MANUAL: '人工验证',
} as const;
export const claimStatusLabels = {
  PENDING: '待验证',
  VERIFIED: '已认证',
  REJECTED: '未通过',
  CANCELLED: '已取消',
} as const;
export const auditStatusLabels = {
  PENDING: '待审核',
  APPROVED: '已通过',
  CLOSED: '已自动关闭',
  REJECTED: '未通过',
} as const;
export const auditIntentLabels = {
  CREATE: '新增收录',
  UPDATE: '资料修改',
  DELETE: '下架站点',
  RESTORE: '恢复上架',
  RELIST: '重新收录',
  RECLASSIFY: '收录为博客',
} as const satisfies Record<AuditIntent, string>;

export function auditLabel(request: {
  readonly action: AuditAction;
  readonly intent?: AuditIntent;
}): string {
  return auditIntentLabels[request.intent ?? request.action];
}

export class SiteManagementProblem extends Error {}
export async function managementError(response: Response): Promise<string> {
  if (response.status === 401) return '登录已过期，请重新登录。';
  if (response.status === 403) return '当前账号无权执行此操作。';
  if (response.status === 409) return '状态已变化，请刷新后重试。';
  if (response.status === 429) return '操作过于频繁，请稍后重试。';
  if (response.status >= 500) return '服务暂时不可用，请稍后重试。';
  return '操作未完成，请检查填写内容和验证配置后重试。';
}
