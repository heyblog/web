import { randomUUID } from 'node:crypto';

import {
  isSameOriginEvidence,
  metricProblem,
  resolveSiteOutbound,
  type SiteMetricsDependencies,
} from '../../api/site-metrics/site-metrics.server.ts';

import { attributedSiteUrl, siteOutboundPath } from './site-outbound.shared.ts';

export function isCountedNavigation(request: Request): boolean {
  if (request.method !== 'GET' || !isSameOriginEvidence(request)) return false;
  if (
    /prefetch|prerender/iu.test(
      `${request.headers.get('Purpose') ?? ''} ${request.headers.get('Sec-Purpose') ?? ''}`,
    )
  )
    return false;
  const mode = request.headers.get('Sec-Fetch-Mode');
  const destination = request.headers.get('Sec-Fetch-Dest');
  return (!mode || mode === 'navigate') && (!destination || destination === 'document');
}

function navigationFailure(request: Request, retryID?: string): Response {
  const title = retryID ? '暂时无法前往博客' : '博客不存在或已下架';
  const html = `<!doctype html><html lang="zh-CN"><head>
    <meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
    <meta name="color-scheme" content="light dark"><title>${title} | HeyBlog</title>
    </head><body><main><h1>${title}</h1>
    ${retryID ? `<p><a href="${siteOutboundPath(retryID)}">重新尝试</a></p>` : ''}
    <p><a href="/site">查看博客列表</a></p>
    <p><a href="/site/go">重新随机</a></p></main></body></html>`;
  return new Response(request.method === 'HEAD' ? null : html, {
    status: retryID ? 503 : 404,
    headers: {
      'Content-Type': 'text/html; charset=utf-8',
      'Cache-Control': 'no-store',
      'Referrer-Policy': 'origin',
      'X-Robots-Tag': 'noindex, nofollow',
      ...(retryID ? { 'Retry-After': '30' } : {}),
    },
  });
}

export async function handleSiteOutbound(
  request: Request,
  shortId: string,
  dependencies: SiteMetricsDependencies = {},
): Promise<Response> {
  if (request.method !== 'GET' && request.method !== 'HEAD') return metricProblem(405);
  if (!/^[0-9A-Za-z]{9}$/u.test(shortId) || new URL(request.url).search)
    return navigationFailure(request);
  const result = await resolveSiteOutbound(
    request,
    shortId,
    isCountedNavigation(request) ? randomUUID() : null,
    dependencies,
  );
  if (result.kind === 'failure')
    return navigationFailure(request, result.status === 404 ? undefined : shortId);
  const target = attributedSiteUrl(result.homepageUrl);
  if (!target) return navigationFailure(request, shortId);
  return new Response(null, {
    status: 302,
    headers: {
      Location: target,
      'Cache-Control': 'no-store',
      'Referrer-Policy': 'origin',
      'X-Robots-Tag': 'noindex, nofollow',
    },
  });
}
