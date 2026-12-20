import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';

import { z } from 'astro/zod';

import { memberStatusKeys } from './shared/content/member-status.ts';

export const contentRoot = new URL('../../../contents/', import.meta.url);

export const memberSchema = z.object({
  id: z.string().regex(/^\S+$/u),
  nickname: z.string().optional(),
  url: z.url({ protocol: /^https?$/u }).optional(),
  title: z.string(),
  description: z.string(),
  tags: z.array(z.string()).default([]),
  status: z.enum(memberStatusKeys).default('ACTIVE'),
  join_time: z.iso.date().optional(),
  leave_time: z.iso.date().optional(),
  sort: z.number().int().optional(),
});

export function parseMemberSnapshot(data: Buffer, ref: string) {
  const pin = /^commit=[0-9a-f]{40}\r?\nsha256=([0-9a-f]{64})$/u.exec(ref.trim());
  if (!pin) {
    throw new Error('Expected a full commit SHA and SHA-256 digest in contents/members.ref.');
  }
  if (createHash('sha256').update(data).digest('hex') !== pin[1]) {
    throw new Error(
      'contents/members.json does not match contents/members.ref. Restore or export both files together.',
    );
  }

  let input: unknown;
  try {
    input = JSON.parse(data.toString('utf8'));
  } catch {
    throw new Error('Invalid JSON in contents/members.json.');
  }
  const result = memberSchema.array().min(1).safeParse(input);
  if (!result.success) {
    const issue = result.error.issues[0];
    throw new Error(
      `Invalid contents/members.json at ${issue.path.join('.') || 'root'}: ${issue.message}`,
    );
  }
  const ids = new Set<string>();
  for (const [index, member] of result.data.entries()) {
    const id = member.id.toLowerCase();
    if (ids.has(id)) {
      throw new Error(`Duplicate member ID in contents/members.json at ${index}.id.`);
    }
    ids.add(id);
  }
  return result.data;
}

export function readMemberSnapshot() {
  let data: Buffer;
  let ref: string;
  try {
    data = readFileSync(new URL('members.json', contentRoot));
    ref = readFileSync(new URL('members.ref', contentRoot), 'utf8');
  } catch {
    throw new Error(
      'Cannot read the member snapshot. Restore contents/members.json and contents/members.ref.',
    );
  }
  return parseMemberSnapshot(data, ref);
}
