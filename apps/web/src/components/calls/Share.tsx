/** How much of the longest row a row is. */
export function Share({ calls, most }: { calls: number; most: number }) {
  return (
    <svg aria-hidden width="100%" height={8} className="rounded-sm">
      <rect width="100%" height={8} rx={4} className="fill-muted" />
      <rect
        width={`${Math.max(3, (100 * calls) / most).toFixed(1)}%`}
        height={8}
        rx={4}
        className="fill-brand-text"
      />
    </svg>
  );
}
