export function publicAnnouncementPage(params: URLSearchParams): number | null {
  const value = params.get('page') ?? '1';
  return params.getAll('page').length <= 1 &&
    /^[1-9]\d*$/u.test(value) &&
    Number.isSafeInteger(Number(value))
    ? Number(value)
    : null;
}

export function publicAnnouncementHref(page: number, id?: string): string {
  return `/announcements${id ? `/${encodeURIComponent(id)}` : ''}${page > 1 ? `?page=${page}` : ''}`;
}
