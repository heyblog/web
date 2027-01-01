import { utf8Length } from '../../shared/text-length.ts';

const domainLabel = /^[\p{L}\p{N}](?:[\p{L}\p{N}-]{0,61}[\p{L}\p{N}])?$/u;

// Keep unmasked addresses out of SSR and island props even during an API rollout.
export function displayEmail(value: string): string {
  if (!value) return '';
  const [local, domain, extra] = value.split('@');
  if (
    !local ||
    !domain ||
    extra !== undefined ||
    /[\s\p{Cc}]/u.test(value) ||
    /(^\.|\.$|\.\.|[()<>,:;"\\[\]])/u.test(local) ||
    !domain.includes('.') ||
    utf8Length(domain) > 253 ||
    !domain.split('.').every((label) => domainLabel.test(label))
  )
    return '***';
  const [first, second] = Array.from(local);
  return `${second && first !== '*' ? first : ''}***@${domain}`;
}
