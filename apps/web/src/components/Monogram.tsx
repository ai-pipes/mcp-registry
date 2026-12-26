import { cn } from '@/lib/utils.ts';

/** The first two letters of a service in place of its icon. */
export function Monogram({ name, className }: { name: string; className?: string }) {
  return (
    <span
      aria-hidden
      className={cn(
        'grid size-9 shrink-0 place-items-center rounded-md bg-muted text-[0.8125rem] font-medium',
        className,
      )}
    >
      {Array.from(name).slice(0, 2).join('').toUpperCase()}
    </span>
  );
}
