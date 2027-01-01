import { TriangleAlertIcon } from 'lucide-react';
import type { ReactNode } from 'react';

/** What to know about a field before the form is saved; without `children` it takes no room. */
export function Notice({ children }: { children: ReactNode }) {
  return (
    // There before its text, or a screen reader may not tell it.
    <div role="status" className="empty:absolute">
      {children && (
        <p className="flex items-start gap-2 text-[0.8125rem] wrap-anywhere text-warning">
          <TriangleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0" />
          <span>{children}</span>
        </p>
      )}
    </div>
  );
}
