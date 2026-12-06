import { z } from 'zod';

import type { Platform } from './protocol.ts';

export const serviceTokenSchema = z
  .string({ error: 'is required and must be a string' })
  .min(1, 'is required')
  .pipe(
    z
      .string()
      .min(32, 'must be at least 32 characters long')
      .regex(/^\S+$/u, 'must not contain whitespace'),
  );

const lastProblem = new Map<Platform, string>();

export function runtimeServiceToken(platform: Platform, value: unknown): string {
  const result = serviceTokenSchema.safeParse(value);
  if (result.success) {
    lastProblem.delete(platform);
    return result.data;
  }
  const reason = result.error.issues.map((issue) => issue.message).join(', ');
  if (lastProblem.get(platform) !== reason) {
    console.error(`${platform} configuration invalid: EDGE_SERVICE_TOKEN ${reason}`);
    lastProblem.set(platform, reason);
  }
  return '';
}
