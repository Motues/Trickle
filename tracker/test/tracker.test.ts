import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  cleanupTracker,
  flushTracker,
  importTrackerAgain,
  jsonResponse,
  loadTracker,
  requestBody,
} from './helpers';

const baseConfig = {
  websiteId: 'site-1',
  hostUrl: 'https://api.example.test',
};

afterEach(() => cleanupTracker());

describe('initialization', () => {
  it('sends the initial pageview immediately at interactive readyState', async () => {
    const { fetchMock } = await loadTracker({ readyState: 'interactive' });

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const body = requestBody(fetchMock);
    expect(body.type).toBe('event');
    expect(body.payload.url).toBe('https://example.test/start');
    await flushTracker();
  });

  it('waits for DOMContentLoaded while loading and does not wait for load', async () => {
    const { window, fetchMock } = await loadTracker({ readyState: 'loading' });

    expect(fetchMock).not.toHaveBeenCalled();
    window.document.dispatchEvent(new window.Event('DOMContentLoaded'));
    expect(fetchMock).toHaveBeenCalledTimes(1);
    await flushTracker();
  });

  it('initializes only once when the script is included twice', async () => {
    const { fetchMock } = await loadTracker();
    await flushTracker();
    expect(fetchMock).toHaveBeenCalledTimes(1);

    await importTrackerAgain();

    expect(fetchMock).toHaveBeenCalledTimes(1);
  });
});

describe('SPA route tracking', () => {
  it('debounces rapid route changes and keeps the last committed referrer', async () => {
    const { window, fetchMock } = await loadTracker();
    await flushTracker();
    fetchMock.mockClear();

    window.history.pushState({}, '', '/b');
    window.history.pushState({}, '', '/c');
    expect(fetchMock).not.toHaveBeenCalled();

    await vi.advanceTimersByTimeAsync(300);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const body = requestBody(fetchMock);
    expect(body.payload.url).toBe('https://example.test/c');
    expect(body.payload.referrer).toBe('/start');
    await flushTracker();
  });

  it('does not count a debounced round-trip back to the committed page', async () => {
    const { window, fetchMock } = await loadTracker();
    await flushTracker();
    fetchMock.mockClear();

    window.history.pushState({}, '', '/b');
    window.history.pushState({}, '', '/start');
    await vi.advanceTimersByTimeAsync(300);
    expect(fetchMock).not.toHaveBeenCalled();

    window.history.pushState({}, '', '/next');
    await vi.advanceTimersByTimeAsync(300);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(requestBody(fetchMock).payload.referrer).toBe('/start');
    await flushTracker();
  });

  it('flushes a pending pageview when the page is hidden for unload', async () => {
    const { window, fetchMock } = await loadTracker();
    await flushTracker();
    fetchMock.mockClear();

    window.history.pushState({}, '', '/pending');
    window.dispatchEvent(new window.Event('pagehide'));
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(requestBody(fetchMock).payload.url).toBe('https://example.test/pending');

    await vi.advanceTimersByTimeAsync(300);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    await flushTracker();
  });

  it('flushes a pending pageview when the page becomes hidden', async () => {
    const { window, document, fetchMock } = await loadTracker();
    await flushTracker();
    fetchMock.mockClear();

    window.history.pushState({}, '', '/pending');
    Object.defineProperty(document, 'visibilityState', {
      configurable: true,
      value: 'hidden',
    });
    document.dispatchEvent(new window.Event('visibilitychange'));

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(requestBody(fetchMock).payload.url).toBe('https://example.test/pending');
    await vi.advanceTimersByTimeAsync(300);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    await flushTracker();
  });

  it('counts a pageview when restored from the bfcache', async () => {
    const { window, fetchMock } = await loadTracker();
    await flushTracker();
    fetchMock.mockClear();

    const pageshow = new window.Event('pageshow');
    Object.defineProperty(pageshow, 'persisted', { value: true });
    window.dispatchEvent(pageshow);
    expect(fetchMock).not.toHaveBeenCalled();

    await vi.advanceTimersByTimeAsync(300);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(requestBody(fetchMock).payload.url).toBe('https://example.test/start');
    await flushTracker();
  });
});

