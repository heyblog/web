import type { AuditAction } from '../../api/site-submission/site-submission.types.ts';
import { utf8Length } from '../../shared/text-length.ts';

import type {
  EditableSubmission,
  ProgramDraft,
  SiteDetailsDraft,
  SiteLocationsDraft,
} from './site-submission.browser.ts';

export interface StepValidation {
  readonly valid: boolean;
  readonly message: string;
  readonly field?: string;
}

export interface AccountSubmissionContact {
  readonly name: string;
  readonly email: string | null;
}

export interface AuxiliaryURLValidation {
  readonly feedMessages: Readonly<Record<string, string>>;
  readonly sitemapMessage: string;
  readonly linkPageMessage: string;
}

const siteShortIDPattern = /^[0-9A-Za-z]{9}$/;

export function isSiteShortID(value: string): boolean {
  return siteShortIDPattern.test(value);
}

function isHTTPURL(value: string): boolean {
  try {
    const parsed = new URL(value);
    return (
      /^https?:\/\//iu.test(value) &&
      Boolean(parsed.hostname) &&
      !parsed.username &&
      !parsed.password
    );
  } catch {
    return false;
  }
}

function cleanRootRelativePath(value: string): string {
  const segments: string[] = [];
  for (const segment of value.split('/')) {
    if (!segment || segment === '.') continue;
    if (segment === '..') {
      segments.pop();
      continue;
    }
    segments.push(segment);
  }
  return `/${segments.join('/')}`;
}

function pathWithinBase(candidate: string, base: string): boolean {
  return base === '/' || candidate === base || candidate.startsWith(`${base}/`);
}

function normalizedHostname(url: URL): string {
  return url.hostname.endsWith('.') ? url.hostname.slice(0, -1) : url.hostname;
}

