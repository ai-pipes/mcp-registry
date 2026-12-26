import { Link, useLocation } from 'react-router';
import { ariaCurrent, locate, type Section } from '@/app/sections.ts';

/**
 * The pages of a section, above the open one. Links and not tabs: each has an address of its own.
 * They look like the `line` tabs of the kit.
 */
export function SectionLinks({ section }: { section: Section }) {
  const { pathname } = useLocation();
  const open = locate(pathname).page;
  return (
    <nav
      aria-label={section.label}
      className="no-scrollbar flex gap-4.5 overflow-x-auto shadow-[inset_0_-1px_0_var(--border)]"
    >
      {section.pages.map((page) => (
        <Link
          key={page.to}
          to={page.to}
          aria-current={ariaCurrent(pathname, page.to, page === open)}
          className="relative shrink-0 px-0.5 py-2.5 whitespace-nowrap text-muted-foreground transition-colors after:absolute after:inset-x-0 after:bottom-0 after:h-0.5 after:bg-foreground after:opacity-0 hover:text-foreground focus-visible:-outline-offset-2 aria-[current]:font-semibold aria-[current]:text-foreground aria-[current]:after:opacity-100"
        >
          {page.label}
        </Link>
      ))}
    </nav>
  );
}
