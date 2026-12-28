import { list, oneOf, record, timestamp } from './site-parsing.ts';

const outcomes = ['OK', 'FAIL', 'UNKNOWN', 'SKIPPED'] as const;
export type CheckOutcome = (typeof outcomes)[number];

export interface SiteCheck {
  readonly roundAt: string;
  readonly edgeOne: CheckOutcome;
  readonly cloudflare: CheckOutcome;
}

export async function requestSiteChecks(
  shortId: string,
  signal: AbortSignal,
  fetcher = fetch,
): Promise<readonly SiteCheck[]> {
  const response = await fetcher(`/api/web/public/site-checks/${encodeURIComponent(shortId)}`, {
    signal,
    cache: 'no-store',
    headers: { Accept: 'application/json' },
  });
  if (!response.ok) throw new TypeError('Site checks unavailable');
  const data = record(await response.json());
  return list(data.rounds, (value) => {
    const round = record(value);
    return {
      roundAt: timestamp(round.roundAt),
      edgeOne: oneOf(round.edgeOne, outcomes),
      cloudflare: oneOf(round.cloudflare, outcomes),
    };
  });
}
