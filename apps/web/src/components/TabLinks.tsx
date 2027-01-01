import { Link } from 'react-router';

export interface TabLink {
  /** Where `to` may change. */
  id?: string;
  to: string;
  label: string;
  /** Marks the page with a dot; a screen reader says this after its name. */
  mark?: string | undefined;
  current: 'page' | 'true' | undefined;
}

/**
 * Pages that belong together. Links and not tabs: each has an address of its own. They look like the
 * `line` tabs of the kit.
 */
export function TabLinks({ label, links }: { label: string; links: TabLink[] }) {
  return (
    <nav
      aria-label={label}
      className="no-scrollbar flex gap-4.5 overflow-x-auto shadow-[inset_0_-1px_0_var(--border)]"
    >
      {links.map((link) => (
        <Link
          key={link.id ?? link.to}
          to={link.to}
          aria-current={link.current}
          className="relative shrink-0 px-0.5 py-2.5 whitespace-nowrap text-muted-foreground transition-colors after:absolute after:inset-x-0 after:bottom-0 after:h-0.5 after:bg-foreground after:opacity-0 hover:text-foreground focus-visible:-outline-offset-2 aria-[current]:font-semibold aria-[current]:text-foreground aria-[current]:after:opacity-100"
        >
          {link.label}
          {link.mark && (
            <>
              <span className="sr-only">, {link.mark}</span>
              <span
                aria-hidden
                className="ml-1.5 inline-block size-1.5 rounded-full bg-brand-text align-middle"
              />
            </>
          )}
        </Link>
      ))}
    </nav>
  );
}
