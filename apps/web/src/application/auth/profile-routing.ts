import type { SessionUser } from '../../api/auth/auth.types.ts';

import { loginDestination, loginLocation } from './auth-routing.ts';

export function isAccountPage(path: string): boolean {
  return /^\/(dashboard|management|tasks|annotation)(\/|$)/u.test(path);
}

export function confirmationLocation(next: string): string {
  return `/complete-profile?next=${encodeURIComponent(loginDestination(next))}`;
}

export function afterLogin(next: string, user: SessionUser): string {
  return user.profile_confirmation_required ? confirmationLocation(next) : loginDestination(next);
}

export function profileRedirect(url: URL, user: SessionUser | null): string | null {
  if (isAccountPage(url.pathname)) {
    const next = url.pathname + url.search;
    if (!user) return loginLocation(next);
    if (user.profile_confirmation_required) return confirmationLocation(next);
  }
  return null;
}
