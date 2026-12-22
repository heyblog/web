import type {
  AnnotationCompletionStage,
  AnnotationDetail,
  AnnotationFields,
  AnnotationOptions,
  AnnotationPatch,
  OutgoingLink,
} from '../../api/site-annotation/annotation.types.ts';
import { annotationCompletionStages } from '../../api/site-annotation/annotation.types.ts';
import {
  buildProgramInput,
  type FeedDraft,
  type ProgramDraft,
  type SelectedTag,
} from '../site-submission/site-submission.browser.ts';

import { canAnnotateMode } from './annotation-view.ts';

type Mutable<T> = { -readonly [K in keyof T]: T[K] };
type DraftRow<T> = Mutable<T> & { readonly key: number };
type DraftFields = Omit<AnnotationFields, 'additional_components'>;

function rows<T>(items: readonly T[]): DraftRow<T>[] {
  return items.map((item, key) => ({ ...item, key }));
}

function storedProgram(detail: AnnotationDetail, privateProgramID: string): ProgramDraft {
  const program =
    detail.program[0] ?? detail.components.find((item) => item.role === 'SITE_PROGRAM');
  if (!program) return { kind: 'none' };
  if (program.id === privateProgramID) return { kind: 'other', id: program.id, name: program.name };
  return {
    kind: 'existing',
    id: program.id,
    name: program.name,
    dependencies: detail.program_dependencies.flatMap(({ id, name, role }) =>
      role === 'SITE_PROGRAM' ? [] : [{ id, name, role }],
    ),
  };
}

export function annotationDraft(detail: AnnotationDetail, options?: AnnotationOptions | null) {
  const parent = detail.tags.find((tag) => tag.role === 'PRIMARY');
  const tags: SelectedTag[] = detail.tags.flatMap((tag) =>
    tag.role === 'WARNING'
      ? []
      : [
          {
            ...tag,
            role: tag.role,
            ...(tag.role === 'SECONDARY' ? { parent_id: parent?.id } : {}),
          },
        ],
  );
  const feeds: FeedDraft[] = detail.feeds.map((feed) => ({
    id: feed.id,
    storedID: feed.id,
    name: feed.name,
    url: feed.url,
    format: feed.format,
    isDefault: feed.is_default,
    isEnabled: feed.is_enabled,
  }));
  return {
    name: detail.name,
    url: detail.url,
    summary: detail.summary,
    blog_status: detail.blog_status,
    url_invalid: detail.url_invalid,
    is_ai_operated: detail.is_ai_operated,
    complete: { friends: false, basic: false },
    tags,
    program: storedProgram(detail, options?.private_program_id ?? ''),
    feeds,
    sitemap: detail.resources.find((resource) => resource.kind === 'SITEMAP')?.url ?? '',
    resources: rows(detail.resources.filter((resource) => resource.kind !== 'SITEMAP')),
    // 未完成友链标注时不预填默认已有的友链，全部由用户手动标注；已完成标注的站点仅展示已启用的友链
    outgoing: detail.friends_annotated
      ? rows<AnnotationOutgoingDraftRow>(
          detail.outgoing.filter((link) => link.link_status === 'ACTIVE'),
        )
      : [],
  };
}

export type AnnotationOutgoingDraftRow = AnnotationFields['outgoing'][number] & {
  readonly target_site?: OutgoingLink['target_site'];
};

export type AnnotationDraft = ReturnType<typeof annotationDraft>;

function classification(draft: AnnotationDraft) {
  const primary = draft.tags.find((tag) => tag.role === 'PRIMARY');
  const secondary = draft.tags.find((tag) => tag.role === 'SECONDARY');
  return { primary, secondary };
}

export function resolveAnnotationCascade(
  draft: AnnotationDraft,
  options: AnnotationOptions | null | undefined,
) {
  const { primary, secondary } = classification(draft);
  return options?.cascades.find(
    (cascade) => cascade.level1.id === primary?.id && cascade.level2.id === secondary?.id,
  )?.id;
}

function fields(draft: AnnotationDraft, detail: AnnotationDetail, cascade: string): DraftFields {
  const { components, dependencies } = buildProgramInput(draft.program);
  return {
    name: draft.name.trim(),
    url: draft.url.trim(),
    summary: draft.summary.trim(),
    blog_status: draft.blog_status,
    url_invalid: draft.url_invalid,
    is_ai_operated: draft.is_ai_operated,
    tag_cascade_id: cascade,
    tags: [
      ...draft.tags.flatMap<AnnotationFields['tags'][number]>((tag) =>
        tag.role !== 'TERTIARY'
          ? []
          : tag.suggestedName
            ? [
                {
                  name: tag.suggestedName,
                  description: tag.description?.trim() ?? '',
                  role: tag.role,
                },
              ]
            : [{ id: tag.id, role: tag.role }],
      ),
      ...detail.tags.flatMap((tag) =>
        tag.role === 'WARNING' ? [{ id: tag.id, role: tag.role }] : [],
      ),
    ],
    program: components,
    program_dependencies: dependencies,
    feeds: draft.feeds.map(({ storedID, name, url, format, isDefault, isEnabled }) => ({
      ...(storedID ? { id: storedID } : {}),
      name: name.trim(),
      url: url.trim(),
      format,
      is_default: isDefault,
      is_enabled: isEnabled !== false,
    })),
    resources: [
      ...draft.resources.map(({ kind, url }) => ({ kind, url: url.trim() })),
      ...(draft.sitemap.trim() ? [{ kind: 'SITEMAP' as const, url: draft.sitemap.trim() }] : []),
    ],
    outgoing: draft.outgoing.map(({ target_url, link_status }) => ({ target_url, link_status })),
  };
}

