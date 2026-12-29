import type { SiteInput } from '../site-submission/site-submission.types.ts';

import {
  type AnnotationDetail,
  type AnnotationFriendSite,
  type AnnotationMode,
  type AnnotationOptions,
  type AnnotationPatch,
  type FriendIssue,
  friendReasons,
  type FriendTargets,
} from './annotation.types.ts';
import {
  annotationAPIPath,
  isAnnotationID,
  isReservedAnnotationID,
} from './annotation-contract.ts';
import {
  parseAnnotationDetail,
  parseAnnotationNext,
  parseAnnotationOptions,
  parseFriendSite,
  parseFriendTargets,
} from './annotation-responses.ts';

export type AnnotationResult =
  | { readonly kind: 'ready'; readonly detail: AnnotationDetail }
  | {
      readonly kind: 'error';
      readonly status: number;
      readonly issues?: readonly FriendIssue[];
      readonly code?: string;
    };

export type AnnotationNextResult =
  | { readonly kind: 'ready'; readonly shortId: string }
  | { readonly kind: 'empty' }
  | { readonly kind: 'error'; readonly status: number };

export async function requestAnnotation(
  shortId: string,
  input?: AnnotationPatch,
): Promise<AnnotationResult> {
  if (!isAnnotationID(shortId) || isReservedAnnotationID(shortId))
    return { kind: 'error', status: 404 };
  try {
    const response = await fetch(`${annotationAPIPath}/${shortId}`, {
      method: input ? 'PATCH' : 'GET',
      headers: input
        ? { Accept: 'application/json', 'Content-Type': 'application/json' }
        : { Accept: 'application/json' },
      ...(input ? { body: JSON.stringify(input) } : {}),
      credentials: 'same-origin',
      mode: 'same-origin',
      redirect: 'error',
      cache: 'no-store',
      signal: AbortSignal.timeout(15_000),
    });
    if (!response.ok) {
      let code: unknown;
      let issues: FriendIssue[] = [];
      if (response.status === 409 || response.status === 422) {
        const payload: unknown = await response.json().catch(() => null);
        if (typeof payload === 'object' && payload !== null && 'code' in payload) {
          code = payload.code;
          if ('invalid_params' in payload && Array.isArray(payload.invalid_params)) {
            issues = payload.invalid_params.flatMap((param: unknown) => {
              if (
                !param ||
                typeof param !== 'object' ||
                !('name' in param) ||
                typeof param.name !== 'string' ||
                !('reason' in param)
              )
                return [];
              const match = /^outgoing\[(\d+)\]\.target_url$/u.exec(param.name);
              const reason = friendReasons.find((entry) => entry === param.reason);
              return match && reason ? [{ index: Number(match[1]), reason }] : [];
            });
          }
        }
      }
      return {
        kind: 'error',
        status: response.status,
        ...(issues.length ? { issues } : {}),
        ...(typeof code === 'string' ? { code } : {}),
      };
    }
    const detail = parseAnnotationDetail(await response.json());
    return detail.short_id === shortId ? { kind: 'ready', detail } : { kind: 'error', status: 502 };
  } catch (error) {
    if (!(error instanceof Error)) throw error;
    return { kind: 'error', status: 502 };
  }
}

export async function requestAnnotationOptions(): Promise<AnnotationOptions | null> {
  try {
    const response = await fetch(`${annotationAPIPath}/options`, {
      headers: { Accept: 'application/json' },
      credentials: 'same-origin',
      mode: 'same-origin',
      redirect: 'error',
      cache: 'no-store',
      signal: AbortSignal.timeout(15_000),
    });
    return response.ok ? parseAnnotationOptions(await response.json()) : null;
  } catch (error) {
    if (!(error instanceof Error)) throw error;
    return null;
  }
}

export async function requestNextAnnotation(
  mode: AnnotationMode,
  excludeShortId?: string,
): Promise<AnnotationNextResult> {
  const query = new URLSearchParams({ mode });
  if (isAnnotationID(excludeShortId) && !isReservedAnnotationID(excludeShortId)) {
    query.set('exclude', excludeShortId);
  }
  try {
    const response = await fetch(`${annotationAPIPath}/next?${query}`, {
      method: 'GET',
      headers: { Accept: 'application/json' },
      credentials: 'same-origin',
      mode: 'same-origin',
      redirect: 'error',
      cache: 'no-store',
      signal: AbortSignal.timeout(15_000),
    });
    if (!response.ok) return { kind: 'error', status: response.status };
    const next = parseAnnotationNext(await response.json());
    return next.short_id ? { kind: 'ready', shortId: next.short_id } : { kind: 'empty' };
  } catch (error) {
    if (!(error instanceof Error)) throw error;
    return { kind: 'error', status: 502 };
  }
}

type FriendResult<T> =
  { kind: 'ready'; data: T } | { kind: 'error'; status: number; code?: string };

async function friendRequest<T>(
  shortId: string,
  query: string,
  parse: (v: unknown) => T,
  site?: SiteInput,
  signal?: AbortSignal,
): Promise<FriendResult<T>> {
  if (!isAnnotationID(shortId) || isReservedAnnotationID(shortId))
    return { kind: 'error', status: 404 };
  const timeout = AbortSignal.timeout(15000);
  try {
    const response = await fetch(`${annotationAPIPath}/${shortId}/friend-targets${query}`, {
      method: site ? 'POST' : 'GET',
      headers: {
        Accept: 'application/json',
        ...(site ? { 'Content-Type': 'application/json' } : {}),
      },
      ...(site ? { body: JSON.stringify(site) } : {}),
      credentials: 'same-origin',
      mode: 'same-origin',
      redirect: 'error',
      cache: 'no-store',
      signal: signal ? AbortSignal.any([signal, timeout]) : timeout,
    });
    if (!response.ok) {
      const value: unknown = await response.json().catch(() => null);
      return {
        kind: 'error',
        status: response.status,
        ...(value && typeof value === 'object' && 'code' in value && typeof value.code === 'string'
          ? { code: value.code }
          : {}),
      };
    }
    return { kind: 'ready', data: parse(await response.json()) };
  } catch (error) {
    if (!(error instanceof Error)) throw error;
    return { kind: 'error', status: 502 };
  }
}

export function searchFriendTargets(
  shortId: string,
  q: string,
  signal: AbortSignal,
): Promise<FriendResult<FriendTargets>> {
  return friendRequest(
    shortId,
    `?${new URLSearchParams({ q })}`,
    parseFriendTargets,
    undefined,
    signal,
  );
}
export function admitFriendTarget(
  shortId: string,
  site: SiteInput,
): Promise<FriendResult<AnnotationFriendSite>> {
  return friendRequest(shortId, '', parseFriendSite, site);
}
