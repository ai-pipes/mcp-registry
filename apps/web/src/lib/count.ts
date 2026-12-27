// Nothing from strings.ts here: it uses this module.
import { LOCALE } from './locale.ts';

const full = new Intl.NumberFormat(LOCALE);
const compact = new Intl.NumberFormat(LOCALE, { notation: 'compact', maximumFractionDigits: 1 });

/** 12345 → 12,345. */
export const formatCount = (n: number) => full.format(n);

/** For a narrow column: from ten thousand on it is rounded, as 12.3K. */
export const formatBrief = (n: number) => (n < 10_000 ? full : compact).format(n);
