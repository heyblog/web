import type {
  AnnotationDetail,
  AnnotationOptions,
  AnnotationPatch,
} from '../../api/site-annotation/annotation.types.ts';
import { utf8Length } from '../../shared/text-length.ts';
import {
  validateAuxiliaryURLs,
  validateProgram,
  validateSiteDetails,
} from '../site-submission/site-submission.validation.ts';

import { type AnnotationDraft, resolveAnnotationCascade } from './annotation-draft.ts';

type AnnotationIssue = { readonly field: string; readonly message: string };

export function validateBasicAnnotation(
  draft: AnnotationDraft,
  detail: AnnotationDetail,
  options: AnnotationOptions | null,
  patch: AnnotationPatch,
): AnnotationIssue | null {
  if (draft.blog_status !== 'BLOG') return null;
  const completing = !detail.basic_annotated && patch.complete_stages?.includes('basic');
  if (patch.name !== undefined || patch.summary !== undefined || patch.url !== undefined) {
    const issue = validateSiteDetails({
      name: patch.name ?? detail.name,
      summary: patch.summary ?? detail.summary,
      url: patch.url ?? detail.url,
    });
    if (!issue.valid && issue.field) return { field: issue.field, message: issue.message };
  }

  const sitemapChanged =
    draft.sitemap.trim() !==
    (detail.resources.find((resource) => resource.kind === 'SITEMAP')?.url ?? '');
  if (patch.feeds || (patch.resources && sitemapChanged)) {
    const locations = validateAuxiliaryURLs(
      {
        url: draft.url,
        feeds: draft.feeds,
        sitemap: draft.sitemap,
        linkPage: draft.resources.find((resource) => resource.kind === 'LINK_PAGE')?.url ?? '',
      },
      true,
    );
    if (patch.feeds) {
      for (const feed of draft.feeds) {
        if (!feed.url.trim())
          return { field: `feed-url-${feed.id}`, message: '请填写 Feed 地址。' };
        if (!feed.name.trim() || utf8Length(feed.name.trim()) > 100)
          return { field: `feed-name-${feed.id}`, message: 'Feed 名称必填，最多 100 字节。' };
        const message = locations.feedMessages[feed.id];
        if (message) return { field: `feed-url-${feed.id}`, message };
      }
      const enabled = draft.feeds.filter((feed) => feed.isEnabled !== false);
      if (enabled.length && enabled.filter((feed) => feed.isDefault).length !== 1)
        return { field: 'feeds', message: '请选择一个已启用的 Feed 作为默认项。' };
    }
    if (patch.resources && sitemapChanged && locations.sitemapMessage)
      return { field: 'sitemap', message: locations.sitemapMessage };
  }

  if (completing) {
    const bothLevels =
      draft.tags.some((tag) => tag.role === 'PRIMARY') &&
      draft.tags.some((tag) => tag.role === 'SECONDARY');
    if (!bothLevels || (options && !resolveAnnotationCascade(draft, options)))
      return { field: 'classification', message: '请选择有效的一级和二级分类。' };
  }
  if (completing || patch.program) {
    const issue = validateProgram(draft.program, Boolean(completing));
    if (!issue.valid && issue.field)
      return {
        field:
          issue.field === 'program' && draft.program.kind === 'none'
            ? 'program-search'
            : issue.field,
        message: issue.message,
      };
  }
  return null;
}

export function basicAnnotationIssue(code?: string): AnnotationIssue | null {
  switch (code) {
    case 'site_address_conflict':
      return { field: 'url', message: '该网址已被其他站点使用。' };
    case 'annotation_invalid_url':
      return { field: 'url', message: '请填写有效的 HTTP 或 HTTPS 主页地址。' };
    case 'annotation_invalid_name':
      return { field: 'name', message: '站点名称必填，最多 160 字节。' };
    case 'annotation_invalid_summary':
      return { field: 'summary', message: '站点简介最多 2000 字节。' };
    case 'annotation_classification_required':
    case 'annotation_invalid_classification':
      return { field: 'classification', message: '请选择有效的一级和二级分类。' };
    case 'annotation_program_required':
      return { field: 'program-search', message: '请选择站点程序。' };
    case 'annotation_invalid_components':
    case 'annotation_invalid_program':
      return { field: 'program', message: '请检查所选程序，或补全自定义程序资料。' };
    case 'annotation_invalid_program_dependencies':
      return { field: 'program', message: '请检查程序依赖。已有程序的依赖由目录维护。' };
    case 'annotation_program_already_exists':
      return { field: 'program', message: '同名程序已存在，请从已有程序中选择。' };
    case 'annotation_invalid_tags':
      return { field: 'tags', message: '请检查标签是否可用、重复或与分类冲突。' };
    default:
      return null;
  }
}
