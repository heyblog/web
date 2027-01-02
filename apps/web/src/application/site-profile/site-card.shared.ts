interface SiteIdentifier {
  shortId: string;
}

export function siteDetailPath(site: SiteIdentifier): string {
  return `/site/${encodeURIComponent(site.shortId)}`;
}

export function formatSiteJoinedAt(value: string): string {
  const date = new Date(value);
  return Number.isNaN(date.getTime())
    ? '已加入目录'
    : date.toISOString().slice(0, 7).replace('-', '/');
}

export function formatSiteUpdatedAt(value: string): string {
  const date = new Date(value);
  return Number.isNaN(date.getTime())
    ? '信息更新时间未知'
    : date.toISOString().slice(0, 10).replaceAll('-', '/');
}
