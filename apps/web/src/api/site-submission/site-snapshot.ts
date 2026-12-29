import { siteVisibilities } from '../managed-sites/managed-sites.types.ts';
import { componentRoles, resourceKinds, tagRoles } from '../site-annotation/annotation.types.ts';
import { bool, int, list, oneOf, record, text } from '../sites/site-parsing.ts';

import {
  type ComponentSnapshot,
  feedFormats,
  type PublicSnapshot,
  type TagSnapshot,
} from './site-submission.types.ts';

export type EditableSite = PublicSnapshot & { revision: number; short_id: string };

function component(value: unknown): ComponentSnapshot {
  const row = record(value);
  return {
    id: text(row.id),
    name: text(row.name),
    role: oneOf(row.role, componentRoles),
    suggested_name: text(row.suggested_name ?? ''),
    homepage_url: text(row.homepage_url ?? ''),
    repository_url: text(row.repository_url ?? ''),
    is_open_source: row.is_open_source === null ? null : bool(row.is_open_source),
  };
}

function tag(value: unknown): TagSnapshot {
  const row = record(value);
  const level = row.level;
  if (level !== 1 && level !== 2 && level !== 3) throw new TypeError('Invalid tag level');
  return {
    id: text(row.id),
    name: text(row.name),
    role: oneOf(row.role, [...tagRoles, 'PRIMARY', 'SECONDARY'] as const),
    level,
    suggested_name: text(row.suggested_name ?? ''),
    description: text(row.description ?? ''),
    ...(row.parent_id === undefined ? {} : { parent_id: text(row.parent_id) }),
  };
}

// Project only editable fields and workflow flags. Review metadata and internal
// identifiers must not enter the form island.
export function parseEditableSite(value: unknown, shortId: string): EditableSite {
  const row = record(value);
  if (row.short_id !== shortId || !/^[0-9a-zA-Z]{9}$/u.test(shortId))
    throw new TypeError('Invalid site identity');
  return {
    short_id: shortId,
    revision: int(row.revision, 1),
    name: text(row.name),
    summary: text(row.summary),
    is_ai_operated: bool(row.is_ai_operated),
    scheme: oneOf(row.scheme, ['http', 'https'] as const),
    normalized_host: text(row.normalized_host),
    base_path: text(row.base_path),
    access_scope: text(row.access_scope),
    visibility: oneOf(row.visibility, siteVisibilities),
    owned: row.owned === undefined ? false : bool(row.owned),
    former: row.former === undefined ? false : bool(row.former),
    blocker: oneOf(row.blocker ?? '', ['', 'owned', 'redirected', 'pending', 'address'] as const),
    tags: list(row.tags, tag),
    components: list(row.components, component),
    program_dependencies: list(row.program_dependencies, component),
    feeds: list(row.feeds, (value) => {
      const feed = record(value);
      return {
        name: text(feed.name),
        url: text(feed.url),
        format: oneOf(feed.format, feedFormats),
        is_default: bool(feed.is_default),
      };
    }),
    resources: list(row.resources, (value) => {
      const resource = record(value);
      return { kind: oneOf(resource.kind, resourceKinds), url: text(resource.url) };
    }),
  };
}
