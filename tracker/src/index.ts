import { normalizeEventData } from './data';
import { createErrorCollector, type ErrorCaptureOptions } from './errors';
import { fetchWithTimeout } from './fetch';

export type { ErrorCaptureOptions } from './errors';

/** Public types for the browser tracker. */
export type TrackedProperties = {
  /**
   * Hostname of server
   *
   * @description extracted from `window.location.hostname`
   * @example 'analytics.umami.is'
   */
  hostname?: string;

  /** Distinct ID associated with the current visitor. */
  id?: string;

  /**
   * Value mixed into the server's session salt. Only used when the server sets ENABLE_CLIENT_SALT.
   *
   * @example '2026-10-30' (rotates sessions daily)
   */
  salt?: string;

  /**
   * Browser language
   *
   * @description extracted from `window.navigator.language`
   * @example 'en-US', 'fr-FR'
   */
  language?: string;

  /**
   * Page referrer
   *
   * @description extracted from `document.referrer`
   * @example 'https://analytics.umami.is/docs/getting-started'
   */
  referrer?: string;

  /**
   * Screen dimensions
   *
   * @description extracted from `window.screen.width` and `window.screen.height`
   * @example '1920x1080', '2560x1440'
   */
  screen?: string;

  /** Tag configured on the tracker script. */
  tag?: string;

  /**
   * Page title
   *
   * @description extracted from `document.querySelector('head > title')`
   * @example 'umami'
   */
  title?: string;

  /**
   * Page url
   *
   * @description normalized from `window.location.href`
   * @example 'https://analytics.umami.is/docs/getting-started'
   */
  url?: string;

  /**
   * Website ID (optional in Trickle; omit it to resolve the website from the
   * page hostname on the server)
   *
   * @example 'b59e9c65-ae32-47f1-8400-119fcf4861c4'
   */
  website?: string;
};

export type WithRequired<T, K extends keyof T> = T & { [P in K]-?: T[P] };

export type EventDataValue = boolean | number | string | null | EventData | EventDataValue[];

/**
 *
 * Event Data can work with any JSON data. The tracker applies these limits before sending:
 * - Numbers are rounded to at most 4 decimal places.
 * - Strings are truncated to 500 characters.
 * - Arrays are serialized to a JSON string and truncated to 500 characters.
 * - Objects keep at most 50 properties; nesting is capped at 32 levels.
 * - The serialized data is kept within 8 KB; extra properties are dropped.
 */
export interface EventData {
  [key: string]: EventDataValue | undefined;
}

export type EventProperties = {
  /**
   * NOTE: event names will be truncated past 50 characters
   */
  name: string;
  data?: EventData;
} & TrackedProperties;
export type PageViewProperties = TrackedProperties;
export type CustomEventFunction = (
  props: PageViewProperties,
) => EventProperties | PageViewProperties;

export type UmamiTracker = {
  /** Capture an exception when data-errors is enabled. Never throws. */
  captureException: (error: unknown, options?: ErrorCaptureOptions) => Promise<void>;
  track: {
    /**
     * Track a page view
     *
     * @example ```
     * umami.track();
     * ```
     */
    (): Promise<void>;

    /**
     * Track an event with a given name
     *
     * NOTE: event names will be truncated past 50 characters
     *
     * @example ```
     * umami.track('signup-button');
     * ```
     */
    (eventName: string): Promise<void>;

    /**
     * Tracks an event with dynamic data.
     *
     * NOTE: event names will be truncated past 50 characters
     *
     * When tracking events, the default properties are included in the payload. This is equivalent to running:
     *
     * ```js
     * umami.track(props => ({
     *   ...props,
     *   name: 'signup-button',
     *   data: {
     *     name: 'newsletter',
     *     id: 123
     *   }
     * }));
     * ```
     *
     * @example ```
     * umami.track('signup-button', { name: 'newsletter', id: 123 });
     * ```
     */
    (eventName: string, obj: EventData): Promise<void>;

    /**
     * Tracks a page view with custom properties
     *
     * @example ```
     * umami.track({ website: 'e676c9b4-11e4-4ef1-a4d7-87001773e9f2', url: '/home', title: 'Home page' });
     * ```
     */
    (properties: PageViewProperties): Promise<void>;

    /**
     * Tracks an event with fully customizable dynamic data
     * If you don't specify any `name` and/or `data`, it will be treated as a page view
     *
     * @example ```
     * umami.track((props) => ({ ...props, url: path }));
     * ```
     */
    (eventFunction: CustomEventFunction): Promise<void>;
  };
  identify: {
    /**
     * Identify a visitor with optional associated data.
     *
     * @example ```
     * umami.identify('user-123', { plan: 'pro' });
     * ```
     */
    (id: string, data?: EventData): Promise<void>;

    /**
     * Associate data with the current visitor. An `id` string sets the Distinct ID.
     *
     * @example ```
     * umami.identify({ id: 'user-123', plan: 'pro' });
     * ```
     */
    (data: EventData & { id?: string }): Promise<void>;
  };
  getSession: () => {
    cache: string | undefined;
    website: string | null;
  };
};

