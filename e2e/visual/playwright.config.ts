import { defineConfig, devices } from '@playwright/test';

// Screenshot checks of apps/web/visual. scripts/visual.sh (`pnpm visual`) builds and serves that
// entry and starts the browser in a pinned container; the config cannot run on its own.
export default defineConfig({
  testDir: '.',
  testMatch: '*.spec.ts',
  outputDir: '../../node_modules/.cache/playwright/visual-results',
  // No platform in the name: every machine compares with the same picture.
  snapshotPathTemplate: '{testDir}/__screenshots__/{arg}{ext}',
  // A missing baseline fails; only `pnpm visual:update` writes one.
  updateSnapshots: 'none',
  forbidOnly: !!process.env['CI'],
  retries: 0,
  // On an ARM Mac the browser is emulated: under load a screenshot takes longer than the default 5 s,
  // and more pages at a time only make each of them slower.
  workers: 2,
  timeout: 300_000,
  reporter: 'list',
  expect: {
    timeout: 120_000,
    // threshold: the default (0.2) lets a clearly different theme colour pass. 0.005 forgives one step
    // of grey out of 255 and no more: processors round the edges of round corners that differently.
    toHaveScreenshot: {
      animations: 'disabled',
      caret: 'hide',
      maxDiffPixels: 0,
      threshold: 0.005,
    },
  },
  use: {
    ...devices['Desktop Chrome'],
    baseURL: 'http://127.0.0.1:4174',
    locale: 'en-US',
    timezoneId: 'UTC',
    connectOptions: { wsEndpoint: 'ws://127.0.0.1:4175/', exposeNetwork: '<loopback>' },
  },
});
