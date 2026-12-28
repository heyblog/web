// Some edge runtimes ignore Fetch signals. Bound the whole operation, including
// streaming, and cancel the reader even when native cancellation is unavailable.
export class Deadline {
  private readonly controller =
    typeof AbortController === 'undefined' ? undefined : new AbortController();
  private reject?: (error: Error) => void;
  private reader: ReadableStreamDefaultReader<Uint8Array> | undefined;
  aborted = false;

  get signal() {
    return this.controller?.signal ?? null;
  }

  abort = () => {
    if (this.aborted) return;
    this.aborted = true;
    this.reject?.(new Error('Request cancelled'));
    this.controller?.abort();
    void this.reader?.cancel().catch(() => {});
  };

  async run<T>(
    timeoutMs: number,
    signal: AbortSignal | undefined,
    task: () => Promise<T>,
  ): Promise<T> {
    if (signal?.aborted) this.abort();
    if (this.aborted) throw new Error('Request cancelled');
    const cancelled = new Promise<never>((_, reject) => {
      this.reject = reject;
    });
    const timer = setTimeout(this.abort, timeoutMs);
    signal?.addEventListener('abort', this.abort, { once: true });
    try {
      return await Promise.race([task(), cancelled]);
    } finally {
      clearTimeout(timer);
      signal?.removeEventListener('abort', this.abort);
    }
  }

  getReader(response: Response) {
    if (this.aborted) {
      void response.body?.cancel().catch(() => {});
      throw new Error('Request cancelled');
    }
    this.reader = response.body?.getReader();
    return this.reader;
  }
}

export function nativeTimeout(error: unknown): boolean {
  const pattern = /\bnet_exception_(?:connect_)?timeout\b/u;
  if (typeof error === 'string') return pattern.test(error);
  return (
    error instanceof Error &&
    (error.name === 'TimeoutError' || pattern.test(error.name) || pattern.test(error.message))
  );
}
