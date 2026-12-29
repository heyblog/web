import type {
  ComponentInput,
  ComponentSnapshot,
  FeedInput,
  Option,
  ResourceInput,
  SubmissionOptions,
} from '../site-submission/site-submission.types.ts';

export const blogStatuses = ['UNREVIEWED', 'BLOG', 'HYBRID', 'NON_BLOG', 'URL_INVALID'] as const;
export const annotationModes = ['quick', 'friends', 'basic'] as const;
export const annotationProgressFilters = ['pending', 'done', 'all'] as const;
export const annotationCompletionStages = ['friends', 'basic'] as const;
export type AnnotationMode = (typeof annotationModes)[number];
export type AnnotationProgress = (typeof annotationProgressFilters)[number];
export type AnnotationCompletionStage = (typeof annotationCompletionStages)[number];

export const annotationFilters = [...blogStatuses, 'ALL'] as const;
export const accessScopes = ['ALL', 'CN', 'GL', 'NONE'] as const;
export const tagRoles = ['TERTIARY', 'WARNING'] as const;
export const componentRoles = [
  'SITE_PROGRAM',
  'FRAMEWORK',
  'LANGUAGE',
  'RUNTIME',
  'OTHER',
] as const;
export const resourceKinds = ['SITEMAP', 'LINK_PAGE'] as const;
export const linkStatuses = ['ACTIVE', 'INACTIVE'] as const;
export const historySources = ['ANNOTATION', 'AUDIT'] as const;

export interface AnnotationItem {
  readonly short_id: string;
  readonly name: string;
  readonly url: string;
  readonly blog_status: (typeof blogStatuses)[number];
  readonly is_ai_operated: boolean;
  readonly quick_annotated: boolean;
  readonly friends_annotated: boolean;
  readonly basic_annotated: boolean;
  readonly revision: number;
  readonly updated_at: string;
  readonly blocker?: 'owned' | 'redirected' | 'pending' | 'removed';
  readonly pending_audit_id?: string;
}

export type AnnotationTagRole = (typeof tagRoles)[number] | 'PRIMARY' | 'SECONDARY';
export interface AnnotationTag {
  readonly id: string;
  readonly name: string;
  readonly role: AnnotationTagRole;
  readonly level?: Option['level'];
}
export interface AnnotationComponent {
  readonly id: string;
  readonly name: string;
  readonly role: ComponentInput['role'];
}
export type AdditionalComponentRole = Exclude<ComponentInput['role'], 'SITE_PROGRAM'>;
export const additionalComponentRoles = ['FRAMEWORK', 'LANGUAGE', 'RUNTIME', 'OTHER'] as const;
export type AdditionalComponent = Omit<AnnotationComponent, 'role'> & {
  readonly role: AdditionalComponentRole;
};
export interface AnnotationFeed extends FeedInput {
  readonly id: string;
  readonly is_enabled: boolean;
}
export const friendBlockers = [
  'pending_delete',
  'removed',
  'redirected',
  'self',
  'non_blog',
  'url_invalid',
  'unreviewed',
  'hybrid',
] as const;
export const friendReasons = [
  ...friendBlockers,
  'duplicate',
  'invalid_url',
  'target_changed',
] as const;
export type FriendReason = (typeof friendReasons)[number];
export interface FriendIssue {
  readonly index: number;
  readonly reason: FriendReason;
}
export interface FriendTargets {
  readonly items: readonly AnnotationFriendSite[];
  readonly external_url?: string;
  readonly pending_create: boolean;
}
export interface AnnotationFriendSite {
  readonly blocker?: (typeof friendBlockers)[number];
  readonly short_id: string;
  readonly name: string;
  readonly summary: string;
  readonly url: string;
  readonly blog_status: AnnotationItem['blog_status'];
}
export interface OutgoingLink {
  readonly restore_blocker?: AnnotationFriendSite['blocker'];
  readonly target_host: string;
  readonly target_site: AnnotationFriendSite | null;
  readonly target_url: string;
  readonly link_status: (typeof linkStatuses)[number];
}
export interface IncomingLink {
  readonly source_short_id: string;
  readonly source_name: string;
  readonly source_url: string;
  readonly source_summary: string;
  readonly source_blog_status: AnnotationItem['blog_status'];
  readonly link_status: OutgoingLink['link_status'];
}
export interface AnnotationReference {
  readonly captured_at: string;
  readonly site: Readonly<Record<string, unknown>>;
  readonly outgoing: readonly OutgoingLink[];
  readonly incoming: readonly IncomingLink[];
  readonly eligible_outgoing?: readonly OutgoingLink[];
}
export interface AnnotationDetail extends AnnotationItem {
  readonly summary: string;
  readonly access_scope: (typeof accessScopes)[number] | null;
  readonly tag_cascade_id: string;
  readonly tags: readonly AnnotationTag[];
  readonly components: readonly AnnotationComponent[];
  readonly program: readonly ComponentSnapshot[];
  readonly program_dependencies: readonly ComponentSnapshot[];
  readonly feeds: readonly AnnotationFeed[];
  readonly resources: readonly ResourceInput[];
  readonly outgoing: readonly OutgoingLink[];
  readonly incoming: readonly IncomingLink[];
  readonly friend_version: string;
  readonly non_blog_reference: AnnotationReference | null;
}

