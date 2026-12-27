import type { TrustedPublicKey } from '../src/jwks.ts';

export const endpoint = 'https://edge.example.test/v1/execute';
export const edgeURL = 'https://api.example.test/.well-known/heyblog-edge-jwks.json';
export const proofURL = 'https://api.example.test/.well-known/heyblog-proof-jwks.json';

function encoded(value: unknown): string {
  return btoa(JSON.stringify(value)).replaceAll('+', '-').replaceAll('/', '_').replaceAll('=', '');
}

export async function setup() {
  const pair = await crypto.subtle.generateKey({ name: 'ECDSA', namedCurve: 'P-256' }, true, [
    'sign',
    'verify',
  ]);
  const jwk = (await crypto.subtle.exportKey('jwk', pair.publicKey)) as JsonWebKey;
  const key: TrustedPublicKey = {
    kty: 'EC',
    crv: 'P-256',
    alg: 'ES256',
    use: 'sig',
    kid: crypto.randomUUID(),
    x: jwk.x ?? '',
    y: jwk.y ?? '',
  };
  async function sign(claims: Record<string, unknown>, overrides: Record<string, unknown> = {}) {
    const header = encoded({ typ: 'edge+jwt', alg: 'ES256', kid: key.kid, ...overrides });
    const payload = encoded(claims);
    const signature = new Uint8Array(
      await crypto.subtle.sign(
        { name: 'ECDSA', hash: 'SHA-256' },
        pair.privateKey,
        new TextEncoder().encode(`${header}.${payload}`),
      ),
    );
    return `${header}.${payload}.${btoa(String.fromCharCode(...signature))
      .replaceAll('+', '-')
      .replaceAll('/', '_')
      .replaceAll('=', '')}`;
  }
  function token(claims: Record<string, unknown>, overrides: Record<string, unknown> = {}) {
    const now = Math.floor(Date.now() / 1000);
    return sign(
      {
        aud: endpoint,
        platform: 'CF',
        iat: now,
        exp: now + 30,
        jti: crypto.randomUUID(),
        ...claims,
      },
      overrides,
    );
  }
  return { key, token, sign };
}
