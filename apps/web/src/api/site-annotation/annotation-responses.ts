import {
  type ComponentSnapshot,
  feedFormats,
  type Option,
} from '../site-submission/site-submission.types.ts';
import { bool, int, list, oneOf, record, text, timestamp } from '../sites/site-parsing.ts';

import {
  accessScopes,
  type AnnotationDetail,
  type AnnotationFriendSite,
  type AnnotationHistoryItem,
  type AnnotationItem,
  type AnnotationNext,
  type AnnotationOptions,
  type AnnotationPage,
  type AnnotationStats,
  blogStatuses,
  componentRoles,
  friendBlockers,
  type FriendTargets,
  historySources,
  type IncomingLink,
  linkStatuses,
  type OutgoingLink,
  resourceKinds,
  tagRoles,
} from './annotation.types.ts';
import { isAnnotationID } from './annotation-contract.ts';

function id(value: unknown): string {
  const parsed = text(value);
  if (!isAnnotationID(parsed)) throw new TypeError('Invalid annotation identifier');
  return parsed;
}

function option(value: unknown): Option {
  const item = record(value);
  const level = item.level;
  if (level != null && level !== 1 && level !== 2 && level !== 3)
    throw new TypeError('Invalid tag level');
  return {
    id: id(item.id),
    name: text(item.name),
    ...(level == null ? {} : { level }),
    ...(item.parent_id == null ? {} : { parent_id: id(item.parent_id) }),
    ...(item.role == null
      ? {}
      : { role: oneOf(item.role, [...tagRoles, 'PRIMARY', 'SECONDARY'] as const) }),
  };
}

function annotationProgram(value: unknown): ComponentSnapshot {
  const item = record(value);
  return {
    id: id(item.id),
    name: text(item.name),
    suggested_name: text(item.suggested_name ?? ''),
    role: oneOf(item.role, componentRoles),
    homepage_url: text(item.homepage_url ?? ''),
    repository_url: text(item.repository_url ?? ''),
    is_open_source: item.is_open_source == null ? null : bool(item.is_open_source),
  };
}

function annotationItem(value: unknown): AnnotationItem {
  const item = record(value);
  return {
    short_id: id(item.short_id),
    name: text(item.name),
    url: text(item.url),
    blog_status: oneOf(item.blog_status, blogStatuses),
    is_ai_operated: bool(item.is_ai_operated),
    quick_annotated: bool(item.quick_annotated),
    friends_annotated: bool(item.friends_annotated),
    basic_annotated: bool(item.basic_annotated),
    revision: int(item.revision),
    updated_at: timestamp(item.updated_at),
    ...(item.blocker
      ? { blocker: oneOf(item.blocker, ['owned', 'redirected', 'pending', 'removed'] as const) }
      : {}),
    ...(item.pending_audit_id ? { pending_audit_id: id(item.pending_audit_id) } : {}),
  };
}

export function parseFriendSite(value: unknown): AnnotationFriendSite {
  const target = record(value);
  return {
    short_id: id(target.short_id),
    name: text(target.name),
    summary: text(target.summary),
    url: text(target.url),
    blog_status: oneOf(target.blog_status, blogStatuses),
    ...(target.blocker == null ? {} : { blocker: oneOf(target.blocker, friendBlockers) }),
  };
}

export function parseFriendTargets(value: unknown): FriendTargets {
  const result = record(value);
  return {
    items: list(result.items, parseFriendSite),
    pending_create: bool(result.pending_create),
    ...(result.external_url == null ? {} : { external_url: text(result.external_url) }),
  };
}

function parseOutgoing(value: unknown): OutgoingLink {
  const entry = record(value);
  return {
    target_host: text(entry.target_host),
    ...(entry.restore_blocker == null
      ? {}
      : { restore_blocker: oneOf(entry.restore_blocker, friendBlockers) }),
    target_url: text(entry.target_url),
    target_site: entry.target_site === null ? null : parseFriendSite(entry.target_site),
    link_status: oneOf(entry.link_status, linkStatuses),
  };
}

function parseIncoming(value: unknown): IncomingLink {
  const entry = record(value);
  return {
    source_short_id: id(entry.source_short_id),
    source_name: text(entry.source_name),
    source_url: text(entry.source_url),
    source_summary: text(entry.source_summary),
    source_blog_status: oneOf(entry.source_blog_status, blogStatuses),
    link_status: oneOf(entry.link_status, linkStatuses),
  };
}

