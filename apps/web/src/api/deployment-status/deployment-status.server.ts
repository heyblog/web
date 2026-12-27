import { copySetCookie, requestAuthAPI } from '../auth/auth.server.ts';
import { parseReadiness, type Readiness } from '../task-center/edge.types.ts';

import { parseDeploymentStatus } from './deployment-status.responses.ts';
import type { DeploymentStatus } from './deployment-status.types.ts';

export type DeploymentStatusResult =
  | { readonly ok: true; readonly value: DeploymentStatus; readonly headers: Headers }
  | { readonly ok: false; readonly status: number; readonly headers: Headers };

export async function readDeploymentStatus(request: Request): Promise<DeploymentStatusResult> {
  const response = await requestAuthAPI(request, '/api/web/management/deployment-status');
  const payload: unknown = await response.json().catch(() => null);
  if (!response.ok) return { ok: false, status: response.status, headers: response.headers };
  const value = parseDeploymentStatus(payload);
  return value
    ? { ok: true, value, headers: response.headers }
    : { ok: false, status: 502, headers: response.headers };
}

export async function readDeploymentPanel(request: Request) {
  const [deployment, edge] = await Promise.allSettled([
    readDeploymentStatus(request),
    requestAuthAPI(request, '/api/web/management/tasks/readiness'),
  ]);
  const headers = new Headers();
  let readiness: Readiness | null = null;
  if (deployment.status === 'fulfilled') {
    for (const cookie of deployment.value.headers.getSetCookie())
      headers.append('Set-Cookie', cookie);
  }
  if (edge.status === 'fulfilled') {
    copySetCookie(edge.value, headers);
    try {
      const data: unknown = await edge.value.json();
      if (edge.value.ok) readiness = parseReadiness(data);
    } catch (error) {
      if (!(error instanceof Error)) throw error;
    }
  }
  return {
    status:
      deployment.status === 'fulfilled' && deployment.value.ok ? deployment.value.value : null,
    readiness,
    headers,
  };
}
