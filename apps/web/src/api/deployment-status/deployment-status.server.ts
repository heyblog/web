import { requestAuthAPI } from '../auth/auth.server.ts';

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
