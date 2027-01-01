// What every screenshot check shares: the looks, a page whose requests are all stubbed, the picture.
import { expect, test as base, type Page, type Route } from '@playwright/test';

export { expect };

const ORIGIN = 'http://127.0.0.1:4174';
// What the entry itself loads. The preview server answers any other path with index.html, so a
// forgotten API stub would otherwise pass unnoticed.
const OWN_FILES = new Set(['document', 'script', 'stylesheet', 'font']);
/** "Now" of every picture. Only the clock stands still: timers run. */
const NOW = '2026-12-25T18:16:00Z';

export const THEMES = ['light', 'dark'] as const;

/** Every page is drawn in both themes, on a desktop and on a phone. */
export const LOOKS = THEMES.flatMap((theme) =>
  [1280, 390].map((width) => ({ theme, width, look: `${theme}-${width}` })),
);

/** For a state beside the main one of its page: on a desktop and on a phone, a theme each. */
export const TWO_LOOKS = LOOKS.filter(({ look }) => ['light-1280', 'dark-390'].includes(look));

/** The answers of the API: a method and a path, such as `GET /api/servers`, and what to do with it. */
export type Api = Record<string, (route: Route) => Promise<void> | void>;

/** An answer with this body. */
export const send =
  (json: unknown, status = 200) =>
  (route: Route) =>
    route.fulfill({ status, json });
export const broken = send({ error: { code: 'internal', message: 'internal' } }, 500);
/** The connection breaks: nobody knows what was done. */
export const lost = (route: Route) => route.abort();
/** Refused by the gateway. */
export const refused = (status: number, code: string) =>
  send({ error: { code, message: code } }, status);
/** Never answered. */
export const silent = () => {};

/** The person comes back to the tab: the page asks for everything again. */
export const comeBack = (page: Page) =>
  page.evaluate(() => document.dispatchEvent(new Event('visibilitychange', { bubbles: true })));

/**
 * Nothing is under the pointer or in focus: a picture shows focus only on purpose, and next to a
 * field in focus an emulated browser draws edges its own way.
 */
export async function rest(page: Page) {
  await page.mouse.move(0, 0);
  await page
    .locator(':focus')
    .evaluateAll((all) => all.forEach((e) => e instanceof HTMLElement && e.blur()));
}

interface OpenOptions {
  theme: (typeof THEMES)[number];
  width: number;
  height?: number;
  api?: Api;
}

interface Visual {
  /** Opens a page of the entry. */
  open: (path: string, options: OpenOptions) => Promise<void>;
  /** Compares the page with its picture. Wait for what must be on the page before. */
  expectPicture: (name: string, options?: { fullPage?: boolean }) => Promise<void>;
}

/** How much wider each element is than the room it has. */
export const overflow = (page: Page, selector: string) =>
  page
    .locator(selector)
    .evaluateAll((all) => all.map((e) => Math.max(0, e.scrollWidth - e.clientWidth)));

/**
 * Nothing of `selector` is wider than its room, on two phones, a tablet and a narrow window. The page
 * is opened once and then made narrower and wider, one width after another.
 */
export const expectNoOverflow = (page: Page, selector: string) =>
  [320, 390, 768, 900].reduce(async (before, width) => {
    await before;
    await page.setViewportSize({ width, height: 800 });
    const sizes = await overflow(page, selector);
    expect(sizes.length).toBeGreaterThan(3);
    expect(sizes, `at ${width}px`).toEqual(sizes.map(() => 0));
  }, Promise.resolve());

/** A page error or a request without a stub fails the test, whatever else it checks. */
export const test = base.extend<{ visual: Visual }>({
  visual: async ({ page }, use) => {
    const problems: string[] = [];
    page.on('pageerror', (error) => problems.push(`page error: ${error.message}`));

    await use({
      open: async (path, { theme, width, height = 800, api = {} }) => {
        await page.route('**/*', async (route) => {
          const request = route.request();
          const { origin, pathname } = new URL(request.url());
          if (origin === ORIGIN) {
            const stub = api[`${request.method()} ${pathname}`];
            if (stub) {
              await stub(route);
              return;
            }
            if (OWN_FILES.has(request.resourceType())) {
              await route.continue();
              return;
            }
          }
          problems.push(`request without a stub: ${request.method()} ${request.url()}`);
          await route.abort();
        });
        await page.clock.setFixedTime(NOW);
        await page.setViewportSize({ width, height });
        await page.emulateMedia({ colorScheme: theme });
        await page.goto(path);
      },
      expectPicture: async (name, options = {}) => {
        await page.evaluate(async () => {
          await document.fonts.ready;
          // A frame may have taken the focus, and the last one to load would win.
          window.focus();
        });
        // Before the picture too: a broken page never becomes a baseline.
        expect(problems).toEqual([]);
        await expect(page).toHaveScreenshot(`${name}.png`, options);
      },
    });

    // Also after a failed test: there it names the cause.
    expect(problems).toEqual([]);
  },
});
