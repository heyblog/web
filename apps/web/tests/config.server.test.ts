import assert from 'node:assert/strict';
import test from 'node:test';

import { loadWebServerConfig } from '../src/config.server.ts';

const validToken = 'test-web-service-token-0123456789abcdef';

test('loads and normalizes the Web API configuration', () => {
  assert.deepEqual(
    loadWebServerConfig({
      WEB_API_BASE_URL: 'https://api.example.test/',
      API_WEB_TOKEN: validToken,
    }),
    {
      apiBaseUrl: 'https://api.example.test',
      apiWebToken: validToken,
      githubToken: undefined,
    },
  );
});

test('reports all invalid environment variables in order without leaking their values', () => {
  assert.throws(
    () =>
      loadWebServerConfig({
        WEB_API_BASE_URL: 'https://user:private-url@api.example.test/path',
        API_WEB_TOKEN: 'private-short-token',
        GITHUB_TOKEN: 'private github token',
      }),
    (error: Error) => {
      assert.deepEqual(
        error.message.match(/\b(?:WEB_API_BASE_URL|API_WEB_TOKEN|GITHUB_TOKEN)\b/gu),
        ['WEB_API_BASE_URL', 'API_WEB_TOKEN', 'GITHUB_TOKEN'],
      );
      assert.doesNotMatch(error.message, /private/u);
      return true;
    },
  );
  assert.throws(
    () => loadWebServerConfig({}),
    /WEB_API_BASE_URL is required[\s\S]+API_WEB_TOKEN is required/u,
  );
});

test('loads the optional GitHub token', () => {
  const githubToken = 'github_pat_example_token';

  assert.equal(
    loadWebServerConfig({
      WEB_API_BASE_URL: 'https://api.example.test',
      API_WEB_TOKEN: validToken,
      GITHUB_TOKEN: ` ${githubToken} `,
    }).githubToken,
    githubToken,
  );
  assert.equal(
    loadWebServerConfig({
      WEB_API_BASE_URL: 'https://api.example.test',
      API_WEB_TOKEN: validToken,
      GITHUB_TOKEN: '',
    }).githubToken,
    undefined,
  );
  assert.throws(
    () =>
      loadWebServerConfig({
        WEB_API_BASE_URL: 'https://api.example.test',
        API_WEB_TOKEN: validToken,
        GITHUB_TOKEN: 'token with spaces',
      }),
    /GITHUB_TOKEN/,
  );
});