export function parseAnnotationDetail(value: unknown): AnnotationDetail {
  const item = record(value);
  const reference = item.non_blog_reference === null ? null : record(item.non_blog_reference);
  return {
    ...annotationItem(value),
    summary: text(item.summary),
    access_scope: item.access_scope === null ? null : oneOf(item.access_scope, accessScopes),
    tag_cascade_id:
      item.tag_cascade_id == null || item.tag_cascade_id === '' ? '' : id(item.tag_cascade_id),
    tags: list(item.tags ?? [], (value) => ({
      ...option(value),
      role: oneOf(record(value).role, [...tagRoles, 'PRIMARY', 'SECONDARY'] as const),
    })),
    components: list(item.components ?? [], (value) => {
      const entry = record(value);
      return { id: id(entry.id), name: text(entry.name), role: oneOf(entry.role, componentRoles) };
    }),
    program: list(item.program ?? [], annotationProgram),
    program_dependencies: list(item.program_dependencies ?? [], annotationProgram),
    feeds: list(item.feeds ?? [], (value) => {
      const entry = record(value);
      return {
        id: id(entry.id),
        name: text(entry.name),
        url: text(entry.url),
        format: oneOf(entry.format, feedFormats),
        is_default: bool(entry.is_default),
        is_enabled: bool(entry.is_enabled),
      };
    }),
    resources: list(item.resources ?? [], (value) => {
      const entry = record(value);
      return { kind: oneOf(entry.kind, resourceKinds), url: text(entry.url) };
    }),
    outgoing: list(item.outgoing ?? [], parseOutgoing),
    incoming: list(item.incoming ?? [], parseIncoming),
    friend_version: text(item.friend_version),
    non_blog_reference: reference && {
      captured_at: timestamp(reference.captured_at),
      site: record(reference.site),
      outgoing: list(reference.outgoing, parseOutgoing),
      incoming: list(reference.incoming, parseIncoming),
      eligible_outgoing: list(reference.eligible_outgoing ?? [], parseOutgoing),
    },
  };
}

function parsePage<T>(value: unknown, parseItem: (item: unknown) => T): AnnotationPage<T> {
  const page = record(value);
  return {
    items: list(page.items ?? [], parseItem),
    page: int(page.page, 1),
    page_size: int(page.page_size, 1),
    total: int(page.total),
  };
}

export function parseAnnotationPage(value: unknown): AnnotationPage<AnnotationItem> {
  return parsePage(value, annotationItem);
}

export function parseAnnotationHistory(value: unknown): AnnotationPage<AnnotationHistoryItem> {
  return parsePage(value, (value) => {
    const item = record(value);
    return {
      id: id(item.id),
      actor_name: text(item.actor_name),
      created_at: timestamp(item.created_at),
      source: oneOf(item.source, historySources),
      ...(item.reason == null ? {} : { reason: text(item.reason) }),
      before: record(item.before ?? {}),
      after: record(item.after ?? {}),
    };
  });
}

export function parseAnnotationOptions(value: unknown): AnnotationOptions {
  const options = record(value);
  return {
    tags: list(options.tags, option),
    components: list(options.components, (value) => {
      const item = record(value);
      return {
        ...option(item),
        homepage_url: text(item.homepage_url ?? ''),
        repository_url: text(item.repository_url ?? ''),
        is_open_source: bool(item.is_open_source ?? false),
      };
    }),
    program_dependencies: list(options.program_dependencies ?? [], (value) => {
      const item = record(value);
      return {
        program_id: id(item.program_id),
        component_id: id(item.component_id),
        role: oneOf(item.role, ['FRAMEWORK', 'LANGUAGE', 'RUNTIME', 'OTHER']),
      };
    }),
    private_program_id: options.private_program_id ? id(options.private_program_id) : '',
    cascades: list(options.cascades ?? [], (value) => {
      const cascade = record(value);
      return { id: id(cascade.id), level1: option(cascade.level1), level2: option(cascade.level2) };
    }),
  };
}

export function parseAnnotationStats(value: unknown): AnnotationStats {
  const stats = record(value);
  const stages = record(stats.stages);
  const count = (value: unknown) => {
    const stage = record(value);
    return {
      ...(stage.blocked !== undefined ? { blocked: int(stage.blocked) } : {}),
      pending: int(stage.pending),
      completed: int(stage.completed),
    };
  };
  return {
    total: int(stats.total),
    annotated: int(stats.annotated),
    unreviewed: int(stats.unreviewed),
    blog: int(stats.blog),
    hybrid: int(stats.hybrid),
    non_blog: int(stats.non_blog),
    invalid_url_count: int(stats.invalid_url_count),
    actor_annotated: int(stats.actor_annotated),
    actor_today_annotated: int(stats.actor_today_annotated),
    stages: {
      quick: count(stages.quick),
      friends: count(stages.friends),
      basic: count(stages.basic),
    },
  };
}

export function parseAnnotationNext(value: unknown): AnnotationNext {
  const next = record(value);
  const shortId = text(next.short_id);
  return { short_id: shortId ? id(shortId) : '' };
}
