import { requestRandomSite } from '../../api/sites/site-random.browser.ts';
import { parseRandomSite, type RandomSite } from '../../api/sites/site-random.types.ts';

import { siteGoParameterMessage } from './site-go.shared.ts';

export type SiteGoSelection =
  { kind: 'success'; site: RandomSite | null } | { kind: 'error'; message: string };

export async function previewRandomSite(
  level1: string,
  level2: string,
  signal: AbortSignal,
  fetcher: typeof fetch = fetch,
): Promise<SiteGoSelection> {
  const unavailable = { kind: 'error', message: '暂时无法获取博客，请稍后重试。' } as const;
  try {
    const response = await requestRandomSite(level1, level2, { signal, fetch: fetcher });
    if (response.status === 400) {
      const problem: unknown = await response.json();
      const code =
        typeof problem === 'object' &&
        problem !== null &&
        'code' in problem &&
        typeof problem.code === 'string'
          ? problem.code
          : undefined;
      return { kind: 'error', message: siteGoParameterMessage(code) };
    }
    if (!response.ok) return unavailable;
    const data = parseRandomSite(await response.json());
    return data ? { kind: 'success', site: data.site } : unavailable;
  } catch {
    return unavailable;
  }
}

export async function copySiteGoLink(
  link: string,
  clipboard: Pick<Clipboard, 'writeText'> | undefined,
): Promise<boolean> {
  try {
    if (!clipboard) return false;
    await clipboard.writeText(link);
    return true;
  } catch {
    return false;
  }
}
