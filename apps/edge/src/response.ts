import type { Deadline } from './deadline.ts';

// Some Edge runtimes expose ArrayBuffers or views instead of Uint8Array chunks.
export function chunkBytes(chunk: unknown): Uint8Array {
  if (chunk instanceof ArrayBuffer) return new Uint8Array(chunk);
  if (ArrayBuffer.isView(chunk))
    return new Uint8Array(chunk.buffer, chunk.byteOffset, chunk.byteLength);
  throw new TypeError('Expected a binary response chunk');
}

export async function readJSON(
  response: Response,
  maxBytes: number,
  deadline: Deadline,
): Promise<unknown> {
  const reader = deadline.getReader(response);
  if (!reader) throw new Error('Missing JSON body');
  const decoder = new TextDecoder('utf-8', { fatal: true });
  let raw = '';
  let length = 0;
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      const bytes = chunkBytes(value);
      length += bytes.byteLength;
      if (length > maxBytes) throw new Error('Response exceeds size limit');
      raw += decoder.decode(bytes, { stream: true });
    }
    raw += decoder.decode();
  } finally {
    reader.releaseLock();
  }
  return JSON.parse(raw);
}
