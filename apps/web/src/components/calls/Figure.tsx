import { formatCount } from '@/lib/count.ts';

/** A number of a week, with what it counts. */
export function Figure({ value, label }: { value: number; label: string }) {
  return (
    <p>
      <strong className="block text-[2.75rem] leading-[1.05] font-light tracking-[-0.04em] tabular-nums">
        {formatCount(value)}
      </strong>{' '}
      <span className="text-muted-foreground">{label}</span>
    </p>
  );
}
