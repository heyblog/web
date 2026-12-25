import type { APIRoute } from 'astro';

import { isOAuthProvider } from '@/api/auth/oauth.types.ts';
import { submitAuthForm } from '@/application/auth/auth-form.server.ts';
import { startOAuth } from '@/application/auth/oauth.server.ts';

export const prerender = false;

export const POST: APIRoute = ({ params, request }) => submitAuthForm(request, params.path ?? '');

export const GET: APIRoute = async ({ params, request }) => {
  const [provider, action, extra] = (params.path ?? '').split('/');
  if (!isOAuthProvider(provider) || action !== 'start' || extra !== undefined)
    return new Response('Not Found', { status: 404 });
  return startOAuth(request, provider);
};
