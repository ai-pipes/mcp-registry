import type { LucideIcon } from 'lucide-react';
import type { ReactNode } from 'react';
import { Link } from 'react-router';
import { PANEL_ROW } from '@/components/Panel.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { cn } from '@/lib/utils.ts';

/**
 * A row of a list in a `CARD`: the name leads to the thing, under it what it is, at the end what can
 * be done with it (`children`); on a phone that goes under the text.
 */
export function ItemRow({
  icon: Icon,
  to,
  name,
  beside,
  description,
  facts,
  children,
}: {
  icon?: LucideIcon;
  to: string;
  name: string;
  /** After the name. */
  beside?: ReactNode;
  /** A text, or what stands in its place. */
  description: ReactNode;
  /** Small, one `<span>` each. */
  facts: ReactNode;
  children?: ReactNode;
}) {
  return (
    <li className={cn(PANEL_ROW, 'not-first:border-t max-md:flex-wrap')}>
      {Icon && (
        <span
          aria-hidden
          className="grid size-9 shrink-0 place-items-center rounded-md bg-muted text-foreground"
        >
          <Icon className="size-4.5" />
        </span>
      )}
      <div
        className={cn(
          'min-w-0 flex-1 wrap-anywhere',
          Icon ? 'max-md:basis-[calc(100%-3.125rem)]' : 'max-md:basis-full',
        )}
      >
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <Link to={to} className="font-semibold underline-offset-4 hover:underline">
            <VisibleText text={name} />
          </Link>
          {beside}
        </div>
        <p className="text-muted-foreground">
          {typeof description === 'string' ? <VisibleText text={description} /> : description}
        </p>
        <div className="mt-1 flex flex-wrap gap-x-2.5 text-[0.8125rem] text-muted-foreground">
          {facts}
        </div>
      </div>
      {children}
    </li>
  );
}

/** Why there is no button at the end of a row. */
export function Held({ icon: Icon, children }: { icon: LucideIcon; children: ReactNode }) {
  return (
    <span className="inline-flex min-w-0 items-center gap-1.5 text-[0.8125rem] font-[550] text-muted-foreground md:max-w-72">
      <Icon aria-hidden className="size-[15px] shrink-0" />
      <span className="min-w-0 wrap-anywhere">{children}</span>
    </span>
  );
}
