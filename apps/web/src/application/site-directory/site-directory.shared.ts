import type {
  SiteDirectoryAccess,
  SiteDirectoryFeed,
  SiteDirectoryFilterName,
  SiteDirectoryOrder,
  SiteDirectoryQuery,
  SiteDirectoryStatus,
} from '../../api/sites/site-directory.types.ts';

export function parseSiteDirectorySearchParams(parameters: URLSearchParams): SiteDirectoryQuery {
  const pageValue = Number.parseInt(parameters.get('page') ?? '1', 10);
  const feedValue = parameters.get('feed');
  const sortValue = parameters.get('sort');
  const orderValue = parameters.get('order');
  const statusValue = parameters.get('status');
  return {
    page: Number.isInteger(pageValue) && pageValue > 0 ? pageValue : 1,
    q: (parameters.get('q') ?? '').trim().slice(0, 100),
    level1: validName(parameters.get('level1')),
    level2: validName(parameters.get('level1')) ? validName(parameters.get('level2')) : '',
    tertiary: uniqueNames(parameters.getAll('tertiary')),
    warning: uniqueNames(parameters.getAll('warning')),
    technology: uniqueValues(parameters.getAll('technology')),
    access: uniqueValues(parameters.getAll('access')).filter(isDirectoryAccess),
    feed: isDirectoryFeed(feedValue) ? feedValue : 'any',
    status: isDirectoryStatus(statusValue) ? statusValue : 'normal',
    sort: sortValue === 'updated' ? 'updated' : 'joined',
    order: isDirectoryOrder(orderValue) ? orderValue : 'desc',
  };
}

function uniqueValues(values: readonly string[]): readonly string[] {
  return [...new Set(values.map((value) => value.trim()).filter(Boolean))].slice(0, 20);
}

function isDirectoryFeed(value: string | null): value is SiteDirectoryFeed {
  return value === 'any' || value === 'with' || value === 'without';
}

function isDirectoryOrder(value: string | null): value is SiteDirectoryOrder {
  return value === 'asc' || value === 'desc';
}

function isDirectoryStatus(value: string | null): value is SiteDirectoryStatus {
  return value === 'normal' || value === 'abnormal';
}

function isDirectoryAccess(value: string): value is SiteDirectoryAccess {
  return value === 'ALL' || value === 'CN' || value === 'NONE' || value === 'GL';
}

function validName(value: string | null): string {
  const name = value?.trim() ?? '';
  return Array.from(name).length <= 120 ? name : '';
}

function uniqueNames(values: readonly string[]): readonly string[] {
  const seen = new Set<string>();
  return values
    .map(validName)
    .filter((name) => {
      const key = name.toLowerCase();
      if (!name || seen.has(key)) return false;
      seen.add(key);
      return true;
    })
    .slice(0, 20);
}

export function toggleDirectoryFilter(
  query: SiteDirectoryQuery,
  name: SiteDirectoryFilterName,
  value: string,
  selected: boolean,
): SiteDirectoryQuery {
  const remaining = query[name].filter((item) => item.toLowerCase() !== value.toLowerCase());
  const values = selected ? [...remaining, value] : remaining;
  return name === 'access'
    ? { ...query, access: values.filter(isDirectoryAccess) }
    : { ...query, [name]: values };
}

export function clearDirectoryFilters(query: SiteDirectoryQuery): SiteDirectoryQuery {
  return {
    ...query,
    level1: '',
    level2: '',
    tertiary: [],
    warning: [],
    technology: [],
    access: [],
    feed: 'any',
  };
}
