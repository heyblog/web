import type { AuditAction, AuditIntent } from '../site-submission/site-submission.types.ts';

export const siteVisibilities = ['VISIBLE', 'HIDDEN', 'REMOVED'] as const;
export type SiteVisibility = (typeof siteVisibilities)[number];

export interface ManagedSiteAudit {
  readonly id?: string;
  readonly action: AuditAction;
  readonly intent?: AuditIntent;
}

export interface ManagedSite {
  readonly owned?: boolean;
  readonly short_id: string;
  readonly custom_id?: string;
  readonly name: string;
  readonly url: string;
  readonly access_scope: 'CN' | 'GL' | 'NONE' | 'ALL' | '';
  readonly visibility: SiteVisibility;
  readonly visibility_reason?: string;
  readonly revision: number;
  readonly joined_at: string;
  readonly updated_at: string;
  readonly pending_audit?: ManagedSiteAudit;
}

export interface ManagedSitePage {
  readonly items: readonly ManagedSite[];
  readonly page: number;
  readonly page_size: number;
  readonly total_items: number;
  readonly total_pages: number;
}
