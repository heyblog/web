import { Deadline, nativeTimeout } from './deadline.ts';
import type { Platform } from './protocol.ts';
import { chunkBytes } from './response.ts';
import { publicIP } from './target.ts';

const resolvers = {
  CF: 'https://cloudflare-dns.com/dns-query',
  EO: 'https://doh.pub/dns-query',
};
const mime = 'application/dns-message';
const timeout = 3000;
export const dnsStages = ['request', 'http', 'read', 'format', 'answer'] as const;
type DNSStage = (typeof dnsStages)[number];
type Resolution =
  | { ip: string }
  | { error: 'dns_timeout' | 'dns_not_found' | 'dns_nonpublic' | 'resolver'; dnsStage?: DNSStage };

// RFC 8484 uses a separate HTTP exchange per question and a zero DNS message ID.
function question(host: string, type: number) {
  const bytes = [0, 0, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0];
  for (const label of host.split('.')) {
    bytes.push(label.length);
    for (const char of label) bytes.push(char.charCodeAt(0));
  }
  return Uint8Array.from([...bytes, 0, 0, type, 0, 1]);
}

function invalid(): never {
  throw new Error('Invalid DNS response');
}

// Resolve compressed suffixes only from names already parsed. This also bounds
// pointer work and rules out cycles and offsets into unrelated packet fields.
function answers(message: DataView, host: string, queryType: number) {
  const flags = message.getUint16(2);
  const code = flags & 15;
  if (
    message.getUint16(0) !== 0 ||
    (flags & 0xfa00) !== 0x8000 ||
    (code !== 0 && code !== 3) ||
    message.getUint16(4) !== 1
  )
    invalid();
  const suffixes = new Map<number, string>();
  let offset = 12;
  function name(answer = true): string {
    const labels: { start: number; label: string }[] = [];
    let suffix = '';
    for (;;) {
      const start = offset;
      const length = message.getUint8(offset++);
      if (length === 0) break;
      if (length >= 192) {
        const pointer = (length & 63) * 256 + message.getUint8(offset++);
        if (!answer && pointer >= 12 && pointer < start) break;
        suffix = suffixes.get(pointer) ?? invalid();
        suffixes.set(start, suffix);
        break;
      }
      if (length > 63 || labels.length >= 127) invalid();
      let label = '';
      for (let i = 0; i < length; i++) label += String.fromCharCode(message.getUint8(offset++));
      if (!/^[a-z0-9_-]+$/iu.test(label)) invalid();
      labels.push({ start, label: label.toLowerCase() });
    }
    for (const { start, label } of labels.reverse()) {
      suffix = suffix ? label + '.' + suffix : label;
      if (suffix.length > 253) invalid();
      suffixes.set(start, suffix);
    }
    return suffix;
  }

  if (
    name() !== host ||
    message.getUint16(offset) !== queryType ||
    message.getUint16(offset + 2) !== 1
  )
    invalid();
  offset += 4;
  const count = message.getUint16(6);
  const total = count + message.getUint16(8) + message.getUint16(10);
  const hosts = new Set([host]);
  const ips: string[] = [];
  for (let i = 0; i < total; i++) {
    const owner = name(i < count);
    const type = message.getUint16(offset);
    const rrClass = message.getUint16(offset + 2);
    const length = message.getUint16(offset + 8);
    offset += 10;
    const end = offset + length;
    if (end > message.byteLength) invalid();
    if (i < count) {
      if (!hosts.has(owner) || rrClass !== 1) invalid();
      if (type === 5) {
        const alias = name();
        if (hosts.has(alias) || offset !== end) invalid();
        hosts.add(alias);
      } else if (type === queryType && code === 0) {
        if (type === 1 && length === 4) {
          ips.push(Array.from({ length: 4 }, (_, n) => message.getUint8(offset + n)).join('.'));
        } else if (type === 28 && length === 16) {
          ips.push(
            Array.from({ length: 8 }, (_, n) =>
              message.getUint16(offset + 2 * n).toString(16),
            ).join(':'),
          );
        } else invalid();
      } else invalid();
    }
    offset = end;
  }
  if (offset !== message.byteLength) invalid();
  return { ips, code };
}

