// The entry of the screenshot checks: the providers of src/main.tsx around single pages, without
// the app's menu, sign-in or server. Never part of a product build.
// Must stay first, as in src/main.tsx: turns Zod JIT off before @mcp/contracts creates its schemas.
import '@/zod-config.ts';
import { CSPProvider } from '@base-ui/react/csp-provider';
import { QueryClientProvider } from '@tanstack/react-query';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { createBrowserRouter, Outlet, RouterProvider } from 'react-router';
import { ServersPage } from '@/admin/servers/ServersPage.tsx';
import { createQueryClient } from '@/api/queryClient.ts';
import { Toaster } from '@/components/Toaster.tsx';
import { applyTheme } from '@/lib/theme.ts';
import { Gallery } from './Gallery.tsx';
import { OpenPopup } from './OpenPopup.tsx';
import './visual.css';

const root = document.getElementById('root');
if (!root) throw new Error('#root is missing in index.html');

applyTheme();

// A page is added under its real path.
const router = createBrowserRouter([
  {
    element: (
      <div className="mx-auto max-w-[1180px] px-6 py-10 max-md:px-4">
        <Outlet />
      </div>
    ),
    children: [
      { path: '/gallery', element: <Gallery /> },
      { path: '/admin/servers', element: <ServersPage /> },
    ],
  },
  // Framed by the gallery: one open popup in a window of its own.
  { path: '/gallery/open/:name', element: <OpenPopup /> },
]);

const queryClient = createQueryClient();

createRoot(root).render(
  <StrictMode>
    <CSPProvider disableStyleElements>
      <QueryClientProvider client={queryClient}>
        <RouterProvider router={router} />
        <Toaster />
      </QueryClientProvider>
    </CSPProvider>
  </StrictMode>,
);
