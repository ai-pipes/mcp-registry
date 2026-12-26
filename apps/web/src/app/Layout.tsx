import { useRef } from 'react';
import { Outlet, ScrollRestoration, useLocation } from 'react-router';
import { SectionLinks } from '@/app/SectionLinks.tsx';
import { locate } from '@/app/sections.ts';
import { TopBar } from '@/app/TopBar.tsx';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { strings } from '@/strings.ts';

/** App shell: the bar at the top, under it the pages of the open section and the page itself. */
export function Layout() {
  const { me } = useAuth();
  const { pathname } = useLocation();
  const main = useRef<HTMLElement>(null);
  const place = locate(pathname);
  // Manage is for administrators: at its addresses a member reads "Access denied" beside their own menu.
  const mode = me?.role === 'admin' ? place.mode : 'work';
  const section = place.mode === mode ? place.section : undefined;
  return (
    <div className="flex min-h-svh flex-col">
      <a
        href="#main"
        className="sr-only z-50 rounded-4xl border bg-popover font-medium shadow-lg focus:not-sr-only focus:fixed focus:top-4 focus:left-4 focus:px-4.5 focus:py-2.5"
        onClick={(e) => {
          // Not a move to `#main`: a page with unsaved edits would ask whether to leave it.
          e.preventDefault();
          main.current?.focus();
        }}
      >
        {strings.nav.skip}
      </a>
      <TopBar mode={mode} />
      <div className="flex min-w-0 flex-1 flex-col gap-7 px-4 pt-8 pb-14 md:px-6 md:pt-13 md:pb-18">
        {section && section.pages.length > 1 && (
          <div className="mx-auto w-full max-w-[1132px]">
            <SectionLinks section={section} />
          </div>
        )}
        <main
          ref={main}
          id="main"
          tabIndex={-1}
          // Not a control: it only takes the focus of "Skip to content".
          className="mx-auto w-full max-w-[1132px] min-w-0 flex-1 outline-none"
        >
          <Outlet />
        </main>
      </div>
      {/* The window scrolls (no inner container): a new route starts at the top, back/forward restores. */}
      <ScrollRestoration />
    </div>
  );
}