async function lookup(
  host: string,
  type: number,
  platform: Platform,
  signal: AbortSignal | undefined,
  send: typeof fetch,
) {
  const deadline = new Deadline();
  let stage: DNSStage = 'request';
  try {
    return await deadline.run(timeout, signal, async () => {
      const init = {
        method: 'POST',
        headers: { Accept: mime, 'Content-Type': mime },
        body: question(host, type),
        redirect: 'manual',
        credentials: 'omit',
        cache: 'no-store',
        signal: deadline.signal,
        ...(platform === 'EO' && {
          eo: {
            timeoutSetting: {
              connectTimeout: timeout,
              readTimeout: timeout,
              writeTimeout: timeout,
            },
          },
        }),
      } satisfies RequestInit;
      const response = await send(resolvers[platform], init);
      if (response.status !== 200) {
        void response.body?.cancel().catch(() => {});
        if (response.status === 504) return { error: 'dns_timeout' } as const;
        return { error: 'resolver', dnsStage: 'http' } as const;
      }
      stage = 'read';
      const reader = deadline.getReader(response);
      if (!reader) invalid();
      try {
        if (response.headers.get('Content-Type')?.split(';')[0]?.trim().toLowerCase() !== mime)
          return { error: 'resolver', dnsStage: 'format' } as const;
        const bytes = new Uint8Array(65535);
        let length = 0;
        for (;;) {
          const { done, value } = await reader.read();
          if (done) break;
          const chunk = chunkBytes(value);
          if (chunk.byteLength > bytes.length - length)
            return { error: 'resolver', dnsStage: 'format' } as const;
          bytes.set(chunk, length);
          length += chunk.byteLength;
        }
        stage = 'format';
        return answers(new DataView(bytes.buffer, 0, length), host, type);
      } finally {
        void reader.cancel().catch(() => {});
        reader.releaseLock();
      }
    });
  } catch (error) {
    if (deadline.aborted || nativeTimeout(error)) return { error: 'dns_timeout' } as const;
    return { error: 'resolver', dnsStage: stage } as const;
  }
}

export async function resolveTarget(
  host: string,
  platform: Platform,
  signal: AbortSignal | undefined,
  send: typeof fetch = fetch,
): Promise<Resolution> {
  if (signal?.aborted) return { error: 'dns_timeout' };
  host = host.toLowerCase().replace(/\.$/u, '');
  const unsafe = { error: 'dns_nonpublic' } as const;
  if (host.includes(':') || /^[\d.]+$/u.test(host)) {
    try {
      const authority = host.includes(':') && !host.startsWith('[') ? '[' + host + ']' : host;
      const ip = new URL('https://' + authority).hostname;
      if (ip !== authority || !publicIP(ip)) return unsafe;
      return { ip: ip.replace(/^\[|\]$/gu, '') };
    } catch {
      return unsafe;
    }
  }
  if (
    host.length > 253 ||
    !host.includes('.') ||
    host === 'home.arpa' ||
    /\.(?:local|localhost|localdomain|internal|home\.arpa)$/u.test(host) ||
    host.split('.').some((label) => !/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/u.test(label))
  )
    return unsafe;
  try {
    if (new URL('https://' + host).hostname !== host) return unsafe;
  } catch {
    return unsafe;
  }
  const [a, aaaa] = await Promise.all([
    lookup(host, 1, platform, signal, send),
    lookup(host, 28, platform, signal, send),
  ]);
  if ('error' in a) return a;
  if ('error' in aaaa) return aaaa;
  const ips = [...a.ips, ...aaaa.ips];
  if (!ips.every(publicIP)) return unsafe;
  if (a.code !== aaaa.code) return { error: 'resolver', dnsStage: 'answer' };
  return ips[0] ? { ip: ips[0] } : { error: 'dns_not_found' };
}
