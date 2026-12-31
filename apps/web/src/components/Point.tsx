import type { LucideIcon } from 'lucide-react';

/** One line of a list that says what follows from what is done beside it. */
export function Point({ icon: Icon, children }: { icon: LucideIcon; children: string }) {
  return (
    <li className="flex items-start gap-2.5">
      <Icon aria-hidden className="mt-0.5 size-4 shrink-0" />
      <span className="min-w-0">{children}</span>
    </li>
  );
}