function normalizedLocationKey(value: string, siteURL: string): string | null {
  try {
    const site = new URL(siteURL.trim());
    if (site.protocol !== 'http:' && site.protocol !== 'https:') return null;
    const basePath = cleanRootRelativePath(site.pathname);
    const trimmed = value.trim();
    if (!trimmed || trimmed.startsWith('//')) return null;

    let parsed: URL;
    try {
      parsed = new URL(trimmed);
    } catch {
      const base = new URL(site.origin);
      base.pathname = `${basePath === '/' ? '' : basePath}/`;
      parsed = new URL(trimmed, base);
      const resolvedPath = cleanRootRelativePath(parsed.pathname);
      if (!trimmed.startsWith('/') && !pathWithinBase(resolvedPath, basePath)) return null;
    }
    if (
      (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') ||
      parsed.username ||
      parsed.password
    )
      return null;

    parsed.hash = '';
    const pathname = cleanRootRelativePath(parsed.pathname);
    if (normalizedHostname(parsed) === normalizedHostname(site) && parsed.port === '')
      return pathname + parsed.search;
    parsed.hostname = normalizedHostname(parsed);
    parsed.pathname = pathname;
    return parsed.toString();
  } catch {
    return null;
  }
}

export function validateAuxiliaryURLs(
  form: SiteLocationsDraft,
  separatePurposes = false,
): AuxiliaryURLValidation {
  const homepageKey = normalizedLocationKey(form.url, form.url);
  const feedMessages: Record<string, string> = {};
  const feedIDsByKey = new Map<string, string>();

  for (const feed of form.feeds) {
    if (!feed.url.trim()) continue;
    const key = normalizedLocationKey(feed.url, form.url);
    if (key === null) {
      feedMessages[feed.id] = '请填写有效的 HTTP、HTTPS 或站内相对 Feed 地址。';
      continue;
    }
    if (key === homepageKey) {
      feedMessages[feed.id] = 'Feed 地址不能与主页地址相同。';
      continue;
    }
    const duplicateID = feedIDsByKey.get(key);
    if (duplicateID) {
      feedMessages[duplicateID] = 'Feed 地址不能重复。';
      feedMessages[feed.id] = 'Feed 地址不能重复。';
      continue;
    }
    feedIDsByKey.set(key, feed.id);
  }

  const resourceMessage = (field: 'sitemap' | 'linkPage'): string => {
    const value = form[field];
    if (!value.trim()) return '';
    const fieldName = field === 'sitemap' ? 'Sitemap 地址' : '友链页地址';
    const key = normalizedLocationKey(value, form.url);
    if (key === null) return `请填写有效的 HTTP、HTTPS 或站内相对${fieldName}。`;
    if (field === 'sitemap' && key === homepageKey) return 'Sitemap 地址不能与主页地址相同。';
    return '';
  };
  let sitemapMessage = resourceMessage('sitemap');
  let linkPageMessage = resourceMessage('linkPage');
  const sitemapKey = normalizedLocationKey(form.sitemap, form.url);
  const linkPageKey = normalizedLocationKey(form.linkPage, form.url);
  if (
    !sitemapMessage &&
    !linkPageMessage &&
    form.sitemap.trim() &&
    form.linkPage.trim() &&
    sitemapKey === linkPageKey
  ) {
    sitemapMessage = 'Sitemap 和友链页不能使用同一地址。';
    linkPageMessage = sitemapMessage;
  }

  if (separatePurposes) {
    const sitemapFeed = sitemapKey && feedIDsByKey.get(sitemapKey);
    if (sitemapFeed) {
      sitemapMessage = 'Sitemap 不能与 Feed 使用同一地址。';
      feedMessages[sitemapFeed] = sitemapMessage;
    }
    const linkPageFeed = linkPageKey && feedIDsByKey.get(linkPageKey);
    if (linkPageFeed) {
      linkPageMessage = '友链页不能与 Feed 使用同一地址。';
      feedMessages[linkPageFeed] = linkPageMessage;
    }
  }
  return { feedMessages, sitemapMessage, linkPageMessage };
}

export function validateSiteDetails(form: SiteDetailsDraft): StepValidation {
  if (utf8Length(form.name.trim()) > 160)
    return { valid: false, message: '站点名称最多 160 字节。', field: 'name' };
  if (utf8Length(form.summary.trim()) > 2000)
    return { valid: false, message: '站点简介最多 2000 字节。', field: 'summary' };
  if (!form.name.trim()) return { valid: false, message: '请填写站点名称。', field: 'name' };
  if (!isHTTPURL(form.url.trim()))
    return { valid: false, message: '请填写有效的 HTTP 或 HTTPS 主页地址。', field: 'url' };
  return { valid: true, message: '' };
}

export function validateProgram(program: ProgramDraft, required = true): StepValidation {
  if (required && program.kind === 'none')
    return { valid: false, message: '请选择站点程序。', field: 'program' };
  if (program.kind === 'custom') {
    if (!program.name.trim() || utf8Length(program.name.trim()) > 128)
      return {
        valid: false,
        message: '请填写不超过 128 字节的程序名称。',
        field: 'program.name',
      };
    if (program.isOpenSource === null)
      return { valid: false, message: '请选择程序是否开源。', field: 'program.openSource' };
    const homepage = program.homepageURL.trim();
    const repository = program.repositoryURL.trim();
    if (homepage && !isHTTPURL(homepage))
      return { valid: false, message: '请填写有效的官网地址。', field: 'program.homepageURL' };
    if (repository && !isHTTPURL(repository))
      return {
        valid: false,
        message: '请填写有效的代码仓库地址。',
        field: 'program.repositoryURL',
      };
    if (!homepage && !repository)
      return { valid: false, message: '请填写程序官网或代码仓库。', field: 'program.homepageURL' };
    if (program.dependencies.length > 12)
      return { valid: false, message: '最多添加 12 项程序依赖。', field: 'program' };
    const invalidDependency = program.dependencies.find((dependency) => {
      if (dependency.id) return false;
      const homepage = dependency.homepageURL?.trim() ?? '';
      const repository = dependency.repositoryURL?.trim() ?? '';
      return (
        utf8Length(dependency.name.trim()) > 128 ||
        typeof dependency.isOpenSource !== 'boolean' ||
        (!homepage && !repository) ||
        Boolean(homepage && !isHTTPURL(homepage)) ||
        Boolean(repository && !isHTTPURL(repository))
      );
    });
    if (invalidDependency)
      return {
        valid: false,
        message: '请补全自定义技术的有效链接和开源状态。',
        field: `program.dependencies.${invalidDependency.role}:${invalidDependency.name}`,
      };
  }
  return { valid: true, message: '' };
}

export function validateSubmissionStep(
  action: AuditAction,
  form: EditableSubmission,
  step: number,
  accountContact?: Pick<AccountSubmissionContact, 'email'>,
): StepValidation {
  if (step === 0) {
    if (action !== 'CREATE' && !isSiteShortID(form.siteShortId))
      return { valid: false, message: '请先选择目标站点。', field: 'siteShortId' };
    if (action === 'DELETE' || action === 'RESTORE') return { valid: true, message: '' };
    return validateSiteDetails(form);
  }
  if (step === 1 && (action === 'CREATE' || action === 'UPDATE')) {
    const feeds = form.feeds.filter((feed) => feed.url.trim());
    if (feeds.length > 8) return { valid: false, message: '最多添加 8 条 Feed。', field: 'feeds' };
    for (const feed of feeds) {
      if (!feed.name.trim() || utf8Length(feed.name.trim()) > 100)
        return {
          valid: false,
          message: 'Feed 名称必填，最多 100 字节。',
          field: `feed-name-${feed.id}`,
        };
    }
    const auxiliaryURLs = validateAuxiliaryURLs(form);
    for (const feed of feeds) {
      const message = auxiliaryURLs.feedMessages[feed.id];
      if (message) return { valid: false, message, field: `feed-url-${feed.id}` };
    }
    if (auxiliaryURLs.sitemapMessage)
      return { valid: false, message: auxiliaryURLs.sitemapMessage, field: 'sitemap' };
    if (auxiliaryURLs.linkPageMessage)
      return { valid: false, message: auxiliaryURLs.linkPageMessage, field: 'linkPage' };
    if (feeds.length > 0 && feeds.filter((feed) => feed.isDefault).length !== 1)
      return { valid: false, message: '请选择且仅选择一个默认 Feed。', field: 'feeds' };
  }
  if (step === 2 && (action === 'CREATE' || action === 'UPDATE')) {
    const level1Tags = form.tags.filter((tag) => tag.level === 1 && tag.role === 'PRIMARY');
    const level2Tags = form.tags.filter((tag) => tag.level === 2 && tag.role === 'SECONDARY');
    if (level1Tags.length !== 1 || level2Tags.length !== 1)
      return { valid: false, message: '请选择完整的一级和二级分类。', field: 'classification' };
    if (level2Tags[0]?.parent_id !== level1Tags[0]?.id)
      return { valid: false, message: '所选二级分类不属于当前一级分类。', field: 'classification' };
    if (form.tags.filter((tag) => tag.role === 'TERTIARY').length > 20)
      return { valid: false, message: '三级标签最多选择 20 个。', field: 'tags' };
    const programValidation = validateProgram(form.program);
    if (!programValidation.valid) return programValidation;
  }
  const isFinalStep = step === submissionStepCount(action) - 1;
  if (isFinalStep && utf8Length(form.reason.trim()) > 2000)
    return { valid: false, message: '申请原因最多 2000 字节。', field: 'reason' };
  if (isFinalStep && !accountContact && utf8Length(form.contactName.trim()) > 100)
    return { valid: false, message: '称呼最多 100 字节。', field: 'contactName' };
  if (isFinalStep && action !== 'CREATE' && !form.reason.trim())
    return { valid: false, message: '请填写申请原因。', field: 'reason' };
  if (accountContact) {
    if (isFinalStep && form.notifyByEmail && !accountContact.email)
      return {
        valid: false,
        message: '账号尚未绑定邮箱，暂时无法接收审核邮件。',
        field: 'notifyByEmail',
      };
    return { valid: true, message: '' };
  }
  const hasContactName = form.contactName.trim().length > 0;
  const hasContactEmail = form.contactEmail.trim().length > 0;
  if (isFinalStep && hasContactName !== hasContactEmail)
    return { valid: false, message: '称呼和邮箱需要同时填写，或同时留空。', field: 'contactName' };
  if (isFinalStep && form.notifyByEmail && !form.contactEmail.trim())
    return { valid: false, message: '接收邮件通知需要填写称呼和邮箱。', field: 'contactEmail' };
  return { valid: true, message: '' };
}

export function submissionStepCount(action: AuditAction): number {
  return action === 'CREATE' || action === 'UPDATE' ? 4 : 2;
}
