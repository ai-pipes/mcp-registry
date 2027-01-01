import type { ReactNode } from 'react';

export interface PageHeaderProps {
  title: ReactNode;
  description?: ReactNode;
  /** Short ones under the description, as wide as there is room. */
  facts?: ReactNode;
  /** Buttons and links on the right; on a phone under the text. */
  actions?: ReactNode;
}

/** The top of a page: its only `<h1>`, what the page is for, and what can be done on it. */
export function PageHeader({ title, description, facts, actions }: PageHeaderProps) {
  return (
    <div className="flex flex-wrap items-start justify-between gap-4.5">
      <div className="min-w-0 flex-[1_1_420px]">
        <h1 className="text-[2.125rem] leading-[1.06] font-light tracking-[-0.042em] text-balance wrap-break-word md:text-[2.75rem]">
          {title}
        </h1>
        {description && (
          <p className="mt-3 max-w-[62ch] text-base tracking-[-0.01em] text-muted-foreground md:text-[1.0625rem]">
            {description}
          </p>
        )}
        {facts}
      </div>
      {/* What is given may turn out to show nothing: then it takes no room. */}
      {actions && <div className="flex flex-wrap items-center gap-2.5 empty:hidden">{actions}</div>}
    </div>
  );
}
