import { isDate, isRecord } from '../announcements/announcements.types.ts';
import { fetchApiJson } from '../transport/client.server.ts';

export interface RecentBlog {
  shortId: string;
  name: string;
  host: string;
  approvedAt: string;
}

function isBlog(value: unknown): value is RecentBlog {
  return (
    isRecord(value) &&
    typeof value.shortId === 'string' &&
    /^[0-9A-Za-z]{9}$/.test(value.shortId) &&
    typeof value.name === 'string' &&
    value.name.trim().length > 0 &&
    typeof value.host === 'string' &&
    value.host.trim().length > 0 &&
    isDate(value.approvedAt)
  );
}

export function parseRecentBlogs(value: unknown): readonly RecentBlog[] | null {
  if (!isRecord(value)) return null;
  const { recentBlogs } = value;
  return Array.isArray(recentBlogs) && recentBlogs.length <= 10 && recentBlogs.every(isBlog)
    ? recentBlogs
    : null;
}

export async function loadRecentBlogs(request: Request): Promise<readonly RecentBlog[] | null> {
  const result = await fetchApiJson<unknown>('/api/web/public/home/recent-blogs', {
    request,
    signal: request.signal,
    timeoutMs: 2000,
  });
  return result.kind === 'success' ? parseRecentBlogs(result.data) : null;
}