function changedFields(
  draft: AnnotationDraft,
  detail: AnnotationDetail,
  options: AnnotationOptions | null | undefined,
) {
  const original = annotationDraft(detail, options);
  const { primary, secondary } = classification(draft);
  const previous = classification(original);
  const classificationChanged =
    primary?.id !== previous.primary?.id || secondary?.id !== previous.secondary?.id;
  const cascade = classificationChanged ? resolveAnnotationCascade(draft, options) : undefined;
  const unsavedClassification = classificationChanged && !cascade;
  const current = fields(draft, detail, cascade ?? detail.tag_cascade_id);
  const saved = fields(original, detail, detail.tag_cascade_id);
  const changes: Mutable<Partial<DraftFields>> = {};
  function compare<K extends keyof DraftFields>(key: K) {
    if (JSON.stringify(current[key]) !== JSON.stringify(saved[key])) changes[key] = current[key];
  }
  (Object.keys(current) as (keyof DraftFields)[]).forEach(compare);
  if (changes.program || changes.program_dependencies) {
    changes.program = current.program;
    if (draft.program.kind === 'custom')
      changes.program_dependencies = current.program_dependencies;
    else delete changes.program_dependencies;
  }
  return { changes, unsavedClassification };
}

function pendingStages(
  draft: AnnotationDraft,
  detail: AnnotationDetail,
): AnnotationCompletionStage[] {
  return annotationCompletionStages.filter(
    (stage) => draft.complete[stage] && !detail[`${stage}_annotated`],
  );
}

export function annotationChanges(
  draft: AnnotationDraft,
  detail: AnnotationDetail,
  reason: string,
  options?: AnnotationOptions | null,
) {
  const { changes, unsavedClassification } = changedFields(draft, detail, options);
  const pending = pendingStages(draft, detail);
  const friendsEligible = canAnnotateMode('friends', draft.blog_status);
  const basicEligible = canAnnotateMode('basic', draft.blog_status);
  let hasIneligibleChanges = pending.some((mode) => !canAnnotateMode(mode, draft.blog_status));
  if (!basicEligible) {
    hasIneligibleChanges ||= unsavedClassification;
    const basics = [
      'name',
      'url',
      'summary',
      'tag_cascade_id',
      'tags',
      'program',
      'program_dependencies',
      'feeds',
    ] as const;
    for (const key of basics) {
      hasIneligibleChanges ||= Object.hasOwn(changes, key);
      delete changes[key];
    }
  }
  if (!friendsEligible) {
    hasIneligibleChanges ||= Object.hasOwn(changes, 'outgoing');
    delete changes.outgoing;
  } else if (
    pending.includes('friends') &&
    !Object.hasOwn(changes, 'outgoing') &&
    detail.outgoing.some((link) => link.link_status === 'ACTIVE')
  ) {
    // 首次完成友链标注且用户未添加任何友链时，显式提交空列表以停用原有默认友链
    changes.outgoing = [];
  }
  if (changes.resources) {
    const saved = new Map(detail.resources.map((resource) => [resource.kind, resource]));
    const requested = new Map(changes.resources.map((resource) => [resource.kind, resource]));
    for (const [kind, eligible] of [
      ['LINK_PAGE', friendsEligible],
      ['SITEMAP', basicEligible],
    ] as const) {
      if (eligible || requested.get(kind)?.url === saved.get(kind)?.url) continue;
      hasIneligibleChanges = true;
      const previous = saved.get(kind);
      if (previous) requested.set(kind, previous);
      else requested.delete(kind);
    }
    const resourceChanges = [...requested.values()];
    if (
      resourceChanges.length === saved.size &&
      resourceChanges.every((resource) => resource.url === saved.get(resource.kind)?.url)
    ) {
      delete changes.resources;
    } else {
      changes.resources = resourceChanges;
    }
  }
  const complete = pending.filter((mode) => canAnnotateMode(mode, draft.blog_status));
  const patch: AnnotationPatch | null =
    Object.keys(changes).length || complete.length
      ? {
          ...changes,
          expected_revision: detail.revision,
          friend_version: detail.friend_version,
          ...(reason.trim() ? { reason: reason.trim() } : {}),
          ...(complete.length ? { complete_stages: complete } : {}),
        }
      : null;
  return {
    patch,
    hasIneligibleChanges,
    unsavedClassification: basicEligible && unsavedClassification,
  };
}
