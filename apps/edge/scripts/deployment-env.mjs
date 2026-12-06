import { z } from 'zod';

export const requiredSetting = z.string({ error: 'is required' }).regex(/\S/u, 'is required');

export function deploymentEnvironment(fields) {
  const result = z.object(fields).safeParse(process.env);
  if (result.success) return result.data;
  const problems = result.error.issues.map((issue) => `${issue.path.join('.')} ${issue.message}`);
  console.error(['Invalid deployment environment:', ...problems].join('\n'));
  process.exit(1);
}
