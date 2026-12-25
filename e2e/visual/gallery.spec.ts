import { expect, test } from '@playwright/test';

const ORIGIN = 'http://127.0.0.1:4174';
// What the entry itself loads. The preview server answers any other path with index.html, so a
// forgotten API stub would otherwise pass unnoticed.
const OWN_FILES = new Set(['document', 'script', 'stylesheet', 'font']);

for (const colorScheme of ['light', 'dark'] as const) {
  for (const width of [1280, 390]) {
    test(`gallery, ${colorScheme}, ${width}px`, async ({ page }) => {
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

      await page.setViewportSize({ width, height: 800 });
      await page.emulateMedia({ colorScheme });
      await page.goto('/gallery');
      await expect(page.locator('[data-visual-gallery]')).toBeVisible();
      // The open popups, each in its own frame (visual/OpenPopup.tsx).
      const popups = page.locator('iframe');
      await expect(popups).toHaveCount(7);
      await Promise.all(
        (await popups.all()).map((frame) =>
          expect(frame.contentFrame().locator('[data-slot$="-content"]')).toBeVisible(),
        ),
      );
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
}
