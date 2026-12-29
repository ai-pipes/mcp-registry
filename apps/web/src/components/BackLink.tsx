import { ArrowLeftIcon } from 'lucide-react';
import type { ReactNode } from 'react';
import { Link } from 'react-router';
import { cn } from '@/lib/utils.ts';

const STYLE =
  '-mb-2 self-start wrap-anywhere text-muted-foreground underline-offset-4 hover:underline';

/** Another way from the page, beside its `BackLink`. */
export function BesideBackLink({ to, children }: { to: string; children: ReactNode }) {
  return (
    <Link to={to} className={STYLE}>
      {children}
    </Link>
  );
}

/** Above the title of a page: the list it belongs to. */
export function BackLink({ to, children }: { to: string; children: ReactNode }) {
  return (
    <Link to={to} className={cn(STYLE, 'inline-flex items-center gap-1.5')}>
      <ArrowLeftIcon aria-hidden className="size-4 shrink-0" />
      {children}
    </Link>
  );
}
