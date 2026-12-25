import { listPageNumber } from '../site-management/pagination.ts';

interface ReviewListFilters {
  readonly status: string;
  readonly intent: string;
}

export function reviewListQuery(search: URLSearchParams) {
  const status = search.get('status') ?? 'PENDING';
  // Older bookmarks used action. Treat them as the matching displayed request type.
  const intent = search.get('intent') ?? search.get('action') ?? '';
  const page = listPageNumber(search);
  const query = new URLSearchParams({ page: String(page), page_size: '20' });
  if (status) query.set('status', status);
  if (intent) query.set('intent', intent);
  return { status, intent, page, query };
}

export function reviewListPath(filters: ReviewListFilters, page: number): string {
  const query = new URLSearchParams({
    status: filters.status,
    intent: filters.intent,
    page: String(page),
  });
  return `/management/site-submissions?${query}`;
}
