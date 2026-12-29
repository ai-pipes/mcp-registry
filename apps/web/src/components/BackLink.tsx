import { ArrowLeftIcon } from 'lucide-react';
import { Link } from 'react-router';

/** Above the title of a page: the list it belongs to. */
export function BackLink({ to, children }: { to: string; children: string }) {
  return (
    <Link
      to={to}
      className="-mb-2 inline-flex items-center gap-1.5 self-start text-muted-foreground underline-offset-4 hover:underline"
    >
      <ArrowLeftIcon aria-hidden className="size-4" />
      {children}
    </Link>
  );
}
