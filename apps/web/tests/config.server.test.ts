import assert from 'node:assert/strict';
import test from 'node:test';

import { loadWebServerConfig } from '../src/config.server.ts';

const validToken = 'test-web-service-token-0123456789abcdef';

test('loads and normalizes the Web API configuration', () => {
  assert.deepEqual(
    loadWebServerConfig({
      AUTH_API_BASE_URL: 'http://auth.internal:10006',
      API_AUTH_WEB_TOKEN: 'auth-test-service-token-0123456789abcdef',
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
        AUTH_API_BASE_URL: 'http://auth.internal:10006',
        API_AUTH_WEB_TOKEN: 'auth-test-service-token-0123456789abcdef',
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
      AUTH_API_BASE_URL: 'http://auth.internal:10006',
      API_AUTH_WEB_TOKEN: 'auth-test-service-token-0123456789abcdef',
      WEB_API_BASE_URL: 'https://api.example.test',
      API_WEB_TOKEN: validToken,
      GITHUB_TOKEN: ` ${githubToken} `,
    }).githubToken,
    githubToken,
  );
  assert.equal(
    loadWebServerConfig({
      AUTH_API_BASE_URL: 'http://auth.internal:10006',
      API_AUTH_WEB_TOKEN: 'auth-test-service-token-0123456789abcdef',
      WEB_API_BASE_URL: 'https://api.example.test',
      API_WEB_TOKEN: validToken,
      GITHUB_TOKEN: '',
    }).githubToken,
    undefined,
  );
  assert.throws(
    () =>
      loadWebServerConfig({
        AUTH_API_BASE_URL: 'http://auth.internal:10006',
        API_AUTH_WEB_TOKEN: 'auth-test-service-token-0123456789abcdef',
        WEB_API_BASE_URL: 'https://api.example.test',
        API_WEB_TOKEN: validToken,
        GITHUB_TOKEN: 'token with spaces',
      }),
    /GITHUB_TOKEN/,
  );
});

test('requires separate Auth and Web credentials before listening', () => {
  const web = { WEB_API_BASE_URL: 'https://web.test', API_WEB_TOKEN: validToken };
  assert.throws(
    () => loadWebServerConfig(web),
    /AUTH_API_BASE_URL is required[\s\S]+API_AUTH_WEB_TOKEN is required/u,
  );
  assert.throws(
    () =>
      loadWebServerConfig({
        ...web,
        AUTH_API_BASE_URL: 'https://auth.test',
        API_AUTH_WEB_TOKEN: validToken,
      }),
    /must be distinct/u,
  );
});
