import { isRecord } from '../announcements/announcements.types.ts';
import { isSiteMetricCounts } from '../site-metrics/site-metrics.types.ts';

import type { SiteCardView } from './site-card.types.ts';

export type RandomSite = Pick<
  SiteCardView,
  | 'shortId'
  | 'name'
  | 'summary'
  | 'isAiOperated'
  | 'homepageUrl'
  | 'metrics'
  | 'classification'
  | 'accessScope'
  | 'warnings'
>;
export interface RandomSiteView {
  readonly site: RandomSite | null;
}

function isRandomSite(site: unknown): site is RandomSite {
  if (!isRecord(site) || typeof site.homepageUrl !== 'string') return false;
  const url = URL.parse(site.homepageUrl);
  return (
    url !== null &&
    (url.protocol === 'https:' || url.protocol === 'http:') &&
    !url.username &&
    !url.password &&
    typeof site.shortId === 'string' &&
    /^[0-9A-Za-z]{9}$/u.test(site.shortId) &&
    typeof site.name === 'string' &&
    typeof site.summary === 'string' &&
    typeof site.isAiOperated === 'boolean' &&
    isSiteMetricCounts(site.metrics) &&
    (site.accessScope === null ||
      site.accessScope === 'ALL' ||
      site.accessScope === 'NONE' ||
      site.accessScope === 'GL' ||
      site.accessScope === 'CN') &&
    (site.classification === null ||
      (isRecord(site.classification) &&
        isRecord(site.classification.level1) &&
        typeof site.classification.level1.name === 'string' &&
        isRecord(site.classification.level2) &&
        typeof site.classification.level2.name === 'string')) &&
    Array.isArray(site.warnings) &&
    site.warnings.every(
      (item: unknown) =>
        isRecord(item) && typeof item.name === 'string' && typeof item.description === 'string',
    )
  );
}

export function parseRandomSite(value: unknown): RandomSiteView | null {
  return isRecord(value) && (value.site === null || isRandomSite(value.site))
    ? { site: value.site }
    : null;
}
