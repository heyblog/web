import type { APIRoute } from 'astro';

import { sso } from '@/application/auth/sso.server';

export const prerender = false;
export const GET: APIRoute = ({ request }) => sso(request);
