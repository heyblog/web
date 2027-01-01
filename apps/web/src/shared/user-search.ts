// A legacy link may be nested in returnTo, then encoded again in a login URL.
export function containsEmailMarker(value: string): boolean {
  return /@|%(?:25)*40/u.test(value);
}

export function stripPrivateUserSearch(url: URL): boolean {
  const params = url.searchParams;
  const users = /^\/management\/users(?:\/|$)/u.test(url.pathname);
  let changed = false;
  for (const name of ['q', 'returnTo', 'next']) {
    const sensitive = params.getAll(name).some((value) => {
      if (!containsEmailMarker(value)) return false;
      if (users) return true;
      return name !== 'q' && /(?:\/|%(?:25)*2f)management(?:\/|%(?:25)*2f)users\b/iu.test(value);
    });
    if (sensitive) {
      params.delete(name);
      changed = true;
    }
  }
  return changed;
}
