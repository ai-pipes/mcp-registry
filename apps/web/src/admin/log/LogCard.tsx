import type { ReactNode } from 'react';

/**
 * The card of a log's table. A container: the room in it decides whether it is a table or a list of
 * cards. While another page is on its way the rows are dim, but not for an answer that comes at once.
 */
export function LogCard({ moving, children }: { moving: boolean; children: ReactNode }) {
  return (
    <div
      aria-busy={moving}
      className="@container overflow-hidden rounded-xl border bg-card transition-opacity aria-busy:opacity-50 aria-busy:delay-150"
    >
      {children}
    </div>
  );
}
