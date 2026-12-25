import { expect, test, type FrameLocator, type Page } from '@playwright/test';

const ORIGIN = 'http://127.0.0.1:4174';
// What the entry itself loads. The preview server answers any other path with index.html, so a
// forgotten API stub would otherwise pass unnoticed.
const OWN_FILES = new Set(['document', 'script', 'stylesheet', 'font']);

type Theme = 'light' | 'dark';

/** Opens a page of the entry; the list it returns gets every page error and request without a stub. */
async function open(page: Page, path: string, colorScheme: Theme, width: number, height: number) {
  const problems: string[] = [];
  page.on('pageerror', (error) => problems.push(`page error: ${error.message}`));
  await page.route('**/*', async (route) => {
    const request = route.request();
    if (new URL(request.url()).origin === ORIGIN && OWN_FILES.has(request.resourceType())) {
      await route.continue();
      return;
    }
    problems.push(`request without a stub: ${request.method()} ${request.url()}`);
    await route.abort();
  });
  await page.setViewportSize({ width, height });
  await page.emulateMedia({ colorScheme });
  await page.goto(path);
  return problems;
}

// An open list follows its field at once: a transition would leave a random width in the picture.
async function expectListAsWideAsField(page: Page | FrameLocator, list: string, field: string) {
  await expect(page.locator(list)).toHaveCSS('transition-property', 'none');
  const box = await page.locator(field).boundingBox();
  await expect.poll(async () => (await page.locator(list).boundingBox())?.width).toBe(box?.width);
}

const SELECT = ['[data-slot="select-content"]', '[data-slot="select-trigger"]'] as const;
const COMBOBOX = ['[data-slot="combobox-content"]', '[data-slot="combobox-chips"]'] as const;

for (const colorScheme of ['light', 'dark'] as const) {
  for (const width of [1280, 390]) {
    test(`gallery, ${colorScheme}, ${width}px`, async ({ page }) => {
      const problems = await open(page, '/gallery', colorScheme, width, 800);
      await expect(page.locator('[data-visual-gallery]')).toBeVisible();
      // The open popups, each in its own frame (visual/OpenPopup.tsx).
      const popups = page.locator('iframe');
      await expect(popups).toHaveCount(7);
      await Promise.all(
        (await popups.all()).map((frame) =>
          expect(frame.contentFrame().locator('[data-slot$="-content"]')).toBeVisible(),
        ),
      );
      const frame = (name: string) => page.locator(`iframe[src$="/${name}"]`).contentFrame();
      await expectListAsWideAsField(frame('select'), ...SELECT);
      await expectListAsWideAsField(frame('combobox'), ...COMBOBOX);
      // A popup takes the focus when it opens, and the last frame to load would win: give it back.
      await page.evaluate(async () => {
        await document.fonts.ready;
        window.focus();
      });
      // Before the picture too: a broken page is reported by its cause and never becomes a baseline.
      expect(problems).toEqual([]);
      await expect(page).toHaveScreenshot(`gallery-${colorScheme}-${width}.png`, {
        fullPage: true,
      });
      expect(problems).toEqual([]);
    });
  }

  test(`open select, ${colorScheme}`, async ({ page }) => {
    const problems = await open(page, '/gallery/open/select', colorScheme, 390, 280);
    await expect(page.locator(SELECT[0])).toBeVisible();
    await expectListAsWideAsField(page, ...SELECT);
    // It opens with the chosen item marked.
    await expect(page.getByRole('option', { name: 'Any access' })).toBeFocused();
    await page.evaluate(() => document.fonts.ready);
    expect(problems).toEqual([]);
    await expect(page).toHaveScreenshot(`gallery-select-open-${colorScheme}.png`);
    expect(problems).toEqual([]);
  });
}

// The gallery draws focus with `data-show-focus`; here the inner input has the real one, and the
// product's own rule must show it on the whole field.
for (const slot of ['input-group', 'combobox-chips']) {
  test(`${slot}: focus is drawn around the field`, async ({ page }) => {
    await page.goto('/gallery');
    const field = page.locator(`[data-slot="${slot}"]`).first();
    await expect(field).toHaveCSS('outline-style', 'none');
    const input = field.locator('input').first();
    await input.focus();
    await expect(input).toHaveCSS('outline-style', 'none');
    await expect(field).toHaveCSS('outline', 'rgb(79, 70, 229) solid 2px');
    await expect(field).toHaveCSS('outline-offset', '2px');
  });
}