export interface AnnotationPage<T> {
  readonly items: readonly T[];
  readonly page: number;
  readonly page_size: number;
  readonly total: number;
}

export interface AnnotationHistoryItem {
  readonly id: string;
  readonly actor_name: string;
  readonly created_at: string;
  readonly reason?: string;
  readonly source: (typeof historySources)[number];
  readonly before: Readonly<Record<string, unknown>>;
  readonly after: Readonly<Record<string, unknown>>;
}

export interface AnnotationOptions extends SubmissionOptions {
  readonly cascades: readonly {
    readonly id: string;
    readonly level1: Pick<Option, 'id' | 'name'>;
    readonly level2: Pick<Option, 'id' | 'name'>;
  }[];
}

export type AnnotationTagInput =
  | { readonly id: string; readonly role: (typeof tagRoles)[number] }
  | { readonly name: string; readonly description?: string; readonly role: 'TERTIARY' };

export type FeedPatch = Omit<AnnotationFeed, 'id'> & { readonly id?: string };
export interface AnnotationFields {
  readonly name: string;
  readonly url: string;
  readonly summary: string;
  readonly blog_status: AnnotationItem['blog_status'];
  readonly is_ai_operated: boolean;
  readonly tag_cascade_id: string;
  readonly tags: readonly AnnotationTagInput[];
  readonly additional_components: readonly Pick<AdditionalComponent, 'id' | 'role'>[];
  readonly program: readonly ComponentInput[];
  readonly program_dependencies: readonly ComponentInput[];
  readonly feeds: readonly FeedPatch[];
  readonly resources: readonly ResourceInput[];
  readonly outgoing: readonly Pick<OutgoingLink, 'target_url' | 'link_status'>[];
}

export interface AnnotationPatch extends Partial<AnnotationFields> {
  readonly components?: readonly Pick<AnnotationComponent, 'id' | 'role'>[];
  readonly expected_revision: number;
  readonly friend_version: AnnotationDetail['friend_version'];
  readonly reason?: string;
  readonly complete_stages?: readonly AnnotationCompletionStage[];
}

interface AnnotationStageCounts {
  readonly blocked?: number;
  readonly pending: number;
  readonly completed: number;
}

export interface AnnotationStats {
  readonly total: number;
  readonly annotated: number;
  readonly unreviewed: number;
  readonly blog: number;
  readonly hybrid: number;
  readonly non_blog: number;
  readonly invalid_url_count: number;
  readonly actor_annotated: number;
  readonly actor_today_annotated: number;
  readonly stages: Readonly<Record<AnnotationMode, AnnotationStageCounts>>;
}

export interface AnnotationNext {
  readonly short_id: string;
}
