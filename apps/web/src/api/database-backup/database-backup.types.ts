export const backupFileLimit = 512 * 1024 * 1024;
export const backupControlLimit = 32 * 1024;
export const backupBodyLimit = backupFileLimit + 1024 * 1024;
export const backupTimeoutMs = 30 * 60 * 1000;

export const legacyBackupDatasetNames = [
  'identity.users',
  'identity.oauth_identities',
  'identity.email_verification_codes',
  'identity.password_reset_tokens',
  'identity.user_management_permissions',
  'identity.api_clients',
  'identity.api_client_scopes',
  'identity.api_keys',
  'directory.site_claims',
  'directory.site_claim_attachments',
  'directory.site_ownerships',
  'directory.site_ownership_events',
  'directory.owner_friend_link_requests',
  'directory.sites',
  'directory.site_feeds',
  'directory.site_resources',
  'directory.site_icons',
  'directory.site_tags',
  'directory.software_components',
  'directory.software_component_dependencies',
  'directory.site_software_components',
  'directory.site_sources',
  'directory.site_origins',
  'directory.site_audits',
  'directory.site_changes',
  'directory.site_annotation_history',
  'directory.tag_cascades',
  'directory.tag_identity_aliases',
  'directory.tag_assignment_archive',
  'directory.tags',
  'directory.site_metrics',
  'directory.site_metric_events',
  'content.announcements',
  'content.announcement_revisions',
  'content.articles',
  'content.article_tags',
  'directory.site_monitoring_rounds',
  'operations.request_configs',
  'operations.task_settings',
  'operations.workers',
  'operations.schedules',
  'operations.runs',
  'operations.targets',
  'operations.signing_policy',
  'operations.signing_keys',
  'operations.signing_events',
  'operations.request_attempts',
  'operations.feed_documents',
  'operations.feed_items',
  'operations.route_state',
  'operations.task_events',
  'operations.task_idempotency',
  'operations.platform_backoff',
  'operations.request_statistics',
] as const;
export const backupDatasetNames = [
  'identity.users',
  'identity.oauth_identities',
  'identity.email_verification_codes',
  'identity.password_reset_tokens',
  'identity.user_management_permissions',
  'identity.api_clients',
  'identity.api_client_scopes',
  'identity.api_keys',
  'site_relations.site_claims',
  'site_relations.site_claim_attachments',
  'site_relations.site_ownerships',
  'site_relations.site_ownership_events',
  'site_relations.owner_friend_link_requests',
  'site_registry.sites',
  'blog.blogs',
  'site_review.profile_snapshots',
  'blog.site_feeds',
  'blog.site_resources',
  'blog.site_icons',
  'blog.site_tags',
  'taxonomy.software_components',
  'taxonomy.software_component_dependencies',
  'blog.site_software_components',
  'site_registry.site_sources',
  'site_registry.site_origins',
  'site_review.site_audits',
  'site_review.site_changes',
  'site_review.site_annotation_history',
  'taxonomy.tag_cascades',
  'taxonomy.tag_identity_aliases',
  'taxonomy.tag_assignment_archive',
  'taxonomy.tags',
  'site_registry.site_metrics',
  'site_registry.site_metric_events',
  'content.announcements',
  'content.announcement_revisions',
  'content.articles',
  'content.article_tags',
  'monitoring.site_monitoring_rounds',
  'operations.request_configs',
  'operations.task_settings',
  'operations.workers',
  'operations.schedules',
  'operations.runs',
  'operations.targets',
  'operations.signing_policy',
  'operations.signing_keys',
  'operations.signing_events',
  'operations.request_attempts',
  'operations.feed_documents',
  'operations.feed_items',
  'operations.route_state',
  'operations.task_events',
  'operations.task_idempotency',
  'operations.platform_backoff',
  'operations.request_statistics',
] as const;
export type BackupDatasetName =
  (typeof backupDatasetNames)[number] | (typeof legacyBackupDatasetNames)[number];
