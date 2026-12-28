import type { APIRoute } from 'astro';

import { createApiEndpoint } from '@/api/transport/endpoint.server.ts';

export const prerender = false;

export const GET: APIRoute = (context) => {
  const shortId = context.params.shortId ?? '';
  if (!/^[A-Za-z0-9]{9}$/.test(shortId))
    return new Response(null, { status: 400, headers: { 'Cache-Control': 'no-store' } });
  return createApiEndpoint({
    audience: 'web-only',
    method: 'GET',
    upstreamPath: `/api/web/public/sites/id/${shortId}/checks`,
    responseHeaders: ['content-type'],
  }).GET(context);
};
