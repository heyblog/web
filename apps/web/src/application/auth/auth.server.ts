import { parseSessionResponse } from '../../api/auth/auth.responses.ts';
import {
  applySessionRotation,
  requestAuthAPI,
  sessionCookies,
} from '../../api/auth/auth.server.ts';
import type { SessionUser } from '../../api/auth/auth.types.ts';

export class SessionUnavailableError extends Error {
  readonly name = 'SessionUnavailableError';
  readonly status: number;

  constructor(status: number) {
    super('session service is temporarily unavailable');
    this.status = status;
  }
}

async function sessionUser(response: Response): Promise<SessionUser> {
  if (!response.ok) {
    await response.body?.cancel();
    throw new SessionUnavailableError(response.status);
  }
  const user = parseSessionResponse(await response.json().catch(() => null));
  if (!user) throw new SessionUnavailableError(502);
  return user;
}

export async function readSessionUser(
  request: Request,
  headers: Headers,
): Promise<SessionUser | null> {
  const cookies = sessionCookies(request);
  if (cookies.access) {
    const current = await requestAuthAPI(request, '/api/web/auth/me');
    if (current.status !== 401) return sessionUser(current);
    await current.body?.cancel();
  }
  if (!cookies.refresh) return null;
  const response = await requestAuthAPI(request, '/api/web/auth/refresh', { method: 'POST' });
  if (response.status === 401) {
    await response.body?.cancel();
    return null;
  }
  const user = await sessionUser(response);
  if (!applySessionRotation(request, response, headers)) throw new SessionUnavailableError(502);
  return user;
}

export { safeNext } from './auth-routing.ts';

export function pageLocation(request: Request, path: string): string {
  return new URL(path, request.url).toString();
}
