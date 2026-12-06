export interface WebServerConfig {
  apiBaseUrl: string;
  apiWebToken: string;
  githubToken?: string;
}

export type WebServerEnvironment = Readonly<Record<string, string | undefined>>;

export class WebEnvironmentError extends Error {}

const minimumTokenLength = 32;
const bearerToken = /^[A-Za-z0-9\-._~+/]+={0,}$/;

export function loadWebServerConfig(
  environment: WebServerEnvironment = process.env,
): WebServerConfig {
  const issues: string[] = [];
  const rawUrl = environment.WEB_API_BASE_URL?.trim();
  const url = rawUrl ? URL.parse(rawUrl) : null;
  if (!rawUrl) {
    issues.push('WEB_API_BASE_URL is required');
  } else if (
    !url ||
    (url.protocol !== 'http:' && url.protocol !== 'https:') ||
    !url.host ||
    url.username ||
    url.password ||
    url.pathname !== '/' ||
    url.search ||
    url.hash
  ) {
    issues.push(
      'WEB_API_BASE_URL must be an HTTP(S) origin without credentials, path, query, or fragment',
    );
  }

  const apiWebToken = environment.API_WEB_TOKEN;
  if (!apiWebToken) {
    issues.push('API_WEB_TOKEN is required');
  } else if (apiWebToken.length < minimumTokenLength || !bearerToken.test(apiWebToken)) {
    issues.push(
      `API_WEB_TOKEN must contain at least ${minimumTokenLength} valid Bearer token characters`,
    );
  }

  const githubToken = environment.GITHUB_TOKEN?.trim() || undefined;
  if (githubToken && /\s/u.test(githubToken)) {
    issues.push('GITHUB_TOKEN must not contain whitespace');
  }

  if (!url || !apiWebToken || issues.length > 0) {
    throw new WebEnvironmentError(`Invalid Web environment:\n${issues.join('\n')}`);
  }
  return { apiBaseUrl: url.origin, apiWebToken, githubToken };
}
