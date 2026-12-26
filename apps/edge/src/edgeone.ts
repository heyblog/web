import { createApp } from './app.ts';
import { edgeOneFetch } from './edgeone-fetch.ts';
import { parseTrustedPublicKeys } from './jwt.ts';

// EdgeOne exposes encrypted function variables on the runtime's env object.
declare const env: { readonly EDGE_TRUSTED_PUBLIC_KEYS?: unknown } | undefined;
type EdgeEvent = {
  readonly request: Request;
  respondWith(response: Promise<Response> | Response): void;
};
declare function addEventListener(type: 'fetch', handler: (event: EdgeEvent) => void): void;
addEventListener('fetch', (event) => {
  const request = event.request;
  const keys = typeof env === 'undefined' ? undefined : env?.EDGE_TRUSTED_PUBLIC_KEYS;
  event.respondWith(
    createApp({
      platform: 'EO',
      trustedPublicKeys: parseTrustedPublicKeys(keys),
      // Request.eo.geo describes the caller, not the serving node. No documented
      // serving-node identifier is currently available in this runtime contract.
      node: {},
      fetch: edgeOneFetch(request.url, fetch),
    }).fetch(request),
  );
});
