import type { AnnotationItem } from '@/api/site-annotation/annotation.types';

export const inputClass =
  'min-h-11 w-full min-w-0 rounded-md border border-line-strong bg-surface px-3 text-sm disabled:cursor-not-allowed disabled:bg-subtle disabled:text-fg-muted sm:min-h-10';
export const primaryClass =
  'inline-flex min-h-11 items-center justify-center rounded-md bg-primary px-4 text-sm font-medium text-white hover:bg-primary-hover disabled:cursor-not-allowed disabled:opacity-50 sm:min-h-10';
export const buttonClass =
  'inline-flex min-h-11 items-center justify-center rounded-md border border-line-strong bg-surface px-4 text-sm font-medium hover:bg-subtle disabled:cursor-not-allowed disabled:opacity-50 sm:min-h-10';
export const linkClass =
  'inline-flex min-h-11 items-center text-sm font-medium text-tint-fg hover:underline sm:min-h-10';
export const fieldClass = 'grid min-w-0 gap-1.5 text-sm font-medium';
export const sectionClass =
  'grid min-w-0 gap-4 rounded-md border border-line bg-surface p-4 sm:p-6';
export const rowClass =
  'grid min-w-0 items-end gap-3 rounded-sm border border-line p-3 sm:grid-cols-2';
export const warningClass =
  'grid gap-2 rounded-md border border-warning-border bg-warning-bg p-4 text-sm text-warning-fg';

export const statusBadgeClasses = {
  BLOG: 'bg-success-bg text-success-fg',
  UNREVIEWED: 'bg-warning-bg text-warning-fg',
  HYBRID: 'bg-subtle text-tint-fg',
  NON_BLOG: 'bg-subtle text-fg-muted',
  URL_INVALID: 'bg-danger-bg text-danger-fg',
} satisfies Record<AnnotationItem['blog_status'], string>;
