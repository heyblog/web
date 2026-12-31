import { headerChallenge, sampleChallenge } from './challenge.ts';
import { Deadline, nativeTimeout } from './deadline.ts';
import { type Adapter, type EdgeRequest, type EdgeResult, failure } from './protocol.ts';
import { chunkBytes } from './response.ts';
import { safeTarget, targetHeaders } from './target.ts';

const binaryChunkSize = 0x8000;

export async function execute(
  request: EdgeRequest,
  adapter: Adapter,
  signal?: AbortSignal,
): Promise<EdgeResult> {
  const headers = targetHeaders(request.headers, request.headerEncoding);
  if (request.platform !== adapter.platform || !safeTarget(request) || !headers)
    return failure('unsafe_target', adapter.node);
  const deadline = new Deadline();
  const expires = Date.now() + request.timeoutMs;
  let observed: EdgeResult | undefined;
  try {
    return await deadline.run<EdgeResult>(request.timeoutMs, signal, async () => {
      const response = await adapter.fetch(request, {
        method: request.method,
        headers,
        redirect: 'manual',
        signal: deadline.signal,
      });
      if (response === null) return failure('unsafe_target', adapter.node);
      const outgoing: Record<string, string> = {};
      for (const key of ['location', 'content-type', 'etag', 'last-modified', 'retry-after']) {
        const value = response.headers.get(key);
        if (value && value.length <= 8192) outgoing[key] = value;
      }
      // Forward only the documented challenge marker, never arbitrary security headers.
      if (response.headers.get('cf-mitigated') === 'challenge')
        outgoing['cf-mitigated'] = 'challenge';
      if (request.statusOnly) {
        observed = { status: response.status, headers: outgoing, node: adapter.node, body: '' };
        try {
          const mitigation =
            headerChallenge(response) ??
            (request.method === 'GET' &&
              (await sampleChallenge(response, expires - Date.now(), deadline.signal ?? signal)));
          if (mitigation) {
            delete outgoing['location'];
            return { ...observed, mitigation };
          }
          return observed;
        } finally {
          if (!response.body?.locked) void response.body?.cancel().catch(() => {});
        }
      }
      const reader = deadline.getReader(response);
      const chunks: Uint8Array[] = [];
      let length = 0;
      if (reader) {
        try {
          while (!(
            request.maxRedirects !== undefined &&
            [301, 302, 303, 307, 308].includes(response.status)
          )) {
            const chunk = await reader.read();
            if (chunk.done) break;
            const data = chunkBytes(chunk.value);
            length += data.byteLength;
            if (length > request.maxBytes) return failure('response_limit', adapter.node);
            chunks.push(data);
          }
        } finally {
          try {
            await reader.cancel();
          } finally {
            reader.releaseLock();
          }
        }
      }
      const binary: string[] = [];
      for (const chunk of chunks) {
        // Keep spread arguments bounded even if Fetch returns the whole body at once.
        for (let start = 0; start < chunk.length; start += binaryChunkSize) {
          binary.push(String.fromCharCode(...chunk.subarray(start, start + binaryChunkSize)));
        }
      }
      return {
        status: response.status,
        headers: outgoing,
        body: btoa(binary.join('')),
        node: adapter.node,
      };
    });
  } catch (error) {
    if (observed) return observed;
    if (signal?.aborted) return failure('platform', adapter.node);
    if (deadline.aborted || nativeTimeout(error)) return failure('target_timeout', adapter.node);
    if (error instanceof Error) return failure('target_network', adapter.node);
    throw error;
  }
}