export interface BackupDataset {
  readonly name: BackupDatasetName;
  readonly count: number;
}
export interface BackupGraphCounts {
  readonly vertices: number;
  readonly edges: number;
}
export interface BackupIssue {
  readonly code: string;
  readonly dataset?: string;
}
export interface BackupSourceAdmin {
  readonly id: string;
  readonly username: string;
  readonly issues: readonly BackupIssue[];
}
export interface BackupInspection {
  readonly sha256: string;
  readonly version: 1 | 2;
  readonly schema_version: 3 | 4 | 5 | 6 | 7 | 8 | 9 | 10 | 11 | 12 | 13 | 14 | 15 | 16;
  readonly generated_at: string;
  readonly excluded_system_admin_id: string;
  readonly retained_system_admin_id: string;
  readonly datasets: readonly BackupDataset[];
  readonly graph: BackupGraphCounts;
  readonly source_admins: readonly BackupSourceAdmin[];
  readonly target_admins: number;
  readonly target_datasets: readonly BackupDataset[];
  readonly target_graph: BackupGraphCounts;
  readonly discards_tasks: boolean;
  readonly target_ready: boolean;
  readonly issues: readonly BackupIssue[];
  readonly can_restore: boolean;
}
export interface BackupRestoration {
  readonly status: 'restored';
  readonly sha256: string;
  readonly datasets: readonly BackupDataset[];
  readonly graph: BackupGraphCounts;
  readonly admin_mapping: { readonly source_id: string; readonly target_id: string };
}

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}
function isUUID(value: unknown): value is string {
  return typeof value === 'string' && /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/iu.test(value);
}
function isCount(value: unknown): value is number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0;
}
export function isDatasetName(value: unknown): value is BackupDatasetName {
  return [...backupDatasetNames, ...legacyBackupDatasetNames].some((name) => name === value);
}
function parseDatasets(
  value: unknown,
  schemaVersion?: BackupInspection['schema_version'],
): readonly BackupDataset[] | null {
  if (!Array.isArray(value) || value.length > backupDatasetNames.length) return null;
  const datasets: BackupDataset[] = [];
  const names = new Set<string>();
  for (const item of value) {
    if (
      !isRecord(item) ||
      !isDatasetName(item.name) ||
      !isCount(item.count) ||
      names.has(item.name)
    )
      return null;
    names.add(item.name);
    datasets.push({ name: item.name, count: item.count });
  }
  // Restore results omit the source schema version and can have any supported inventory.
  const versions = schemaVersion === undefined ? [5, 6, 8, 9, 12, 15] : [schemaVersion];
  const valid = versions.some((version) => {
    const inventory = version >= 15 ? backupDatasetNames : legacyBackupDatasetNames;
    const expected = inventory.filter((name) => {
      if (name === 'directory.site_changes') return version >= 12;
      if (name === 'directory.site_claim_attachments') return version >= 6;
      if (name === 'directory.site_annotation_history') return version >= 7;
      if (name.startsWith('operations.') || name === 'directory.site_monitoring_rounds')
        return version >= 9;
      return true;
    });
    return names.size === expected.length && expected.every((name) => names.has(name));
  });
  return valid ? datasets : null;
}
function parseGraph(value: unknown): BackupGraphCounts | null {
  if (!isRecord(value) || !isCount(value.vertices) || !isCount(value.edges)) return null;
  return { vertices: value.vertices, edges: value.edges };
}
function parseIssues(value: unknown): readonly BackupIssue[] | null {
  if (!Array.isArray(value)) return null;
  const issues: BackupIssue[] = [];
  for (const item of value) {
    if (
      !isRecord(item) ||
      typeof item.code !== 'string' ||
      !/^[a-z_]+$/u.test(item.code) ||
      (item.dataset !== undefined && typeof item.dataset !== 'string')
    )
      return null;
    issues.push({
      code: item.code,
      ...(item.dataset === undefined ? {} : { dataset: item.dataset }),
    });
  }
  return issues;
}
function parseSourceAdmins(value: unknown): readonly BackupSourceAdmin[] | null {
  if (!Array.isArray(value) || value.length === 0) return null;
  const admins: BackupSourceAdmin[] = [];
  const ids = new Set<string>();
  for (const item of value) {
    if (!isRecord(item) || !isUUID(item.id) || typeof item.username !== 'string') return null;
    const issues = parseIssues(item.issues);
    const id = item.id.toLowerCase();
    if (!issues || ids.has(id)) return null;
    ids.add(id);
    admins.push({ id: item.id, username: item.username, issues });
  }
  return admins;
}
function isHash(value: unknown): value is string {
  return typeof value === 'string' && /^[0-9a-f]{64}$/u.test(value);
}
export function parseBackupInspection(value: unknown): BackupInspection | null {
  if (
    !isRecord(value) ||
    !isHash(value.sha256) ||
    (value.version !== 1 && value.version !== 2) ||
    (value.schema_version !== 3 &&
      value.schema_version !== 4 &&
      value.schema_version !== 5 &&
      value.schema_version !== 6 &&
      value.schema_version !== 7 &&
      value.schema_version !== 8 &&
      value.schema_version !== 9 &&
      value.schema_version !== 10 &&
      value.schema_version !== 11 &&
      value.schema_version !== 12 &&
      value.schema_version !== 13 &&
      value.schema_version !== 14 &&
      value.schema_version !== 15 &&
      value.schema_version !== 16) ||
    typeof value.generated_at !== 'string' ||
    !Number.isFinite(Date.parse(value.generated_at)) ||
    typeof value.excluded_system_admin_id !== 'string' ||
    (value.version === 1
      ? !isUUID(value.excluded_system_admin_id)
      : value.schema_version !== 16 || value.excluded_system_admin_id !== '') ||
    !isCount(value.target_admins) ||
    typeof value.discards_tasks !== 'boolean' ||
    !isUUID(value.retained_system_admin_id) ||
    typeof value.target_ready !== 'boolean' ||
    typeof value.can_restore !== 'boolean'
  )
    return null;
  const datasets = parseDatasets(value.datasets, value.schema_version);
  const graph = parseGraph(value.graph);
  const issues = parseIssues(value.issues);
  const sourceAdmins = parseSourceAdmins(value.source_admins);
  const targetDatasets = parseDatasets(value.target_datasets, 16);
  const targetGraph = parseGraph(value.target_graph);
  if (
    !datasets ||
    !graph ||
    !issues ||
    !sourceAdmins ||
    !targetDatasets ||
    !targetGraph ||
    (value.version === 1 &&
      (sourceAdmins.length !== 1 || sourceAdmins[0]?.id !== value.excluded_system_admin_id)) ||
    (value.can_restore &&
      (!value.target_ready ||
        issues.length > 0 ||
        value.target_admins === 0 ||
        !sourceAdmins.some((admin) => admin.issues.length === 0)))
  )
    return null;
  return {
    sha256: value.sha256,
    version: value.version,
    schema_version: value.schema_version,
    generated_at: value.generated_at,
    excluded_system_admin_id: value.excluded_system_admin_id,
    retained_system_admin_id: value.retained_system_admin_id,
    datasets,
    graph,
    issues,
    source_admins: sourceAdmins,
    target_admins: value.target_admins,
    target_datasets: targetDatasets,
    target_graph: targetGraph,
    discards_tasks: value.discards_tasks,
    target_ready: value.target_ready,
    can_restore: value.can_restore,
  };
}
export function parseBackupRestoration(value: unknown): BackupRestoration | null {
  if (
    !isRecord(value) ||
    value.status !== 'restored' ||
    !isHash(value.sha256) ||
    !isRecord(value.admin_mapping) ||
    !isUUID(value.admin_mapping.source_id) ||
    !isUUID(value.admin_mapping.target_id)
  )
    return null;
  const datasets = parseDatasets(value.datasets);
  const graph = parseGraph(value.graph);
  if (!datasets || !graph) return null;
  return {
    status: 'restored',
    sha256: value.sha256,
    datasets,
    graph,
    admin_mapping: {
      source_id: value.admin_mapping.source_id,
      target_id: value.admin_mapping.target_id,
    },
  };
}
