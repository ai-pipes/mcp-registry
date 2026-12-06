import { fileURLToPath } from 'node:url';
import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import { defineConfig } from 'vite-plus';

// Web SPA build (`pnpm build:web`, `vp build` in apps/web) and dev server (`pnpm dev:web`).
// The dev server proxies the API and MCP to a locally running server on :3000.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      // `@edition` is the only way into src/ee (dependency-cruiser rule core-no-ee): VITE_EDITION=ee
      // (`pnpm build:web:ee`) takes the enterprise edition, anything else the core, which holds none of it.
      '@edition': fileURLToPath(
        new URL(
          process.env['VITE_EDITION'] === 'ee' ? './src/ee/index.ts' : './src/edition/core.ts',
          import.meta.url,
        ),
      ),
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
  server: {
    proxy: {
      '/api': 'http://localhost:3000',
      '/mcp': 'http://localhost:3000',
    },
  },
});
