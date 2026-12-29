import {
  annotationFilters,
  type AnnotationMode,
  annotationModes,
  type AnnotationProgress,
  annotationProgressFilters,
} from './annotation.types.ts';

export const annotationAPIPath = '/api/web/management/site-annotations';
export const annotationSearchLimit = 160;
export const annotationBodyLimit = 256 * 1024;

const reservedAnnotationIDs = new Set(['options', 'stats', 'next', 'sites']);

export function isAnnotationID(value: string | undefined): value is string {
  return Boolean(value && /^[a-zA-Z0-9_-]{1,64}$/u.test(value));
}

export function isReservedAnnotationID(value: string | undefined): boolean {
  return Boolean(value && reservedAnnotationIDs.has(value));
}

export function annotationMode(value: string | null): AnnotationMode {
  return annotationModes.find((mode) => mode === value) ?? 'quick';
}

export function annotationProgress(value: string | null): AnnotationProgress {
  return annotationProgressFilters.find((progress) => progress === value) ?? 'pending';
}

export function annotationStatus(
  value: string | null,
  fallback: 'ALL' | 'UNREVIEWED' = 'UNREVIEWED',
): (typeof annotationFilters)[number] {
  return annotationFilters.find((status) => status === value) ?? fallback;
}

function hasAnnotationProgressQuery(query: URLSearchParams): boolean {
  return query.has('mode') || query.has('progress') || !query.has('status');
}

export function annotationQuery(
  source: URLSearchParams,
  scope: 'list' | 'history',
): URLSearchParams {
  const query = new URLSearchParams();
  if (scope === 'list') {
    if (hasAnnotationProgressQuery(source)) {
      query.set('mode', annotationMode(source.get('mode')));
      query.set(
        'progress',
        source.has('progress') ? annotationProgress(source.get('progress')) : 'all',
      );
      query.set('status', annotationStatus(source.get('status'), 'ALL'));
    } else {
      query.set('status', annotationStatus(source.get('status')));
    }
    const q = source.get('q')?.trim().slice(0, annotationSearchLimit);
    if (q) query.set('q', q);
  }
  const page = source.get('page');
  if (page && /^(?:[1-9]\d{0,5}|1000000)$/u.test(page)) query.set('page', page);
  return query;
}

export function annotationTarget(
  path: string,
  method: string,
  query: URLSearchParams,
): string | null {
  const [id, child, ...rest] = path.split('/');
  if (rest.length) return null;
  if (isAnnotationID(id) && !isReservedAnnotationID(id) && child === 'friend-targets') {
    if (method === 'POST') return `/${id}/friend-targets`;
    const q = query.get('q')?.trim();
    if (method === 'GET' && q && q.length <= 2048)
      return `/${id}/friend-targets?${new URLSearchParams({ q })}`;
    return null;
  }
  if (method === 'GET') {
    if (path === '') return `?${annotationQuery(query, 'list')}`;
    if (path === 'options') return '/options';
    if (path === 'stats') return '/stats';
    if (path === 'next') {
      const parameters = new URLSearchParams();
      if (query.has('mode')) parameters.set('mode', annotationMode(query.get('mode')));
      const exclude = query.get('exclude')?.trim();
      if (isAnnotationID(exclude) && !isReservedAnnotationID(exclude)) {
        parameters.set('exclude', exclude);
      }
      return `/next${parameters.size ? `?${parameters}` : ''}`;
    }
    if (isAnnotationID(id) && !isReservedAnnotationID(id)) {
      if (child === undefined) return `/${id}`;
      if (child === 'history') {
        const parameters = annotationQuery(query, 'history');
        return `/${id}/history${parameters.size ? `?${parameters}` : ''}`;
      }
    }
  }
  if (
    method === 'PATCH' &&
    isAnnotationID(id) &&
    !isReservedAnnotationID(id) &&
    child === undefined
  )
    return `/${id}`;
  return null;
}
