import assert from 'node:assert/strict';
import test from 'node:test';

import { githubApiHeaders, githubResponseDiagnostic } from './sync-web-content.mjs';

test('adds optional read-only GitHub authentication to API requests', () => {
  assert.deepEqual(githubApiHeaders(undefined), {
    Accept: 'application/vnd.github+json',
    'User-Agent': 'heyblog-content-sync',
  });
  assert.deepEqual(githubApiHeaders('  test-token  '), {
    Accept: 'application/vnd.github+json',
    Authorization: 'Bearer test-token',
    'User-Agent': 'heyblog-content-sync',
  });
});

test('reports only safe GitHub request and rate-limit diagnostics', () => {
  const response = new Response(null, {
    headers: {
      authorization: 'Bearer secret-token',
      'retry-after': '60',
      'set-cookie': 'private=value',
      'x-github-request-id': 'TEST:1234',
      'x-ratelimit-limit': '5000',
      'x-ratelimit-remaining': '0',
      'x-ratelimit-reset': '1796877728',
      'x-ratelimit-resource': 'core',
      'x-ratelimit-used': '5000',
    },
    status: 403,
  });
  const diagnostic = githubResponseDiagnostic(response);

  assert.equal(
    diagnostic,
    ' (retry-after=60, x-github-request-id=TEST:1234, x-ratelimit-limit=5000, x-ratelimit-remaining=0, x-ratelimit-reset=1796877728, x-ratelimit-resource=core, x-ratelimit-used=5000)',
  );
  assert.doesNotMatch(diagnostic, /secret-token|private=value/);
});

test('omits diagnostics when GitHub returns no allowlisted headers', () => {
  assert.equal(githubResponseDiagnostic(new Response(null, { status: 403 })), '');
});