describe('send', () => {
  it('preserves the cache token after an error response', async () => {
    const responses = [
      jsonResponse({ cache: 'cache-1' }),
      jsonResponse({ error: { code: '400', message: 'bad' } }, { status: 400 }),
      jsonResponse({ cache: 'cache-2' }),
    ];
    const fetchMock = vi.fn(async () => responses.shift()!);
    const { window } = await loadTracker({
      fetchMock,
      config: { ...baseConfig, autoPageview: false, autoTrack: false },
    });
    const umami = (window as any).umami;

    await umami.track('one');
    await umami.track('two');
    await umami.track('three');

    expect(fetchMock).toHaveBeenCalledTimes(3);
    const secondHeaders = (fetchMock.mock.calls[1][1] as RequestInit).headers as Record<string, string>;
    const thirdHeaders = (fetchMock.mock.calls[2][1] as RequestInit).headers as Record<string, string>;
    expect(secondHeaders['x-umami-cache']).toBe('cache-1');
    expect(thirdHeaders['x-umami-cache']).toBe('cache-1');
  });

  it('resolves a send after the request timeout expires', async () => {
    const fetchMock = vi.fn(() => new Promise<Response>(() => {}));
    const { window } = await loadTracker({
      fetchMock,
      config: { ...baseConfig, autoPageview: false, autoTrack: false },
    });

    const pending = (window as any).umami.track('slow');
    await vi.advanceTimersByTimeAsync(10000);
    await expect(pending).resolves.toBeUndefined();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('drops the event when beforeSend throws instead of rejecting', async () => {
    const beforeSend = vi.fn(() => {
      throw new Error('hook failed');
    });
    const { window, fetchMock } = await loadTracker({
      config: { ...baseConfig, autoPageview: false, autoTrack: false, beforeSend },
    });

    await expect((window as any).umami.track('x')).resolves.toBeUndefined();
    expect(beforeSend).toHaveBeenCalledTimes(1);
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('drops the event when an async beforeSend rejects', async () => {
    const beforeSend = vi.fn(async () => {
      throw new Error('hook failed');
    });
    const { window, fetchMock } = await loadTracker({
      config: { ...baseConfig, autoPageview: false, autoTrack: false, beforeSend },
    });

    await expect((window as any).umami.track('x')).resolves.toBeUndefined();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('normalizes custom event data before sending', async () => {
    const { window, fetchMock } = await loadTracker({
      config: { ...baseConfig, autoPageview: false, autoTrack: false },
    });

    await (window as any).umami.track('custom', {
      long: 'x'.repeat(600),
      num: 1.23456,
      tags: ['a', 'b'],
    });

    const data = requestBody(fetchMock).payload.data;
    expect(data.long).toHaveLength(500);
    expect(data.num).toBe(1.2346);
    expect(typeof data.tags).toBe('string');
  });
});

describe('feature switches', () => {
  it('keeps automatic pageviews when auto-track is false', async () => {
    const { window, document, fetchMock } = await loadTracker({
      config: { ...baseConfig, autoTrack: false, autoPageview: true },
    });

    expect(fetchMock).toHaveBeenCalledTimes(1);
    document.body.innerHTML = '<button data-umami-event="clicked">x</button>';
    document
      .querySelector('button')!
      .dispatchEvent(new window.MouseEvent('click', { bubbles: true }));
    await flushTracker();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('still tracks clicks when auto-pageview is false', async () => {
    const { window, document, fetchMock } = await loadTracker({
      config: { ...baseConfig, autoPageview: false, autoTrack: true },
    });

    expect(fetchMock).not.toHaveBeenCalled();
    document.body.innerHTML = '<button data-umami-event="clicked">x</button>';
    document
      .querySelector('button')!
      .dispatchEvent(new window.MouseEvent('click', { bubbles: true }));
    await flushTracker();

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(requestBody(fetchMock).payload.name).toBe('clicked');
  });

  it('starts performance collection independently of auto-track and auto-pageview', async () => {
    const fetchMock = vi.fn(async () => jsonResponse({ cache: 'cache-1' }));
    const { window } = await loadTracker({
      fetchMock,
      config: { ...baseConfig, autoPageview: false, autoTrack: false, performance: true },
      setup: win => {
        Object.defineProperty(win, 'performance', {
          configurable: true,
          value: {
            getEntriesByType: (type: string) =>
              type === 'navigation' ? [{ responseStart: 42, activationStart: 0 }] : [],
          },
        });
      },
    });

    await vi.advanceTimersByTimeAsync(10000);
    await flushTracker();

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const body = requestBody(fetchMock);
    expect(body.type).toBe('performance');
    expect(body.payload.ttfb).toBe(42);
    expect(body.payload).not.toHaveProperty('duration');
  });
});

describe('declarative click navigation', () => {
  function deferredBeforeSend() {
    const pending: Array<() => void> = [];
    const beforeSend = vi.fn((_type: string, payload: Record<string, unknown>) => {
      return new Promise(resolve => {
        pending.push(() => resolve(payload));
      });
    });
    return { beforeSend, pending };
  }

  it('does not delay download links', async () => {
    const { beforeSend, pending } = deferredBeforeSend();
    const { window, document, fetchMock } = await loadTracker({
      config: { ...baseConfig, autoPageview: false, autoTrack: true, beforeSend },
    });

    const link = document.createElement('a');
    link.href = '/file.pdf';
    link.setAttribute('download', '');
    link.setAttribute('data-umami-event', 'download');
    document.body.appendChild(link);
    const click = new window.MouseEvent('click', { bubbles: true, cancelable: true, button: 0 });
    link.dispatchEvent(click);

    expect(click.defaultPrevented).toBe(false);
    expect(pending).toHaveLength(1);
    pending.shift()!();
    await flushTracker();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('does not delay in-page anchors', async () => {
    const { beforeSend, pending } = deferredBeforeSend();
    const { window, document, fetchMock, navigationErrors } = await loadTracker({
      config: { ...baseConfig, autoPageview: false, autoTrack: true, beforeSend },
    });

    const link = document.createElement('a');
    link.href = '#section';
    link.setAttribute('data-umami-event', 'anchor');
    document.body.appendChild(link);
    const click = new window.MouseEvent('click', { bubbles: true, cancelable: true, button: 0 });
    link.dispatchEvent(click);

    expect(click.defaultPrevented).toBe(false);
    expect(pending).toHaveLength(1);
    pending.shift()!();
    await flushTracker();
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(navigationErrors).toHaveLength(0);
  });

  it('waits for an async hook before navigating a normal link', async () => {
    const { beforeSend, pending } = deferredBeforeSend();
    const { window, document, fetchMock } = await loadTracker({
      config: { ...baseConfig, autoPageview: false, autoTrack: true, beforeSend },
    });

    const link = document.createElement('a');
    link.href = '/next';
    link.setAttribute('data-umami-event', 'next');
    document.body.appendChild(link);
    const click = new window.MouseEvent('click', { bubbles: true, cancelable: true, button: 0 });
    link.dispatchEvent(click);

    expect(click.defaultPrevented).toBe(true);
    expect(pending).toHaveLength(1);
    pending.shift()!();
    await flushTracker();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('does not override an application preventDefault', async () => {
    const { beforeSend, pending } = deferredBeforeSend();
    const { window, document, navigationErrors } = await loadTracker({
      config: { ...baseConfig, autoPageview: false, autoTrack: true, beforeSend },
    });

    const link = document.createElement('a');
    link.href = '/next';
    link.setAttribute('data-umami-event', 'next');
    link.addEventListener('click', event => event.preventDefault());
    document.body.appendChild(link);
    const click = new window.MouseEvent('click', { bubbles: true, cancelable: true, button: 0 });
    link.dispatchEvent(click);

    expect(click.defaultPrevented).toBe(true);
    expect(pending).toHaveLength(1);
    pending.shift()!();
    await flushTracker();
    expect(navigationErrors).toHaveLength(0);
  });
});

describe('error collection', () => {
  it('includes hostname in error payloads for domain-mode websites', async () => {
    const fetchMock = vi.fn(async () => jsonResponse({}));
    const { window } = await loadTracker({
      fetchMock,
      config: {
        hostUrl: 'https://api.example.test',
        errors: true,
        autoPageview: false,
        autoTrack: false,
      },
    });

    const errorEvent = new window.Event('error');
    Object.assign(errorEvent, {
      message: 'Boom',
      error: new window.Error('Boom'),
      filename: 'https://example.test/app.js',
      lineno: 1,
      colno: 2,
    });
    window.dispatchEvent(errorEvent);
    await flushTracker();

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const body = requestBody(fetchMock);
    expect(body.type).toBe('error');
    expect(body.payload.hostname).toBe('example.test');
    expect(body.payload.url).toBe('/start');
  });
});
