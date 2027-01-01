// Setup for the `web` test project (jsdom): polyfills the browser APIs the Base UI primitives
// under shadcn need, runs the shared msw server, and provides `renderWithApp`.
import { CSPProvider } from '@base-ui/react/csp-provider';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, configure, render } from '@testing-library/react';
import { userEvent } from '@testing-library/user-event';
import { createElement, type ReactElement } from 'react';
import { createMemoryRouter, RouterProvider, type RouteObject } from 'react-router';
import { afterAll, afterEach, beforeAll } from 'vite-plus/test';
import { Toaster } from '@/components/Toaster.tsx';
import { server } from './msw/handlers.ts';

// How long an element is waited for. The default, 1 s, is too short on a busy machine. The limits of a
// test and of `expect.poll` are in vite.config.ts; use this `waitFor`, not `vi.waitFor` (always 1 s).
configure({ asyncUtilTimeout: 5_000 });

// --- the clock -------------------------------------------------------------------------------

// The fixtures have fixed dates, and a page leaves the year out of a date of the current one: every
// run starts on the same day (that of the screenshots, e2e/visual/page.ts) and goes on from there.
// Fake timers set up later take this clock over, and `vi.useRealTimers()` brings it back.
const RealDate = Date;
const ahead = RealDate.parse('2026-12-25T18:16:00Z') - RealDate.now();
const now = () => RealDate.now() + ahead;
globalThis.Date = new Proxy(RealDate, {
  construct: (target, args, newTarget) =>
    Reflect.construct(target, args.length > 0 ? args : [now()], newTarget),
  apply: () => new RealDate(now()).toString(),
  get: (target, key, receiver) =>
    key === 'now' ? now : (Reflect.get(target, key, receiver) as unknown),
});

// --- jsdom polyfills -------------------------------------------------------------------------

if (!('ResizeObserver' in globalThis)) {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
}

// jsdom does not implement scrolling; `<ScrollRestoration />` calls it on every navigation.
window.scrollTo = () => {};

if (typeof window.matchMedia !== 'function') {
  window.matchMedia = (query: string): MediaQueryList => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
  });
}

const elementStubs = {
  hasPointerCapture: () => false,
  setPointerCapture: () => {},
  releasePointerCapture: () => {},
  scrollIntoView: () => {},
  getAnimations: () => [],
};
for (const [name, value] of Object.entries(elementStubs)) {
  if (!(name in Element.prototype)) {
    Object.defineProperty(Element.prototype, name, { value, writable: true, configurable: true });
  }
}

// --- msw -------------------------------------------------------------------------------------

beforeAll(() => server.listen({ onUnhandledFrame: 'error' }));
afterEach(() => {
  cleanup(); // toasts live in <Toaster />'s provider, so unmounting clears them
  server.resetHandlers();
});
afterAll(() => server.close());

// --- rendering -------------------------------------------------------------------------------

export interface RenderOptions {
  /** Initial location of the in-memory router. Default `/`. */
  route?: string;
  /**
   * Route pattern the single `ui` element is mounted at, e.g. `/servers/:slug` so the page gets
   * `useParams()`. Default `*` (every path). Ignored when `ui` is a routes table.
   */
  path?: string;
  /** How many times a failed request is made again, as in the app. Default 0. */
  retry?: number;
}

/**
 * Renders `ui` the way the app does: inside Base UI's `CSPProvider` (no inline <style>), a
 * `QueryClientProvider` (no retries unless `retry` asks for them, so errors
 * surface at once), a memory data router at `route` (so `useBlocker` works), with the
 * `<Toaster />`. `ui` is either one element, mounted at `path` (default `*`; pass e.g.
 * `path: '/servers/:slug'` for route params), or a routes table such as the app's `routes`.
 * The returned `router` exposes `router.state.location`.
 */
export function renderWithApp(
  ui: ReactElement | RouteObject[],
  { route = '/', path = '*', retry = 0 }: RenderOptions = {},
) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry }, mutations: { retry: false } },
  });
  const user = userEvent.setup();
  const routes = Array.isArray(ui) ? ui : [{ path, element: ui }];
  const router = createMemoryRouter(routes, { initialEntries: [route] });
  const result = render(
    createElement(
      CSPProvider,
      { disableStyleElements: true },
      createElement(
        QueryClientProvider,
        { client: queryClient },
        createElement(RouterProvider, { router }),
        createElement(Toaster),
      ),
    ),
  );
  return { ...result, queryClient, user, router };
}