declare global {
  interface Window {
    umami: UmamiTracker;
    umamiConfig?: UmamiConfig;
  }
}

export type BeforeSend = (
  type: string,
  payload: Record<string, unknown>,
) =>
  | Record<string, unknown>
  | null
  | undefined
  | Promise<Record<string, unknown> | null | undefined>;

export type UmamiConfig = {
  websiteId?: string;
  hostUrl?: string;
  autoTrack?: boolean;
  autoPageview?: boolean;
  doNotTrack?: boolean;
  excludeSearch?: boolean;
  excludeHash?: boolean;
  domains?: string | string[];
  tag?: string;
  distinctId?: string;
  salt?: string;
  /** Generates the salt from the current UTC time. Ignored when `salt` is set. */
  saltRotation?: 'hourly' | 'daily' | 'weekly' | 'monthly';
  beforeSend?: BeforeSend | string;
  errors?: boolean;
  release?: string;
  environment?: string;
  performance?: boolean;
  fetchCredentials?: RequestCredentials;
  [key: string]: unknown;
};

type Payload = Record<string, unknown>;
type TrackerWindow = Window &
  typeof globalThis & {
    doNotTrack?: string | number | null;
    navigator: Navigator & {
      msDoNotTrack?: string | number | null;
    };
  };
type TrackerDocument = Document & {
  currentScript: HTMLScriptElement | null;
  prerendering?: boolean;
};
type MetricEntry = PerformanceEntry & {
  activationStart: number;
  duration: number;
  hadRecentInput: boolean;
  interactionId: number;
  responseStart: number;
  startTime: number;
  value: number;
};
(window => {
  const {
    screen: { width, height },
    navigator: { language, doNotTrack: ndnt, msDoNotTrack: msdnt },
    location,
    document,
    history,
    top,
    doNotTrack,
  } = window;
  const { currentScript, referrer } = document as TrackerDocument;
  const globalConfig = window.umamiConfig || {};
  // A second copy of the tracker must not install duplicate listeners or hooks.
  if (window.umami) return;
  if (!currentScript && !globalConfig.websiteId && !globalConfig.hostUrl) return;

  const { hostname, href, origin } = location;

  let localStorage: Storage | undefined;
  try {
    localStorage = href.startsWith('data:') ? undefined : window.localStorage;
  } catch {
    /* (DOMException) SecurityError: Access is denied for this document. */
  }

  const _data = 'data-';
  const _false = 'false';
  const _true = 'true';
  const attr = currentScript ? currentScript.getAttribute.bind(currentScript) : () => null;
  const toCamelCase = (value: string) =>
    value.replace(/-([a-z])/g, match => match[1].toUpperCase());
  const config = (value: string): string | null => {
    const fromAttr = attr(`${_data}${value}`);
    if (fromAttr != null) return fromAttr;

    const fromGlobal = (globalConfig as Record<string, unknown>)[toCamelCase(value)];
    if (fromGlobal == null || typeof fromGlobal === 'function') return null;
    return Array.isArray(fromGlobal) ? fromGlobal.join(',') : String(fromGlobal);
  };

  const getBeforeSend = (): BeforeSend | undefined => {
    const name = config('before-send');
    const callback = name
      ? (window as unknown as Record<string, unknown>)[name]
      : (globalConfig as Record<string, unknown>).beforeSend;
    return typeof callback === 'function' ? (callback as BeforeSend) : undefined;
  };

  const website = config('website-id');
  const hostUrl = config('host-url');
  const distinctId = config('distinct-id') || undefined;
  const tag = config('tag') || undefined;
  const salt = config('salt') || undefined;
  const saltRotation = config('salt-rotation');
  const autoTrack = config('auto-track') !== _false;
  const dnt = config('do-not-track') === _true;
  const excludeSearch = config('exclude-search') === _true;
  const excludeHash = config('exclude-hash') === _true;
  const domain = config('domains') || '';
  const credentials = (config('fetch-credentials') || 'omit') as RequestCredentials;
  const perf = config('performance') === _true;
  const autoPageview = config('auto-pageview') !== _false;

  const domains = domain.split(',').map(n => n.trim());
  const host =
    hostUrl ||
    '__COLLECT_API_HOST__' ||
    (currentScript ? currentScript.src.split('/').slice(0, -1).join('/') : '');

  if (!currentScript && !host) return;

  const endpoint = `${host.replace(/\/$/, '')}__COLLECT_API_ENDPOINT__`;
  const screen = `${width}x${height}`;
  const eventRegex = /data-umami-event-([\w-_]+)/;
  const eventNameAttribute = `${_data}umami-event`;
  const delayDuration = 300;
  const asyncHookTimeout = 1000;

  /* Helper functions */

  const normalize = (raw: string | URL): string => {
    if (!raw) return raw as string;
    try {
      const u = new URL(raw, location.href);
      if (excludeSearch) u.search = '';
      if (excludeHash) u.hash = '';
      return u.toString();
    } catch {
      return raw as string;
    }
  };

  // Strip the origin from same-origin referrers so the referrer domain
  // is never saved when it matches the current hostname
  const stripOrigin = (url: string): string =>
    url === origin || url?.startsWith(`${origin}/`) ? url.slice(origin.length) : url;

  // Evaluated per payload so a long-lived page still rotates.
  const getSalt = () => {
    if (salt) return salt;
    const length = { hourly: 13, daily: 10, weekly: 10, monthly: 7 }[saltRotation as string];
    if (!length) return undefined;
    const now = new Date();
    if (saltRotation === 'weekly') now.setUTCDate(now.getUTCDate() - now.getUTCDay());
    return now.toISOString().slice(0, length);
  };

  const getPayload = () => ({
    website,
    screen,
    language,
    title: document.title,
    hostname,
    url: currentUrl,
    referrer: stripOrigin(currentRef),
    tag,
    id: identity ? identity : undefined,
    salt: getSalt(),
  });

  const hasDoNotTrack = () => {
    const dnt = doNotTrack || ndnt || msdnt;
    return dnt === 1 || dnt === '1' || dnt === 'yes';
  };

  /* Event handlers */

  const clearPendingPageview = () => {
    if (pageviewTimer !== undefined) {
      clearTimeout(pageviewTimer);
      pageviewTimer = undefined;
    }
  };

  const commitPageview = () => {
    committedUrl = currentUrl;
    committedRef = currentRef;
  };

  const schedulePageview = () => {
    clearPendingPageview();
    pageviewTimer = setTimeout(() => {
      pageviewTimer = undefined;
      commitPageview();
      void track();
    }, delayDuration);
  };

  const flushPendingPageview = () => {
    if (pageviewTimer === undefined) return;
    clearTimeout(pageviewTimer);
    pageviewTimer = undefined;
    commitPageview();
    if (autoPageview) void track();
  };

  const trackUrlChange = (url?: string | URL | null) => {
    if (!url) return;

    const normalized = normalize(url);

    // The URL may already have been handled by the pushState/replaceState hook
    // (e.g. a router calling replaceState while handling popstate). Returning
    // early keeps currentRef pointing at the previous page, so the pending
    // pageview does not report itself as its own referrer.
    if (normalized === currentUrl) return;

    const pageviewWasPending = pageviewTimer !== undefined;

    // Returning to the last recorded page before the pending pageview fired
    // means the intermediate route was debounced away; restore the old state
    // instead of counting the same page twice or reporting it as its own referrer.
    if (pageviewWasPending && autoPageview && normalized === committedUrl) {
      clearPendingPageview();
      currentUrl = normalized;
      currentRef = committedRef;
      return;
    }

    if (!pageviewWasPending) {
      if (typeof flushPerformance === 'function') {
        flushPerformance();
      }
      if (autoPageview) {
        committedUrl = currentUrl;
        committedRef = currentRef;
      }
      currentRef = currentUrl;
    }

    currentUrl = normalized;

    if (autoPageview) {
      schedulePageview();
    }
  };

  const handlePush = (_state: unknown, _title: string, url?: string | URL | null) =>
    trackUrlChange(url);

  // Back/Forward navigations fire `popstate` without touching pushState or
  // replaceState, so they need their own listener. `location.href` is read at
  // event time; the currentUrl/currentRef check keeps this from double
  // counting when a router also calls replaceState during the same traversal.
  // Clicking an in-page anchor also fires popstate; hash-only changes are
  // ignored so they don't count as page views.
  const handlePopState = () => {
    const url = normalize(window.location.href);

    if (url.split('#')[0] === currentUrl.split('#')[0]) return;

    trackUrlChange(url);
  };

  const handlePageShow = (event: PageTransitionEvent) => {
    if (!event.persisted) return;

    // A page restored from the bfcache is a new view; count it and restart the
    // performance sample that pagehide flushed before the page was frozen.
    if (autoPageview) schedulePageview();
    if (typeof flushPerformance === 'function') flushPerformance();
  };

  const handleVisibilityChange = () => {
    if (document.visibilityState === 'hidden') flushPendingPageview();
  };

  const handlePathChanges = () => {
    const hook = (
      _this: History,
      method: 'pushState' | 'replaceState',
      callback: typeof handlePush,
    ) => {
      const orig = _this[method];
      return (...args: Parameters<History['pushState']>) => {
        const result = orig.apply(_this, args);
        callback.apply(null, args);
        return result;
      };
    };

    history.pushState = hook(history, 'pushState', handlePush);
    history.replaceState = hook(history, 'replaceState', handlePush);
    window.addEventListener('popstate', handlePopState);
  };

  const handleClicks = () => {
    const trackElement = async (el: Element, onAsyncHook?: (hook: Promise<unknown>) => void) => {
      const eventName = el.getAttribute(eventNameAttribute);
      if (eventName) {
        const eventData: EventData = {};

        el.getAttributeNames().forEach(name => {
          const match = name.match(eventRegex);
          if (match) eventData[match[1]] = el.getAttribute(name) as string;
        });

        return send({ ...getPayload(), name: eventName, data: eventData }, 'event', onAsyncHook);
      }
    };
    const onClick = (e: MouseEvent) => {
      const target = e.target as Element | null;
      if (!target || typeof target.closest !== 'function') return;
      const eventEl = target.closest(`[${eventNameAttribute}]`);
      if (!eventEl) return;

      // Unloading the page would cancel an async beforeSend before the event is sent,
      // so same-tab links wait for the hook (not the collector) before navigating.
      const holdNavigation = (hook: Promise<unknown>) => {
        if (e.defaultPrevented || eventEl.tagName !== 'A') return;
        const anchor = eventEl as HTMLAnchorElement;
        const href = anchor.href;
        if (!href) return;

        // Download links, named targets, and modifier clicks keep the browser's
        // default behavior instead of being turned into a location change.
        if (anchor.hasAttribute('download')) return;
        const target = anchor.target.toLowerCase();
        if (target && target !== '_self' && target !== '_top') return;
        if (e.ctrlKey || e.shiftKey || e.metaKey || e.altKey || e.button === 1) return;

        let destination: URL;
        try {
          destination = new URL(href, location.href);
        } catch {
          return;
        }
        // In-page anchors are not page navigations.
        if (
          destination.hash &&
          destination.origin === location.origin &&
          destination.pathname === location.pathname &&
          destination.search === location.search
        ) {
          return;
        }

        e.preventDefault();
        let timeoutId: ReturnType<typeof setTimeout> | undefined;
        let finished = false;
        const navigate = () => {
          if (finished) return;
          finished = true;
          if (timeoutId !== undefined) clearTimeout(timeoutId);
          // setTimeout lets send() start its keepalive fetch first.
          setTimeout(() => {
            const destinationWindow = target === '_top' ? (top as WindowProxy) : window;
            destinationWindow.location.href = href;
          });
        };
        timeoutId = setTimeout(navigate, asyncHookTimeout);
        hook.then(navigate, navigate);
      };

      return trackElement(eventEl, holdNavigation);
    };
    // Listen during bubbling so application click handlers can call
    // preventDefault() before the tracker considers holding navigation.
    document.addEventListener('click', onClick);
  };

  /* Tracking functions */

  const trackingDisabled = () =>
    disabled ||
    // Trickle allows data-website-id to be omitted: the server maps the page
    // hostname to a website. Upstream Umami requires the attribute.
    localStorage?.getItem('umami.disabled') ||
    (window.name === 'umami.disabled' && top !== window) ||
    (domain && !domains.includes(hostname)) ||
    (dnt && hasDoNotTrack());

  const send = async (
    payload: Payload | null | undefined,
    type = 'event',
    onAsyncHook?: (hook: Promise<unknown>) => void,
  ): Promise<void> => {
    if (trackingDisabled()) return;

    if (payload && typeof payload === 'object' && 'data' in payload) {
      const normalized = normalizeEventData(payload.data);
      if (normalized === undefined) {
        const rest = { ...payload };
        delete rest.data;
        payload = rest;
      } else {
        payload = { ...payload, data: normalized };
      }
    }

    const callback = getBeforeSend();

    if (typeof callback === 'function') {
      let result: unknown;
      try {
        result = callback(type, payload as Payload);
      } catch {
        return;
      }
      // Any thenable, not only a native Promise (polyfills, other frames, promise libraries).
      if (typeof (result as PromiseLike<unknown> | null)?.then === 'function') {
        const promise = Promise.resolve(result);
        try {
          onAsyncHook?.(promise);
        } catch {}
        try {
          payload = (await promise) as Payload | null | undefined;
        } catch {
          return;
        }
      } else {
        payload = result as Payload | null | undefined;
      }
    }

    if (!payload) return;

    try {
      const res = await fetchWithTimeout(endpoint, {
        keepalive: true,
        method: 'POST',
        body: JSON.stringify({ type, payload }),
        headers: {
          'Content-Type': 'application/json',
          ...(website ? { 'x-umami-website-id': website } : {}),
          'x-umami-hostname': hostname,
          ...(typeof cache !== 'undefined' && { 'x-umami-cache': cache }),
        },
        credentials,
      });

      if (!res.ok) return;

      const data = (await res.json().catch(() => null)) as {
        cache?: unknown;
        disabled?: unknown;
      } | null;
      if (data) {
        if (typeof data.disabled === 'boolean') disabled = data.disabled;
        if (typeof data.cache === 'string') cache = data.cache;
      }
    } catch {}
  };

  const init = () => {
    if (initialized) return;
    initialized = true;

    if (autoPageview) {
      track();
      window.addEventListener('pagehide', flushPendingPageview);
      document.addEventListener('visibilitychange', handleVisibilityChange, true);
    }
    handlePathChanges();
    if (autoTrack) handleClicks();
    if (perf) initPerformance();
    if (autoPageview || perf) window.addEventListener('pageshow', handlePageShow);
  };

  const track = (
    name?: string | Payload | ((payload: Payload) => Payload),
    data?: EventData,
  ): Promise<void> => {
    if (typeof name === 'string') return send({ ...getPayload(), name, data });
    if (typeof name === 'object') return send({ ...name });
    if (typeof name === 'function') return send(name(getPayload()));
    return send(getPayload());
  };

  const identify = (
    id: string | (EventData & { id?: string }),
    data?: EventData,
  ): Promise<void> => {
    const nextIdentity = typeof id === 'string' ? id : id.id;

    if (nextIdentity !== undefined) {
      identity = nextIdentity;
    }

    return send(
      {
        ...getPayload(),
        data: typeof id === 'object' ? id : data,
      },
      'identify',
    );
  };

  /* Performance */

  const initPerformance = () => {
    const metrics: Record<string, number> = {};
    let sent = false;
    let timeoutId: ReturnType<typeof setTimeout> | undefined;
    let isInitialLoad = true;
    let activationStart = 0;

    const getEntriesByType = (type: string): MetricEntry[] => {
      try {
        return (window.performance?.getEntriesByType?.(type) as MetricEntry[]) || [];
      } catch {
        return [];
      }
    };

    const getFirstHiddenTime = () => {
      const doc = document as TrackerDocument;
      if (doc.prerendering) {
        return Infinity;
      }
      const navEntry = getEntriesByType('navigation')?.[0];
      const navActivationStart = navEntry?.activationStart || 0;
      const hiddenEntry = getEntriesByType('visibility-state')?.find(
        entry => entry.name === 'hidden' && entry.startTime >= navActivationStart,
      );
      return hiddenEntry?.startTime ?? (document.visibilityState === 'hidden' ? 0 : Infinity);
    };

    let firstHiddenTime = getFirstHiddenTime();

    const observe = (type: string, callback: (entry: MetricEntry) => void) => {
      try {
        const observer = new PerformanceObserver(list => {
          (list.getEntries() as MetricEntry[]).forEach(callback);
        });
        observer.observe({ type, buffered: true });
      } catch {
        /* not supported */
      }
    };

    // TTFB
    observe('navigation', entry => {
      activationStart = entry.activationStart || 0;
      metrics.ttfb = Math.max(entry.responseStart - activationStart, 0);
    });

    // FCP
    observe('paint', entry => {
      if (
        isInitialLoad &&
        entry.name === 'first-contentful-paint' &&
        entry.startTime < firstHiddenTime
      ) {
        metrics.fcp = Math.max(entry.startTime - activationStart, 0);
      }
    });

    // LCP
    observe('largest-contentful-paint', entry => {
      if (isInitialLoad && entry.startTime < firstHiddenTime) {
        metrics.lcp = Math.max(entry.startTime - activationStart, 0);
      }
    });

    // CLS - session windows algorithm (gap < 1s, max 5s duration; report worst window)
    let clsSessionValue = 0;
    let clsSessionEntries: MetricEntry[] = [];
    observe('layout-shift', entry => {
      if (!entry.hadRecentInput) {
        const lastEntry = clsSessionEntries[clsSessionEntries.length - 1];
        const firstEntry = clsSessionEntries[0];
        if (
          lastEntry &&
          entry.startTime - lastEntry.startTime - lastEntry.duration < 1000 &&
          entry.startTime - firstEntry.startTime < 5000
        ) {
          clsSessionValue += entry.value;
          clsSessionEntries.push(entry);
        } else {
          clsSessionValue = entry.value;
          clsSessionEntries = [entry];
        }
        if (clsSessionValue > (metrics.cls || 0)) {
          metrics.cls = clsSessionValue;
        }
      }
    });

    // INP - group by interactionId, 98th percentile, 40ms threshold
    let interactions: Record<number, number> = {};
    let inpObserver: PerformanceObserver | undefined;
    const recordInteractions = (entries: PerformanceEntryList) => {
      (entries as MetricEntry[]).forEach(entry => {
        if (entry.interactionId) {
          const existing = interactions[entry.interactionId];
          if (!existing || entry.duration > existing) {
            interactions[entry.interactionId] = entry.duration;
          }
        }
      });
    };
    try {
      inpObserver = new PerformanceObserver(list => recordInteractions(list.getEntries()));
      inpObserver.observe({
        type: 'event',
        buffered: true,
        durationThreshold: 40,
      } as PerformanceObserverInit);
    } catch {
      /* not supported */
    }

    const computeInp = () => {
      if (inpObserver) recordInteractions(inpObserver.takeRecords());
      const values = Object.values(interactions).sort((a, b) => b - a);
      if (values.length) {
        const p98Index = Math.floor(Math.max(values.length, 10) * 0.02);
        metrics.inp = values[Math.min(p98Index, values.length - 1)];
      }
    };

    const applyFallbackMetrics = () => {
      if (!isInitialLoad) return;

      if (metrics.ttfb === undefined) {
        const navigation = getEntriesByType('navigation')?.[0];
        if (navigation) {
          metrics.ttfb = Math.max(navigation.responseStart - (navigation.activationStart || 0), 0);
        }
      }

      if (metrics.fcp === undefined) {
        const fcpEntry = getEntriesByType('paint')?.find(
          entry => entry.name === 'first-contentful-paint',
        );
        if (fcpEntry && fcpEntry.startTime < firstHiddenTime) {
          metrics.fcp = Math.max(fcpEntry.startTime - activationStart, 0);
        }
      }

      if (metrics.lcp === undefined) {
        const lcpEntries = getEntriesByType('largest-contentful-paint');
        const lcpEntry = lcpEntries?.[lcpEntries.length - 1];
        if (lcpEntry && lcpEntry.startTime < firstHiddenTime) {
          metrics.lcp = Math.max(lcpEntry.startTime - activationStart, 0);
        }
      }
    };

    const sendPerformance = () => {
      if (sent) return;

      applyFallbackMetrics();
      computeInp();

      // Do not send an empty performance event when the browser reported no
      // supported metrics. A later visibility/pagehide can still send it.
      if (Object.keys(metrics).length === 0) return;

      sent = true;
      if (timeoutId) clearTimeout(timeoutId);
      send({ ...getPayload(), ...metrics }, 'performance');
    };

    flushPerformance = () => {
      sendPerformance();
      isInitialLoad = false;
      Object.keys(metrics).forEach(k => {
        delete metrics[k];
      });
      activationStart = 0;
      clsSessionValue = 0;
      clsSessionEntries = [];
      interactions = {};
      sent = false;
      if (timeoutId) clearTimeout(timeoutId);
      timeoutId = setTimeout(sendPerformance, 10000);
    };
    timeoutId = setTimeout(sendPerformance, 10000);

    const onVisibilityChange = (event: Event) => {
      if (document.visibilityState === 'hidden') {
        if (firstHiddenTime === Infinity) {
          firstHiddenTime = event.timeStamp || performance.now();
        }
        sendPerformance();
      }
    };

    document.addEventListener('visibilitychange', onVisibilityChange, true);
    document.addEventListener('prerenderingchange', onVisibilityChange, true);
    window.addEventListener('pagehide', sendPerformance);
  };

  /* Start */

  let currentUrl = normalize(href);
  let currentRef = normalize(referrer);
  // The last pageview that was actually committed, used to keep referrers
  // stable while a debounced SPA pageview is still pending.
  let committedUrl = currentUrl;
  let committedRef = currentRef;
  let pageviewTimer: ReturnType<typeof setTimeout> | undefined;

  let initialized = false;
  let disabled = false;
  let cache: string | undefined;
  let identity = distinctId;
  let flushPerformance: (() => void) | undefined;

  const errors = createErrorCollector({
    endpoint,
    enabled: config('errors') === _true,
    disabled: () => !!trackingDisabled(),
    context: getPayload,
    cache: () => cache,
    updateCache: token => {
      cache = token;
    },
    release: config('release') || '',
    environment: config('environment') || 'production',
    beforeSend: async payload => {
      const callback = getBeforeSend();
      return typeof callback === 'function' ? callback('error', payload) : payload;
    },
  });
  window.umami = {
    track,
    identify,
    getSession: () => ({ cache, website: website ?? null }),
    ...errors,
  } as UmamiTracker;

  if (distinctId) {
    void identify(distinctId);
  }

  if ((autoPageview || autoTrack || perf) && !trackingDisabled()) {
    // Deferred scripts run at "interactive"; don't wait for images and other
    // slow resources to finish loading before initializing.
    if (document.readyState === 'loading') {
      document.addEventListener('DOMContentLoaded', init, { once: true });
    } else {
      init();
    }
  }
})(window as TrackerWindow);
