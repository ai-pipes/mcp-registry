/** How much of the longest row a row is, with the part of its calls that did not work at the end. */
export function Share({
  calls,
  failed = 0,
  most,
}: {
  calls: number;
  failed?: number;
  most: number;
}) {
  const width = Math.max(3, (100 * calls) / most);
  // One failure of many is still seen.
  const bad = failed === 0 ? 0 : Math.max(1, (width * failed) / calls);
  const allFailed = failed >= calls;
  return (
    <svg aria-hidden width="100%" height={8} className="overflow-hidden rounded-sm">
      <rect width="100%" height={8} rx={4} className="fill-muted" />
      <rect
        width={`${width.toFixed(1)}%`}
        height={8}
        rx={4}
        className={failed > 0 ? 'fill-destructive' : 'fill-brand-text'}
      />
      {failed > 0 && !allFailed && (
        <rect width={`${(width - bad).toFixed(1)}%`} height={8} className="fill-brand-text" />
      )}
    </svg>
  );
}
