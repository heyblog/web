import type { Deadline } from './deadline.ts';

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
      length += value.length;
      if (length > maxBytes) throw new Error('Response exceeds size limit');
      raw += decoder.decode(value, { stream: true });
    }
    raw += decoder.decode();
  } finally {
    reader.releaseLock();
  }
  return JSON.parse(raw);
}
