import { JSDOM, VirtualConsole } from 'jsdom';
import { vi } from 'vitest';

export type FetchMock = ReturnType<typeof vi.fn>;

export interface LoadOptions {
  config?: Record<string, unknown>;
  url?: string;
  readyState?: DocumentReadyState;
  fetchMock?: FetchMock;
  setup?: (window: Window & typeof globalThis) => void;
}

export function jsonResponse(
  body: unknown,
  init: { ok?: boolean; status?: number; headers?: Record<string, string> } = {},
): Response {
  const status = init.status ?? (init.ok === false ? 400 : 200);
  const ok = init.ok ?? (status >= 200 && status < 300);
  return {
    ok,
    status,
    json: async () => body,
    headers: {
      get: (name: string) => init.headers?.[name] ?? null,
    },
  } as unknown as Response;
}

let cleanupFns: Array<() => void> = [];

export function cleanupTracker(): void {
  while (cleanupFns.length) cleanupFns.pop()?.();
  vi.useRealTimers();
  vi.resetModules();
}

export async function loadTracker(options: LoadOptions = {}) {
  vi.useFakeTimers();
  vi.resetModules();

  const virtualConsole = new VirtualConsole();
  const navigationErrors: string[] = [];
  virtualConsole.on('jsdomError', error => {
    if (/navigation/i.test(error.message)) navigationErrors.push(error.message);
  });

  const dom = new JSDOM('<!doctype html><html><head><title>Test page</title></head><body></body></html>', {
    url: options.url ?? 'https://example.test/start',
    pretendToBeVisual: true,
    virtualConsole,
  });
  const window = dom.window as unknown as Window & typeof globalThis;
  const document = dom.window.document;

  Object.defineProperty(document, 'readyState', {
    configurable: true,
    value: options.readyState ?? 'interactive',
  });

  window.umamiConfig = options.config ?? {
    websiteId: 'site-1',
    hostUrl: 'https://api.example.test',
  };
  options.setup?.(window);

  const fetchMock =
    options.fetchMock ??
    vi.fn(async () => jsonResponse({ cache: 'cache-1' }));

  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window');
  const originalFetch = Object.getOwnPropertyDescriptor(globalThis, 'fetch');

  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    writable: true,
    value: window,
  });
  Object.defineProperty(globalThis, 'fetch', {
    configurable: true,
    writable: true,
    value: fetchMock,
  });

  cleanupFns.push(() => {
    dom.window.close();
    if (originalWindow) {
      Object.defineProperty(globalThis, 'window', originalWindow);
    } else {
      delete (globalThis as unknown as Record<string, unknown>).window;
    }
    if (originalFetch) {
      Object.defineProperty(globalThis, 'fetch', originalFetch);
    } else {
      delete (globalThis as unknown as Record<string, unknown>).fetch;
    }
  });

  await import('../src/index');

  return { dom, window, document, fetchMock, navigationErrors };
}

export async function importTrackerAgain(): Promise<void> {
  vi.resetModules();
  await import('../src/index');
}

export async function flushTracker(): Promise<void> {
  await vi.advanceTimersByTimeAsync(0);
  for (let i = 0; i < 10; i++) await Promise.resolve();
}

export function requestBody(fetchMock: FetchMock, call = 0): Record<string, any> {
  const init = fetchMock.mock.calls[call]?.[1] as RequestInit | undefined;
  return JSON.parse(String(init?.body ?? '{}'));
}
