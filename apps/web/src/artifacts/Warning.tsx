import { TriangleAlertIcon } from 'lucide-react';
import type { ReactNode } from 'react';

/** Something the person may not expect, next to what causes it; read out when it appears. */
export function Warning({ children }: { children: ReactNode }) {
  return (
    <p
      role="status"
      className="flex items-start gap-2 rounded-md border border-destructive/50 px-3 py-2 text-sm"
    >
      <TriangleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-destructive" />
      <span>{children}</span>
    </p>
  );
}
