import { useEffect, useId, useRef, type ReactNode } from 'react';
import { BrandMark } from '@/app/BrandMark.tsx';
import { Skeleton } from '@/components/ui/skeleton';
import { strings } from '@/strings.ts';

function SoloCard({ busy, children }: { busy?: boolean; children: ReactNode }) {
  return (
    <main aria-busy={busy} className="grid min-h-svh place-items-center p-5">
      <div className="flex w-full max-w-120 min-w-0 flex-col gap-4.5 rounded-xl border bg-card px-5 py-6 wrap-anywhere md:p-7.5">
        <div className="flex items-center gap-2.5 font-medium">
          <BrandMark className="size-6.5 shrink-0" />
          {strings.app.title}
        </div>
        {children}
      </div>
    </main>
  );
}

/**
 * A page without the menu: the mark and the name of the product, and one card with its only `<h1>`.
 * `notice` is why the person is here although they did not ask for it: it stands under the title,
 * which takes the focus and is read out together with it. `takesFocus`: the title does so without one.
 */
export function SoloPage({
  title,
  notice,
  takesFocus = false,
  children,
}: {
  title: ReactNode;
  notice?: ReactNode;
  takesFocus?: boolean;
  children: ReactNode;
}) {
  const noticeId = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  const noticed = Boolean(notice);
  const focused = noticed || takesFocus;
  useEffect(() => {
    if (focused) heading.current?.focus();
  }, [focused]);
  return (
    <SoloCard>
      <h1
        ref={heading}
        tabIndex={focused ? -1 : undefined}
        aria-describedby={noticed ? noticeId : undefined}
        className="text-[1.625rem] leading-[1.15] font-light tracking-[-0.035em] text-balance outline-none md:text-3xl md:leading-[1.15]"
      >
        {title}
      </h1>
      {noticed && <div id={noticeId}>{notice}</div>}
      {children}
    </SoloCard>
  );
}

/** The same while nothing is known yet, not even the title. */
export function SoloLoading() {
  return (
    <SoloCard busy>
      <span role="status" className="sr-only">
        {strings.common.loading}
      </span>
      <Skeleton className="h-7.5 w-7/10" />
      <Skeleton className="h-4.5" />
      <Skeleton className="h-11 w-3/5" />
    </SoloCard>
  );
}

/** The buttons of the card. On a phone they share the width of the line, or take one each. */
export function SoloActions({ children }: { children: ReactNode }) {
  return <div className="flex flex-wrap gap-2.5 max-md:*:flex-auto">{children}</div>;
}
