import { useId, type ReactNode } from 'react';

/** A part of a panel under a title of its own, which also names it for a screen reader. */
export function TitledPart({ title, children }: { title: string; children: ReactNode }) {
  const id = useId();
  return (
    <div role="group" aria-labelledby={id} className="flex flex-col gap-1.5">
      <h3 id={id} className="font-semibold">
        {title}
      </h3>
      {children}
    </div>
  );
}
