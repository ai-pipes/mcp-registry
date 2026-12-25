import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vite-plus';
import web from '../vite.config.ts';

// The entry of the screenshot checks (scripts/visual.sh), built with the product's plugins and
// aliases. `vp preview` would inherit the dev server's proxy and send /api to a local server.
export default defineConfig({
  ...web,
  root: fileURLToPath(new URL('.', import.meta.url)),
  build: { outDir: 'dist', chunkSizeWarningLimit: 2000 },
  preview: { proxy: {} },
});
