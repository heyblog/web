import type {
  AuditAction,
  ComponentInput,
  DependencyRole,
  FeedFormat,
  ProgramDependencyOption,
  SiteInput,
  SubmissionPayload,
} from '../../api/site-submission/site-submission.types.ts';

import { nextDraftID } from './site-submission.draft-id.browser.ts';

export interface FeedDraft {
  id: string;
  name: string;
  url: string;
  format: FeedFormat;
  isDefault: boolean;
  isEnabled?: boolean;
  readonly storedID?: string;
}
export interface SelectedTag {
  id: string;
  name: string;
  role: 'PRIMARY' | 'SECONDARY' | 'TERTIARY';
  level?: 1 | 2 | 3;
  parent_id?: string | null;
  suggestedName?: string;
  description?: string;
}
export interface DependencyDraft {
  id: string;
  name: string;
  role: DependencyRole;
  isOpenSource?: boolean | null;
  homepageURL?: string;
  repositoryURL?: string;
}
export type ProgramDraft =
  | { kind: 'none' }
  | { kind: 'other'; id: string; name: string }
  | {
      kind: 'existing';
      id: string;
      name: string;
      dependencies: readonly { id: string; name: string; role: ProgramDependencyOption['role'] }[];
    }
  | {
      kind: 'custom';
      name: string;
      isOpenSource: boolean | null;
      homepageURL: string;
      repositoryURL: string;
      dependencies: DependencyDraft[];
    };
export interface SiteDetailsDraft {
  name: string;
  url: string;
  summary: string;
}
export interface SiteLocationsDraft {
  url: string;
  feeds: FeedDraft[];
  sitemap: string;
  linkPage: string;
}
export interface EditableSubmission extends SiteDetailsDraft, SiteLocationsDraft {
  siteShortId: string;
  isAiOperated: boolean | undefined;
  tags: SelectedTag[];
  program: ProgramDraft;
  reason: string;
  contactName: string;
  contactEmail: string;
  notifyByEmail: boolean;
}

/**
 * 创建空白的站点提交草稿，默认勾选通过邮件接收审核结果。
 *
 * Args:
 *   options: 可选初始化参数，用于覆盖默认的邮件通知开关状态。
 *
 * Returns:
 *   初始化后的可编辑站点提交草稿。
 */
export function emptySubmission(options?: {
  readonly notifyByEmail?: boolean;
}): EditableSubmission {
  return {
    siteShortId: '',
    isAiOperated: false,
    name: '',
    url: 'https://',
    summary: '',
    feeds: [],
    sitemap: '',
    linkPage: '',
    tags: [],
    program: { kind: 'none' },
    reason: '',
    contactName: '',
    contactEmail: '',
    notifyByEmail: options?.notifyByEmail ?? true,
  };
}

export function addFeed(form: Pick<SiteLocationsDraft, 'feeds'>): void {
  if (form.feeds.length >= 8) return;
  form.feeds.push({
    id: nextDraftID('feed'),
    name: form.feeds.length === 0 ? '默认订阅' : '',
    url: '',
    format: 'UNKNOWN',
    isDefault: !form.feeds.some((feed) => feed.isEnabled !== false),
  });
}
export function setDefaultFeed(form: Pick<SiteLocationsDraft, 'feeds'>, id: string): void {
  for (const feed of form.feeds) feed.isDefault = feed.id === id && feed.isEnabled !== false;
}
export function removeFeed(form: Pick<SiteLocationsDraft, 'feeds'>, id: string): void {
  const removedDefault = form.feeds.find((feed) => feed.id === id)?.isDefault === true;
  form.feeds = form.feeds.filter((feed) => feed.id !== id);
  if (removedDefault) ensureDefaultFeed(form.feeds);
}

export function ensureDefaultFeed(feeds: FeedDraft[]): void {
  if (feeds.some((feed) => feed.isDefault && feed.isEnabled !== false)) return;
  const firstEnabled = feeds.find((feed) => feed.isEnabled !== false);
  if (firstEnabled) firstEnabled.isDefault = true;
}
function component(
  id: string,
  name: string,
  role: ComponentInput['role'],
  isOpenSource: boolean | null = null,
  homepageURL = '',
  repositoryURL = '',
): ComponentInput {
  return {
    id,
    suggested_name: name,
    role,
    homepage_url: homepageURL,
    repository_url: repositoryURL,
    is_open_source: isOpenSource,
  };
}
export function buildProgramInput(program: ProgramDraft): {
  components: ComponentInput[];
  dependencies: ComponentInput[];
} {
  switch (program.kind) {
    case 'none':
      return { components: [], dependencies: [] };
    case 'other':
      return { components: [component(program.id, '', 'SITE_PROGRAM')], dependencies: [] };
    case 'existing':
      return { components: [component(program.id, '', 'SITE_PROGRAM')], dependencies: [] };
    case 'custom': {
      const repositoryURL = program.repositoryURL.trim();
      const homepageURL = program.homepageURL.trim() || repositoryURL;
      return {
        components: [
          component(
            '',
            program.name.trim(),
            'SITE_PROGRAM',
            program.isOpenSource,
            homepageURL,
            repositoryURL,
          ),
        ],
        dependencies: program.dependencies.map((dependency) =>
          component(
            dependency.id,
            dependency.id ? '' : dependency.name.trim(),
            dependency.role,
            dependency.isOpenSource ?? null,
            dependency.homepageURL ?? '',
            dependency.repositoryURL ?? '',
          ),
        ),
      };
    }
  }
}
export function buildSubmissionPayload(
  form: EditableSubmission,
  action: AuditAction = 'UPDATE',
): SubmissionPayload {
  const { components, dependencies } = buildProgramInput(form.program);
  const site: SiteInput = {
    name: form.name.trim(),
    url: form.url.trim(),
    summary: form.summary.trim(),
    ...((action === 'CREATE' || action === 'UPDATE') && form.isAiOperated !== undefined
      ? { is_ai_operated: form.isAiOperated }
      : {}),
    feeds: form.feeds
      .filter((feed) => feed.url.trim())
      .map((feed) => ({
        name: feed.name.trim(),
        url: feed.url.trim(),
        format: feed.format,
        is_default: feed.isDefault,
      })),
    resources: [
      ...(form.sitemap.trim() ? [{ kind: 'SITEMAP' as const, url: form.sitemap.trim() }] : []),
      ...(form.linkPage.trim() ? [{ kind: 'LINK_PAGE' as const, url: form.linkPage.trim() }] : []),
    ],
    tags: form.tags.map((tag) => ({
      id: tag.suggestedName ? '' : tag.id,
      suggested_name: tag.suggestedName ?? '',
      description: tag.description?.trim() ?? '',
      role: tag.role,
      ...(tag.level === undefined ? {} : { level: tag.level }),
      ...(tag.parent_id === undefined ? {} : { parent_id: tag.parent_id }),
    })),
    components,
    program_dependencies: dependencies,
  };
  return {
    site,
    ...(action === 'CREATE' ? {} : { reason: form.reason.trim() }),
    contact: {
      name: form.contactName.trim(),
      email: form.contactEmail.trim(),
      notify_by_email: form.notifyByEmail,
    },
  };
}
