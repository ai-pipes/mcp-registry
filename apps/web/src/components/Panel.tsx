import { useId, type ReactNode, type RefObject } from 'react';
import { Skeleton } from '@/components/ui/skeleton';
import { VisibleText } from '@/components/VisibleText.tsx';
import { useHandOverFocus } from '@/lib/focus.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

/** The inside of a row, also of one that is a link: the panel would cut the focus ring of that. */
export const PANEL_ROW =
  'flex items-center gap-3.5 px-4 py-3.5 focus-visible:-outline-offset-2 md:px-6';

export const CARD = 'overflow-hidden rounded-xl border bg-card';
export const PANEL_TITLE = 'text-lg leading-[1.3] font-semibold tracking-[-0.02em]';
/** What the list of a panel is, close under its title. */
export const PANEL_HINT = '-mt-2 px-4 pb-4 text-[0.8125rem] text-muted-foreground md:px-6';
/** An alert between the title of a panel and its content. */
export const PANEL_ALERT = 'mx-4 mb-5 w-auto md:mx-6';
/** In a narrow place of a wide window: the button stays under the text, as on a phone. */
export const NARROW_ALERT =
  'md:has-[>svg]:grid-cols-[auto_1fr] md:[&>button]:col-start-2 md:[&>button]:row-span-1 md:[&>button]:row-start-auto md:[&>button]:mt-2';
export const NARROW_PANEL_ALERT = `${PANEL_ALERT} ${NARROW_ALERT}`;

/** A part of a page that is made of cards. */
export function Part({
  ref,
  heir,
  className,
  children,
  ...name
}: {
  /** Takes the focus of what goes from the part. */
  ref: RefObject<HTMLElement | null>;
  /** Takes the focus when the part itself goes. */
  heir: RefObject<HTMLElement | null>;
  className?: string;
  children: ReactNode;
} & ({ 'aria-label': string } | { 'aria-labelledby': string })) {
  useHandOverFocus(ref, heir);
  return (
    <section
      ref={ref}
      {...name}
      tabIndex={-1}
      // Not a control: it only holds the place of what goes from it.
      className={cn('min-w-0 outline-none', className)}
    >
      {children}
    </section>
  );
}

/** A card with a list in it. */
export function Panel({
  title,
  action,
  ref,
  heir,
  children,
}: {
  title: string;
  action?: ReactNode;
  ref: RefObject<HTMLElement | null>;
  heir: RefObject<HTMLElement | null>;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <Part ref={ref} heir={heir} aria-labelledby={id} className={CARD}>
      <div className="flex min-h-18 flex-wrap items-center justify-between gap-x-3.5 gap-y-2 px-4 py-4 md:px-6">
        <h2 id={id} className={PANEL_TITLE}>
          {title}
        </h2>
        {action}
      </div>
      {children}
    </Part>
  );
}

/** A row that says what waits for somebody, with what can be done about it. */
export function PanelTask({
  icon,
  title,
  hint,
  action,
}: {
  icon: ReactNode;
  title: string;
  hint: ReactNode;
  action: ReactNode;
}) {
  return (
    <li className={cn(PANEL_ROW, 'not-first:border-t max-md:flex-wrap')}>
      {icon}
      {/* On a phone the action goes under the text. */}
      <div className="min-w-0 flex-1 wrap-anywhere max-md:basis-[calc(100%-3.75rem)]">
        <p className="font-semibold">
          <VisibleText text={title} />
        </p>
        <p className="text-[0.8125rem] text-muted-foreground">{hint}</p>
      </div>
      {action}
    </li>
  );
}

export function PanelLoading() {
  return (
    <div role="status" className="px-4 pb-5 md:px-6">
      <span className="sr-only">{strings.common.loading}</span>
      <Skeleton className="h-28 w-full" />
    </div>
  );
}

export function PanelEmpty({ title, hint }: { title: string; hint: string }) {
  return (
    <div className="px-4 pb-5 md:px-6">
      <p className="font-medium">{title}</p>
      <p className="text-[0.8125rem] text-muted-foreground">{hint}</p>
    </div>
  );
}

/** Under a list that is shown in part: the ways to the whole. */
export function PanelFoot({ children }: { children: ReactNode }) {
  return <div className="flex flex-wrap gap-2.5 border-t px-4 py-4 md:px-6">{children}</div>;
}
