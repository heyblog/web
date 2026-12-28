import { createApp } from './app.ts';
import { edgeAuth } from './auth.ts';
import { edgeOneApiFetch, edgeOneFetch } from './edgeone-fetch.ts';

const authFor = edgeAuth(edgeOneApiFetch);
type EventContext = {
  readonly request: Request;
  readonly env?: { readonly EDGE_JWKS_URL?: unknown };
};

export function onRequest({ request, env }: EventContext) {
  return createApp({
    platform: 'EO',
    auth: authFor(env?.EDGE_JWKS_URL),
    // Caller geography does not identify the serving node.
    node: {},
    fetch: edgeOneFetch(request.url, fetch),
  }).fetch(request);
}
