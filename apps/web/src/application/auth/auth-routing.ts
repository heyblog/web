import { stripPrivateUserSearch } from '../../shared/user-search.ts';

export function safeNext(value: FormDataEntryValue | string | null | undefined): string {
  if (typeof value !== 'string') return '/dashboard';
  const path = value.trim();
  if (
    !path.startsWith('/') ||
    path.startsWith('//') ||
    path.includes('\\') ||
    [...path].some((character) => character.charCodeAt(0) < 32 || character.charCodeAt(0) === 127)
  )
    return '/dashboard';
  const target = new URL(path, 'https://local.invalid');
  stripPrivateUserSearch(target);
  return target.origin === 'https://local.invalid' && !target.pathname.startsWith('//')
    ? target.pathname + target.search + target.hash
    : '/dashboard';
}

// Older sign-in links can wrap the real destination in a confirmation step.
export function loginDestination(value: FormDataEntryValue | string | null | undefined): string {
  const destination = safeNext(value);
  const step = /^\/(?:login|complete-profile)\/?(?:[?#]|$)/u;
  if (!step.test(destination)) return destination;
  const next = safeNext(new URL(destination, 'https://local.invalid').searchParams.get('next'));
  return step.test(next) ? '/dashboard' : next;
}

export function loginLocation(next: string): string {
  return `/login?next=${encodeURIComponent(loginDestination(next))}`;
}
