import { useRef } from 'react';
import { Link, useLocation } from 'react-router';
import { AccountMenu } from '@/app/AccountMenu.tsx';
import { BrandMark } from '@/app/BrandMark.tsx';
import { CountBadge, sectionCount, sectionsOf } from '@/app/menuSections.tsx';
import { ModeSwitch } from '@/app/ModeSwitch.tsx';
import { PhoneMenu } from '@/app/PhoneMenu.tsx';
import { ariaCurrent, locate, MODE_HOME, type Mode } from '@/app/sections.ts';
import { useMenuCounts } from '@/app/useMenuCounts.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { strings } from '@/strings.ts';

/**
 * Stays at the top while the page scrolls under it; `scroll-padding-top` in global.css keeps what
 * takes the focus out from under it. Below 900px the sections and the modes are in `PhoneMenu`.
 */
export function TopBar({ mode }: { mode: Mode }) {
  const { me } = useAuth();
  const { pathname } = useLocation();
  const open = locate(pathname).section;
  const home = useRef<HTMLAnchorElement>(null);
  const admin = me?.role === 'admin';
  const counts = useMenuCounts();
  return (
    // Beside the bar the page is visible, so it takes the clicks there.
    <header data-slot="top-bar" className="pointer-events-none sticky top-3 z-40 mt-3 px-3 md:px-6">
      <div className="pointer-events-auto mx-auto flex max-w-[1180px] items-center gap-1.5 rounded-4xl border bg-card/88 p-2 pl-4 shadow-bar backdrop-blur-lg md:pl-5">
        <Link
          ref={home}
          to={MODE_HOME[mode]}
          className="flex min-w-0 items-center gap-2.5 rounded-sm text-[1.0625rem] leading-tight font-medium tracking-[-0.02em] max-[900px]:mr-auto"
        >
          <BrandMark className="size-6.5 shrink-0" />
          <span className="truncate">{strings.app.title}</span>
        </Link>
        <nav aria-label={strings.nav.label} className="mx-auto hidden gap-0.5 min-[900px]:flex">
          {sectionsOf(mode, counts).map((section) => {
            const [first] = section.pages;
            const count = sectionCount(section, counts);
            return (
              <Link
                key={section.id}
                to={first.to}
                aria-label={count?.name}
                aria-current={ariaCurrent(pathname, first.to, section === open)}
                className="flex items-center gap-2 rounded-4xl px-3.25 py-2 whitespace-nowrap text-muted-foreground transition-colors hover:text-foreground focus-visible:z-10 aria-[current]:bg-muted aria-[current]:font-medium aria-[current]:text-foreground"
              >
                {section.label}
                {count && <CountBadge text={count.text} />}
              </Link>
            );
          })}
        </nav>
        {admin && <ModeSwitch mode={mode} className="hidden min-[900px]:block" />}
        {me && <AccountMenu me={me} />}
        <PhoneMenu mode={mode} admin={admin} counts={counts} home={home} />
      </div>
    </header>
  );
}
