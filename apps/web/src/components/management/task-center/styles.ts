export const inputClass =
  'min-h-11 w-full min-w-0 rounded-md border border-line-strong bg-surface px-3 text-base text-fg outline-none focus:ring-2 focus:ring-focus disabled:bg-subtle disabled:text-fg-subtle sm:min-h-10';
export const buttonClass =
  'inline-flex min-h-11 items-center justify-center gap-2 rounded-md border border-line-strong px-4 text-sm font-medium hover:bg-subtle disabled:cursor-not-allowed disabled:opacity-50 sm:min-h-10';
export const primaryClass =
  'inline-flex min-h-11 items-center justify-center gap-2 rounded-md bg-primary px-4 text-sm font-medium text-primary-fg hover:bg-primary-hover disabled:cursor-not-allowed disabled:opacity-50 sm:min-h-10';
export const panelClass = 'grid min-w-0 gap-6 rounded-md border border-line bg-surface p-6';
export const fieldClass = 'grid min-w-0 gap-2 text-sm font-medium';

const badgeTones = {
  success: 'bg-success-bg text-success-fg',
  warning: 'bg-warning-bg text-warning-fg',
  danger: 'bg-danger-bg text-danger-fg',
  info: 'bg-info-bg text-info-fg',
  neutral: 'bg-subtle text-fg-muted',
};
export function badgeClass(tone: keyof typeof badgeTones) {
  return `inline-flex min-h-5 w-fit items-center gap-1 rounded-full px-2 text-xs font-medium ${badgeTones[tone]}`;
}
