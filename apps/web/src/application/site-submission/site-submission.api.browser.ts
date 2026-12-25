import { accountRequest } from '../../api/site-management/site-management.browser.ts';
import { parseSiteAvailability } from '../../api/site-submission/site-availability.types.ts';
import {
  type BrowserRequestOptions,
  readSubmissionProblem,
  requestSiteAvailability,
  submitSite,
} from '../../api/site-submission/site-submission.browser.ts';
import type {
  AuditAction,
  SiteAvailability,
  SiteSearchResult,
  SubmissionResult,
} from '../../api/site-submission/site-submission.types.ts';

import { buildSubmissionPayload, type EditableSubmission } from './site-submission.browser.ts';

const fallbackProblemMessage = '请求失败，请稍后重试。';

const problemMessages: Readonly<Record<string, string>> = {
  site_owned: '该站点已认证，仅站长可在个人区提交变更。',
  site_removed: '站点已下架，请先恢复上架。',
  former_owner_required: '原站长可在个人区申请恢复上架。其他人请从新增收录入口申请重新收录。',
  self_review: '你参与了这条申请，请由其他审核员处理。',
  annotation_conflict: '站点或关联资料已有变化，请刷新核对后再操作。',
  invalid_submission: '请检查当前步骤中标出的内容。',
  site_url_purpose_conflict: '地址重复，请修改地址或清空可选项。友链页可以与主页共用地址。',
  invalid_site_address: '请填写有效的 HTTP 或 HTTPS 主页地址。',
  site_address_conflict: '该主页地址已被其他站点使用，请核对并修改地址。',
  audit_not_found: '查询凭证无效或申请不存在。',
  site_not_found: '未找到该站点。',
  site_ownership_required: '当前账号已无权编辑该站点，请重新认证站点。',
  site_ownership_changed: '站点归属已变化，请刷新站点资料后重试。',
  verified_site_address_required: '请先在“验证新地址”中认证新的主页地址，再提交修改。',
  site_already_removed: '该站点已下架。',
  site_not_removed: '该站点当前无需恢复。',
  audit_already_reviewed: '该申请已处理，请刷新页面。',
  site_classified_after_submission: '提交后，该站点已被标注为非博客。请拒绝本次申请。',
  site_not_blog: '该站点当前未被确认为博客。',
  site_revision_changed: '站点资料已变化，请刷新后重新核对。',
  audit_conflicts_unresolved: '站点资料已变化，请刷新后重新核对。',
  taxonomy_permission_required: '当前账号无权新建分类或技术条目。',
  taxonomy_metadata_required: '请补全新程序或技术条目的资料。',
  invalid_tag: '所选标签已不可用，请刷新后重新选择。',
  invalid_component: '所选程序或技术已不可用，请刷新后重试。',
  invalid_program_dependency: '程序技术栈包含无效或循环依赖。',
  program_already_exists: '该程序已存在，请改为选择目录中的程序。',
  submission_no_changes: '未检测到可提交的修改。',
  submission_pending: '该站点已有待审核申请，请先查询处理进度。',
  review_comment_required: '驳回时请填写审核意见。',
  review_draft_stale: '修正稿所依据的站点资料已变化，请刷新后重新核对并保存修正稿。',
  review_draft_changed: '修正稿已被其他审核者更新，请刷新后继续。',
  review_draft_forbidden: '当前申请不支持批准前修正。',
  forbidden: '你没有执行此操作的权限。',
  request_too_large: '提交内容过大。',
  unsupported_media_type: '提交格式不受支持。',
  bad_gateway: '服务暂时不可用，请稍后重试。',
  internal_error: '服务暂时不可用，请稍后重试。',
};

export class SiteSubmissionProblem extends Error {
  readonly code: string;

  constructor(code: string, message: string) {
    super(message);
    this.code = code;
    this.name = 'SiteSubmissionProblem';
  }
}

export async function submissionProblem(response: Response): Promise<SiteSubmissionProblem> {
  const problem = await readSubmissionProblem(response);
  const message = problemMessages[problem.code] ?? fallbackProblemMessage;
  return new SiteSubmissionProblem(problem.code, message);
}

export async function problemDetail(response: Response): Promise<string> {
  return (await submissionProblem(response)).message;
}

export async function submitForm(
  action: AuditAction,
  form: EditableSubmission,
  options: BrowserRequestOptions & {
    readonly accountEndpoint?: string;
    readonly relist?: boolean;
  } = {},
): Promise<SubmissionResult> {
  const payload = {
    ...buildSubmissionPayload(form, action),
    ...(options.relist ? { relist: true } : {}),
  };
  const response = options.accountEndpoint
    ? await accountRequest(options.accountEndpoint, {
        method: 'POST',
        body: payload,
        signal: options.signal,
        fetch: options.fetch,
      })
    : await submitSite({ action, siteShortID: form.siteShortId, payload }, options);
  if (!response.ok) throw await submissionProblem(response);
  return (await response.json()) as SubmissionResult;
}

export async function checkSiteAvailability(
  url: string,
  options: BrowserRequestOptions & { readonly currentSiteShortID?: string } = {},
): Promise<SiteAvailability> {
  const response = await requestSiteAvailability(url, options);
  if (!response.ok) throw await submissionProblem(response);
  const availability = parseSiteAvailability(await response.json());
  if (
    options.currentSiteShortID &&
    availability.existing_site?.short_id === options.currentSiteShortID
  )
    return { available: true };
  return availability;
}

export function siteAvailabilityTarget(site: SiteSearchResult): string {
  const action = site.visibility === 'REMOVED' ? 'restore' : 'update';
  return '/site/submissions/' + action + '?short_id=' + encodeURIComponent(site.short_id);
}
