import { Deadline } from './deadline.ts';
import { chunkBytes } from './response.ts';

export type Challenge = {
  provider: 'cloudflare' | 'aws' | 'edgeone' | 'aliyun' | 'vercel' | 'generic';
  confidence: 'confirmed' | 'suspected';
};

export function headerChallenge(response: Response): Challenge | undefined {
  const { headers } = response;
  if (headers.get('cf-mitigated')?.toLowerCase() === 'challenge')
    return { provider: 'cloudflare', confidence: 'confirmed' };
  const action = headers.get('x-amzn-waf-action')?.toLowerCase();
  if (action === 'challenge' || action === 'captcha')
    return { provider: 'aws', confidence: 'confirmed' };
  if (headers.get('x-vercel-mitigated')?.toLowerCase() === 'challenge')
    return { provider: 'vercel', confidence: 'confirmed' };
  if ([301, 302, 303, 307, 308].includes(response.status)) {
    const location = headers.get('location') ?? '';
    if (
      headers.has('cf-ray') &&
      /[?&]__cf_chl_[\w_]+=|\/cdn-cgi\/challenge-platform\//iu.test(location)
    )
      return { provider: 'cloudflare', confidence: 'suspected' };
    if (
      headers.has('eo-log-uuid') &&
      /[?&]__tst_status_code__=|\/(?:captcha|challenge)(?:[/?#]|$)/iu.test(location)
    )
      return { provider: 'edgeone', confidence: 'suspected' };
  }
  return undefined;
}

// A CDN header or a CAPTCHA embedded in a regular page is insufficient.
// Keep all heuristics below the confidence of explicit action headers.
function pageChallenge(html: string, response: Response): Challenge['provider'] | undefined {
  const title = /<title\b[^>]*>([^<]{1,160})<\/title>/u.exec(html)?.[1]?.trim() ?? '';
  const gate =
    /^(?:just a moment|attention required|checking your browser|verify (?:that )?you are human|security (?:check|verification)|human verification|安全验证|人机验证|访问验证|请完成安全验证|正在验证)/u.test(
      title,
    );
  const script = /<script\b/u.test(html);
  const widget =
    /<(?:form|div|iframe)\b[^>]{0,512}(?:captcha|challenge|verification|turnstile)/u.test(html);
  const reload = /location\.(?:reload|replace|assign)\s*\(|location(?:\.href)?\s*=/u.test(html);
  if (script && title === 'vercel security checkpoint') return 'vercel';
  if (
    script &&
    (gate || html.includes('_cf_chl_opt')) &&
    html.includes('/cdn-cgi/challenge-platform/')
  )
    return 'cloudflare';
  if (
    script &&
    /\.awswaf\.com\//u.test(html) &&
    (gate || (html.includes('awswafintegration') && reload))
  )
    return 'aws';
  if (script && /acw_sc__v[23]\b/u.test(html) && (reload || gate || widget)) return 'aliyun';
  const edgeOne =
    response.headers.has('eo-log-uuid') ||
    /edgeone/iu.test(response.headers.get('server') ?? '') ||
    /edgeone/u.test(html);
  const jsRedirect =
    response.status === 302 && script && reload && html.includes('document.cookie');
  if (edgeOne && (jsRedirect || (gate && (widget || (script && reload))))) return 'edgeone';
  if (
    (gate && (widget || (script && (reload || /captcha|challenge|turnstile/u.test(html))))) ||
    (jsRedirect && /captcha|challenge|__tst_status_code__/u.test(html))
  )
    return 'generic';
  return undefined;
}

// Never run scripts, follow links, forward cookies or return sampled bytes.
export async function sampleChallenge(response: Response, remaining: number, signal?: AbortSignal) {
  const mime = response.headers.get('content-type')?.split(';')[0]?.trim().toLowerCase();
  if (
    !response.body ||
    remaining <= 0 ||
    (mime && mime !== 'text/html' && mime !== 'application/xhtml+xml')
  )
    return undefined;
  const deadline = new Deadline();
  const bytes = new Uint8Array(16 * 1024);
  let length = 0;
  try {
    await deadline.run(Math.min(1000, remaining), signal, async () => {
      const reader = deadline.getReader(response);
      if (!reader) return;
      try {
        while (length < bytes.length && !deadline.aborted) {
          const { done, value } = await reader.read();
          if (done) break;
          const chunk = chunkBytes(value).subarray(0, bytes.length - length);
          if (!chunk.length) break;
          bytes.set(chunk, length);
          length += chunk.length;
        }
      } finally {
        void reader.cancel().catch(() => {});
        reader.releaseLock();
      }
    });
  } catch {
    // A slow or broken body does not invalidate the observed response headers.
  }
  const provider = pageChallenge(
    new TextDecoder().decode(bytes.subarray(0, length)).toLowerCase(),
    response,
  );
  return provider ? { provider, confidence: 'suspected' as const } : undefined;
}
