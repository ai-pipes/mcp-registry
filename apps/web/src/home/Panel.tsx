import { useId, type ReactNode, type RefObject } from 'react';
import { Skeleton } from '@/components/ui/skeleton';
import { useHandOverFocus } from '@/lib/focus.ts';
import { strings } from '@/strings.ts';

/** The inside of a row, also of one that is a link: the panel would cut the focus ring of that. */
export const PANEL_ROW =
  'flex items-center gap-3.5 px-4 py-3.5 focus-visible:-outline-offset-2 md:px-6';

/** A card of Home with a list in it. */
export function Panel({
  title,
  action,
  ref,
  heir,
  children,
}: {
  title: string;
  action?: ReactNode;
  /** Takes the focus of what goes from the panel. */
  ref: RefObject<HTMLElement | null>;
  /** Takes the focus when the panel itself goes. */
  heir: RefObject<HTMLElement | null>;
  children: ReactNode;
}) {
  const id = useId();
  useHandOverFocus(ref, heir);
  return (
    <section
      ref={ref}
      aria-labelledby={id}
      tabIndex={-1}
      // Not a control: it only holds the place of what goes from the list.
      className="min-w-0 only:col-span-full overflow-hidden rounded-xl border bg-card outline-none"
    >
      <div className="flex min-h-18 flex-wrap items-center justify-between gap-x-3.5 gap-y-2 px-4 py-4 md:px-6">
        <h2 id={id} className="text-lg leading-[1.3] font-semibold tracking-[-0.02em]">
          {title}
        </h2>
        {action}
      </div>
      {children}
    </section>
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
