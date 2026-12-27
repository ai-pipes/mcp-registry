// No imports: strings.ts uses this module.
const full = new Intl.NumberFormat('en');
const compact = new Intl.NumberFormat('en', { notation: 'compact', maximumFractionDigits: 1 });

/** 12345 → 12,345. */
export const formatCount = (n: number) => full.format(n);

/** For a narrow column: from ten thousand on it is rounded, as 12.3K. */
export const formatBrief = (n: number) => (n < 10_000 ? full : compact).format(n);
