import { glob } from 'astro/loaders';
import { z } from 'astro/zod';
import { defineCollection, reference } from 'astro:content';

import { contentRoot, memberSchema, readMemberSnapshot } from './content-sources';

function markdownDirectory(directory: string) {
  return glob({
    pattern: ['**/*.mdx', '**/*.md'],
    base: new URL(directory, contentRoot),
  });
}

const snapshot = readMemberSnapshot();
const editorIds = new Set(snapshot.map((member) => member.id));
const editors = z.array(
  reference('members').refine((editor) => editorIds.has(editor.id), {
    message: 'Editor ID must match a member in contents/members.json.',
  }),
);

const members = defineCollection({
  loader: async () => snapshot,
  schema: memberSchema,
});

const blogs = defineCollection({
  loader: markdownDirectory('blogs'),
  schema: z.object({
    title: z.string(),
    description: z
      .string()
      .trim()
      .nullish()
      .transform((value) => value || undefined),
    create_time: z.date(),
    update_time: z.date().optional(),
    category: z.string(),
    editors,
    tags: z.array(z.string()).default([]),
    sort: z.number().int().optional(),
    top: z.boolean().default(false),
  }),
});

const docs = defineCollection({
  loader: markdownDirectory('docs'),
  schema: z.object({
    title: z.string(),
    description: z.string(),
    create_time: z.date(),
    update_time: z.date().optional(),
    editors,
  }),
});

const pages = defineCollection({
  loader: markdownDirectory('pages'),
  schema: z.object({
    title: z.string(),
    create_time: z.date().optional(),
    update_time: z.date().optional(),
  }),
});

export const collections = {
  blogs,
  docs,
  pages,
  members,
};
