import type { FrameLocator, Page } from '@playwright/test';
import { expect, LOOKS, test, THEMES } from './page.ts';

// The open popups of the gallery, each in its own frame (visual/OpenPopup.tsx).
async function expectPopupsOpen(page: Page) {
  const popups = page.locator('iframe');
  await expect(popups).toHaveCount(7);
  await Promise.all(
    (await popups.all()).map((frame) =>
      expect(frame.contentFrame().locator('[data-slot$="-content"]')).toBeVisible(),
    ),
  );
}

// An open list follows its field at once: a transition would leave a random width in the picture.
async function expectListAsWideAsField(page: Page | FrameLocator, list: string, field: string) {
  await expect(page.locator(list)).toHaveCSS('transition-property', 'none');
  const box = await page.locator(field).boundingBox();
  await expect.poll(async () => (await page.locator(list).boundingBox())?.width).toBe(box?.width);
}

const SELECT = ['[data-slot="select-content"]', '[data-slot="select-trigger"]'] as const;
const COMBOBOX = ['[data-slot="combobox-content"]', '[data-slot="combobox-chips"]'] as const;

for (const { theme, width, look } of LOOKS) {
  test(`gallery, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open('/gallery', { theme, width });
    await expectPopupsOpen(page);
    const frame = (name: string) => page.locator(`iframe[src$="/${name}"]`).contentFrame();
    await expectListAsWideAsField(frame('select'), ...SELECT);
    await expectListAsWideAsField(frame('combobox'), ...COMBOBOX);
    await visual.expectPicture(`gallery-${look}`, { fullPage: true });
  });
}

for (const theme of THEMES) {
  test(`open select, ${theme}`, async ({ page, visual }) => {
    await visual.open('/gallery/open/select', {
      theme,
      width: 390,
      height: 280,
    });
    await expect(page.locator(SELECT[0])).toBeVisible();
    await expectListAsWideAsField(page, ...SELECT);
    // It opens with the chosen item marked.
    await expect(page.getByRole('option', { name: 'Any access' })).toBeFocused();
    await visual.expectPicture(`gallery-select-open-${theme}`);
  });
}

// The gallery draws focus with `data-show-focus`; here the inner input has the real one, and the
// product's own rule must show it on the whole field.
for (const slot of ['input-group', 'combobox-chips']) {
  test(`${slot}: focus is drawn around the field`, async ({ page, visual }) => {
    await visual.open('/gallery', { theme: 'light', width: 1280 });
    await expectPopupsOpen(page);
    const field = page.locator(`[data-slot="${slot}"]`).first();
    await expect(field).toHaveCSS('outline-style', 'none');
    const input = field.locator('input').first();
    // A popup may still take the focus just after it opened: then focus again.
    await expect(async () => {
      await input.focus();
      await expect(field).toHaveCSS('outline', 'rgb(79, 70, 229) solid 2px', { timeout: 2_000 });
      await expect(field).toHaveCSS('outline-offset', '2px', { timeout: 2_000 });
      await expect(input).toHaveCSS('outline-style', 'none', { timeout: 2_000 });
    }).toPass({ timeout: 60_000 });
  });
}
