export interface WebServerConfig {
  apiBaseUrl: string;
  apiWebToken: string;
  githubToken?: string;
}

export type WebServerEnvironment = Readonly<Record<string, string | undefined>>;
export class WebEnvironmentError extends Error {}

const minimumTokenLength = 32;
const bearerToken = /^[A-Za-z0-9\-._~+/]+={0,}$/;

function upstream(environment: WebServerEnvironment, issues: string[], auth: boolean) {
  const originName = auth ? 'AUTH_API_BASE_URL' : 'WEB_API_BASE_URL';
  const tokenName = auth ? 'API_AUTH_WEB_TOKEN' : 'API_WEB_TOKEN';
  const rawUrl = environment[originName]?.trim();
  const url = rawUrl ? URL.parse(rawUrl) : null;
  if (!rawUrl) {
    issues.push(originName + ' is required');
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
      originName + ' must be an HTTP(S) origin without credentials, path, query, or fragment',
    );
  }
  const token = environment[tokenName];
  if (!token) {
    issues.push(tokenName + ' is required');
  } else if (token.length < minimumTokenLength || !bearerToken.test(token)) {
    issues.push(
      tokenName + ' must contain at least ' + minimumTokenLength + ' valid Bearer token characters',
    );
  }
  return { apiBaseUrl: url?.origin ?? '', apiWebToken: token ?? '' };
}

export function loadWebServerConfig(
  environment: WebServerEnvironment = process.env,
): WebServerConfig {
  return loadRuntimeConfig(environment).web;
}

export function loadRuntimeConfig(environment: WebServerEnvironment = process.env) {
  const issues: string[] = [];
  const web = upstream(environment, issues, false);
  const auth = upstream(environment, issues, true);
  if (web.apiWebToken && web.apiWebToken === auth.apiWebToken)
    issues.push('API_WEB_TOKEN and API_AUTH_WEB_TOKEN must be distinct');
  const githubToken = environment.GITHUB_TOKEN?.trim() || undefined;
  if (githubToken && /\s/u.test(githubToken))
    issues.push('GITHUB_TOKEN must not contain whitespace');
  if (issues.length > 0)
    throw new WebEnvironmentError(`Invalid Web environment:\n${issues.join('\n')}`);
  return { web: { ...web, githubToken }, auth, host: environment.HOST || '127.0.0.1' };
}

// The standalone adapter provides the static + SSR handler. We own both sockets.
export function disableAdapterListener() {
  process.env.ASTRO_NODE_AUTOSTART = 'disabled';
}
