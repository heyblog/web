export const webPort = 10101;
export const authPort = 10001;
export const origins = {
  local: { auth: 'http://127.0.0.1:10001', web: 'http://127.0.0.1:10101' },
  public: { auth: 'https://auth.heyblog.net', web: 'https://www.heyblog.net' },
};

export function endpoints(url: URL) {
  const pair = url.hostname === '127.0.0.1' ? origins.local : origins.public;
  return { ...pair, isAuth: url.origin === pair.auth };
}
