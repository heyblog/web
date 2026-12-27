// Local demonstration for a single process behind a trusted TLS proxy.
import { createServer } from 'node:http';

import { createProofVerifier } from '../src/proof.ts';

import { intercept, memory } from './site.ts';

const endpoint = process.argv[2] ?? 'https://api.example.test/.well-known/heyblog-proof-jwks.json';
const host = process.argv[3] ?? 'example.test';
const origin = 'https://' + host;
const handle = intercept(
  createProofVerifier(endpoint, memory(4096)),
  { origin, platform: 'CF', purpose: 'monitor' },
  async () => new Response('ordinary'),
  async () => new Response('monitor'),
);
createServer((req, res) => {
  const { method, url, headers } = req;
  if (
    headers.host !== host ||
    (method !== 'GET' && method !== 'HEAD') ||
    !url ||
    url.split('?')[0] !== '/'
  ) {
    res.end('ordinary');
    return;
  }
  const token = headers['x-heyblog-proof'];
  const request = new Request(origin + url, {
    method,
    headers: { 'X-HeyBlog-Proof': typeof token === 'string' ? token : '' },
  });
  handle(request)
    .then((response) => response.text())
    .then((body) => {
      res.end(body);
    })
    .catch(() => {
      res.end('ordinary');
    });
}).listen(8081, '127.0.0.1');
