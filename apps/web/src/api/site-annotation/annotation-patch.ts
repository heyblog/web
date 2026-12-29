import {
  type ComponentInput,
  feedFormats,
  type SiteInput,
} from '../site-submission/site-submission.types.ts';
import { bool, int, list, oneOf, record, text } from '../sites/site-parsing.ts';

import {
  additionalComponentRoles,
  annotationCompletionStages,
  type AnnotationPatch,
  blogStatuses,
  componentRoles,
  linkStatuses,
  resourceKinds,
  tagRoles,
} from './annotation.types.ts';

export function parseAnnotationPatch(value: unknown): AnnotationPatch {
  const input = record(value);
  if (Object.hasOwn(input, 'url_invalid')) throw new TypeError('Use blog_status for invalid URLs');
  if (Object.hasOwn(input, 'access_scope')) throw new TypeError('Access scope is read-only');
  return {
    expected_revision: int(input.expected_revision, 1),
    friend_version: text(input.friend_version),
    ...(input.complete_stages === undefined
      ? {}
      : {
          complete_stages: list(input.complete_stages, (stage) =>
            oneOf(stage, annotationCompletionStages),
          ),
        }),
    ...(input.reason === undefined ? {} : { reason: text(input.reason) }),
    ...parseSections(input),
  };
}

function componentInput(value: unknown): ComponentInput {
  const item = record(value);
  return {
    id: text(item.id ?? ''),
    suggested_name: text(item.suggested_name ?? ''),
    role: oneOf(item.role, componentRoles),
    homepage_url: text(item.homepage_url ?? ''),
    repository_url: text(item.repository_url ?? ''),
    is_open_source: item.is_open_source == null ? null : bool(item.is_open_source),
  };
}

function parseSections(
  input: Record<string, unknown>,
): Omit<AnnotationPatch, 'expected_revision' | 'friend_version'> {
  return {
    ...(input.name === undefined ? {} : { name: text(input.name) }),
    ...(input.url === undefined ? {} : { url: text(input.url) }),
    ...(input.is_ai_operated === undefined ? {} : { is_ai_operated: bool(input.is_ai_operated) }),
    ...(input.summary === undefined ? {} : { summary: text(input.summary) }),
    ...(input.blog_status === undefined
      ? {}
      : { blog_status: oneOf(input.blog_status, blogStatuses) }),
    ...(input.tag_cascade_id === undefined ? {} : { tag_cascade_id: text(input.tag_cascade_id) }),
    ...(input.tags === undefined
      ? {}
      : {
          tags: list(input.tags, (value) => {
            const item = record(value);
            const role = oneOf(item.role, tagRoles);
            if (item.name === undefined) return { id: text(item.id), role };
            if (role !== 'TERTIARY' || (item.id !== undefined && item.id !== ''))
              throw new TypeError('Invalid new annotation tag');
            return {
              name: text(item.name),
              role,
              ...(item.description === undefined ? {} : { description: text(item.description) }),
            };
          }),
        }),
    ...(input.components === undefined
      ? {}
      : {
          components: list(input.components, (value) => {
            const item = record(value);
            return { id: text(item.id), role: oneOf(item.role, componentRoles) };
          }),
        }),
    ...(input.additional_components === undefined
      ? {}
      : {
          additional_components: list(input.additional_components, (value) => {
            const item = record(value);
            return { id: text(item.id), role: oneOf(item.role, additionalComponentRoles) };
          }),
        }),
    ...(input.program === undefined ? {} : { program: list(input.program, componentInput) }),
    ...(input.program_dependencies === undefined
      ? {}
      : { program_dependencies: list(input.program_dependencies, componentInput) }),
    ...(input.feeds === undefined
      ? {}
      : {
          feeds: list(input.feeds, (value) => {
            const item = record(value);
            return {
              ...(item.id === undefined ? {} : { id: text(item.id) }),
              name: text(item.name),
              url: text(item.url),
              format: oneOf(item.format, feedFormats),
              is_default: bool(item.is_default),
              is_enabled: bool(item.is_enabled),
            };
          }),
        }),
    ...(input.resources === undefined
      ? {}
      : {
          resources: list(input.resources, (value) => {
            const item = record(value);
            return { kind: oneOf(item.kind, resourceKinds), url: text(item.url) };
          }),
        }),
    ...(input.outgoing === undefined
      ? {}
      : {
          outgoing: list(input.outgoing, (value) => {
            const item = record(value);
            return {
              target_url: text(item.target_url),
              link_status: oneOf(item.link_status, linkStatuses),
            };
          }),
        }),
  };
}

export function parseFriendAdmission(value: unknown): SiteInput {
  const input = record(value);
  return {
    name: text(input.name),
    url: text(input.url),
    summary: text(input.summary),
    is_ai_operated: bool(input.is_ai_operated ?? false),
    tags: list(input.tags, (entry) => {
      const tag = record(entry);
      const level = tag.level;
      if (level != null && level !== 1 && level !== 2 && level !== 3)
        throw new TypeError('Invalid tag level');
      return {
        id: text(tag.id),
        role: oneOf(tag.role, ['PRIMARY', 'SECONDARY', 'TERTIARY'] as const),
        suggested_name: text(tag.suggested_name),
        description: text(tag.description),
        ...(level == null ? {} : { level }),
        ...(tag.parent_id == null ? {} : { parent_id: text(tag.parent_id) }),
      };
    }),
    components: list(input.components, componentInput),
    program_dependencies: list(input.program_dependencies, componentInput),
    feeds: list(input.feeds, (entry) => {
      const feed = record(entry);
      return {
        name: text(feed.name),
        url: text(feed.url),
        format: oneOf(feed.format, feedFormats),
        is_default: bool(feed.is_default),
      };
    }),
    resources: list(input.resources, (entry) => {
      const resource = record(entry);
      return { kind: oneOf(resource.kind, resourceKinds), url: text(resource.url) };
    }),
  };
}
