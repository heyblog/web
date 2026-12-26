import {
  additionalComponentRoles,
  type AnnotationDetail,
  type AnnotationMode,
  annotationModes,
  blogStatuses,
  linkStatuses,
} from '../../api/site-annotation/annotation.types.ts';
import { dependencyRoles, feedFormats } from '../../api/site-submission/site-submission.types.ts';
import { bool, list, oneOf, record, text } from '../../api/sites/site-parsing.ts';
import type { ProgramDraft, SelectedTag } from '../site-submission/site-submission.browser.ts';
import { nextDraftID } from '../site-submission/site-submission.draft-id.browser.ts';

import type { AnnotationDraft } from './annotation-draft.ts';

const prefix = 'heyblog:annotation-draft:v1:';
type Site = Pick<
  AnnotationDetail,
  'short_id' | 'revision' | 'friend_version' | 'blocker' | 'outgoing'
>;
export interface AnnotationRecovery {
  stale?: boolean;
  mode: AnnotationMode;
  reason: string;
  draft: AnnotationDraft;
}

function key(actorId: string, site: Site) {
  return prefix + actorId + ':' + site.short_id;
}

export function clearAnnotationDrafts() {
  try {
    for (let i = sessionStorage.length - 1; i >= 0; i--) {
      const name = sessionStorage.key(i);
      if (name?.startsWith(prefix)) sessionStorage.removeItem(name);
    }
  } catch {
    // Storage may be disabled. Logout must still proceed.
  }
}

export function storeAnnotationDraft(
  actorId: string,
  site: Site,
  value: AnnotationRecovery | null,
) {
  try {
    const name = key(actorId, site);
    if (!value || site.blocker) sessionStorage.removeItem(name);
    else {
      const { mode, reason, draft } = value;
      sessionStorage.setItem(
        name,
        JSON.stringify({
          revision: site.revision,
          friendVersion: site.friend_version,
          mode,
          reason,
          draft: {
            ...draft,
            outgoing: draft.outgoing.map(({ target_url, link_status }) => ({
              target_url,
              link_status,
            })),
          },
        }),
      );
    }
    return true;
  } catch {
    return false;
  }
}

function parseProgram(value: unknown): ProgramDraft {
  const item = record(value);
  const kind = oneOf(item.kind, ['none', 'other', 'existing', 'custom'] as const);
  if (kind === 'none') return { kind };
  const name = text(item.name);
  if (kind === 'other') return { kind, name, id: text(item.id) };
  if (kind === 'existing')
    return {
      kind,
      name,
      id: text(item.id),
      dependencies: list(item.dependencies, (value) => {
        const dep = record(value);
        return {
          id: text(dep.id),
          name: text(dep.name),
          role: oneOf(dep.role, additionalComponentRoles),
        };
      }),
    };
  return {
    kind,
    name,
    isOpenSource: item.isOpenSource === null ? null : bool(item.isOpenSource),
    homepageURL: text(item.homepageURL),
    repositoryURL: text(item.repositoryURL),
    dependencies: list(item.dependencies, (value) => {
      const dep = record(value);
      return {
        id: text(dep.id),
        name: text(dep.name),
        role: oneOf(dep.role, dependencyRoles),
        isOpenSource: dep.isOpenSource == null ? null : bool(dep.isOpenSource),
        homepageURL: text(dep.homepageURL ?? ''),
        repositoryURL: text(dep.repositoryURL ?? ''),
      };
    }),
  };
}

function parseTag(value: unknown): SelectedTag {
  const tag = record(value);
  const role = oneOf(tag.role, ['PRIMARY', 'SECONDARY', 'TERTIARY'] as const);
  return {
    id: tag.suggestedName ? nextDraftID('tag') : text(tag.id),
    name: text(tag.name),
    role,
    level: role === 'PRIMARY' ? 1 : role === 'SECONDARY' ? 2 : 3,
    ...(tag.parent_id == null ? {} : { parent_id: text(tag.parent_id) }),
    ...(tag.suggestedName == null
      ? {}
      : { suggestedName: text(tag.suggestedName), description: text(tag.description ?? '') }),
  };
}

function parseDraft(value: unknown, site: Site, baseline: AnnotationDraft): AnnotationDraft {
  const input = record(value);
  const complete = record(input.complete);
  const targets = new Map(site.outgoing.map((link) => [link.target_url, link.target_site]));
  const restored = {
    ...baseline,
    name: text(input.name),
    url: text(input.url),
    summary: text(input.summary),
    blog_status: oneOf(input.blog_status, blogStatuses),
    is_ai_operated: bool(input.is_ai_operated),
    complete: { basic: bool(complete.basic), friends: bool(complete.friends) },
    tags: list(input.tags, parseTag),
    program: parseProgram(input.program),
    feeds: list(input.feeds, (value) => {
      const feed = record(value);
      const storedID = feed.storedID == null ? undefined : text(feed.storedID);
      return {
        id: storedID ?? nextDraftID('feed'),
        storedID,
        name: text(feed.name),
        url: text(feed.url),
        format: oneOf(feed.format, feedFormats),
        isDefault: bool(feed.isDefault),
        isEnabled: feed.isEnabled === undefined ? true : bool(feed.isEnabled),
      };
    }),
    sitemap: text(input.sitemap),
    resources: list(input.resources, (value) => {
      const entry = record(value);
      return { key: 0, kind: oneOf(entry.kind, ['LINK_PAGE'] as const), url: text(entry.url) };
    }),
    outgoing: list(input.outgoing, (value) => {
      const row = record(value);
      const target_url = text(row.target_url);
      return {
        target_url,
        link_status: oneOf(row.link_status, linkStatuses),
        target_site: targets.get(target_url),
      };
    }).map((row, key) => ({ ...row, key })),
  };
  for (const rows of [restored.tags, restored.feeds]) {
    if (new Set(rows.map((row) => row.id)).size !== rows.length)
      throw new TypeError('Duplicate draft item');
  }
  return restored;
}

export function readAnnotationDraft(
  actorId: string,
  site: Site,
  baseline: AnnotationDraft,
): AnnotationRecovery | null {
  try {
    const raw = sessionStorage.getItem(key(actorId, site));
    if (!raw) return null;
    const entry = record(JSON.parse(raw));
    if (!site.blocker) {
      return {
        stale: entry.revision !== site.revision || entry.friendVersion !== site.friend_version,
        mode: oneOf(entry.mode, annotationModes),
        reason: text(entry.reason),
        draft: parseDraft(entry.draft, site, baseline),
      };
    }
  } catch {
    // Corrupt or inaccessible storage must never overwrite the server values.
  }
  storeAnnotationDraft(actorId, site, null);
  return null;
}
