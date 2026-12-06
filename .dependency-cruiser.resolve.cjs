// Resolve options for dependency-cruiser (`options.webpackConfig` in .dependency-cruiser.cjs).
// Not a webpack build: it only teaches the cruiser the web app's `@/` alias. tsconfig `paths`
// cannot be used for that, because tsconfig-paths needs `baseUrl`, which TypeScript 7 removed.
// Keep in sync with `resolve.alias` in apps/web/vite.config.ts and `paths` in apps/web/tsconfig.json (`@edition`: the core file there too).
const path = require('node:path');

module.exports = {
  resolve: {
    alias: {
      // `@edition` is the core implementation here: the cruiser must never see src/ee through it
      // (rule core-no-ee).
      '@edition': path.join(__dirname, 'apps/web/src/edition/core.ts'),
      '@': path.join(__dirname, 'apps/web/src'),
    },
  },
};
