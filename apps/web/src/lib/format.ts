import { strings } from '@/strings.ts';

const { locale } = strings.format;

/** Absolute date and time. */
export function formatDateTime(iso: string): string {
  return new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'short' }).format(
    new Date(iso),
  );
}

/** For a list: the date and time without the year when it is the current one, both in the reader's zone. */
export function formatShortDateTime(iso: string): string {
  const date = new Date(iso);
  if (date.getFullYear() !== new Date().getFullYear()) return formatDateTime(iso);
  return new Intl.DateTimeFormat(locale, {
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  }).format(date);
}

/** The day and the month, for a date near enough to need no year. */
export function formatDay(iso: string): string {
  return new Intl.DateTimeFormat(locale, { month: 'short', day: 'numeric' }).format(new Date(iso));
}

/** The weekday of a calendar day (YYYY-MM-DD), which is the same day in every zone. */
export function formatWeekday(day: string, weekday: 'short' | 'long'): string {
  return new Intl.DateTimeFormat(locale, { weekday, timeZone: 'UTC' }).format(
    new Date(`${day}T00:00:00Z`),
  );
}

export function formatCount(n: number): string {
  return new Intl.NumberFormat(locale).format(n);
}

/** For a narrow column: from ten thousand on it is rounded, as 12.3K. */
export function formatBrief(n: number): string {
  if (n < 10_000) return formatCount(n);
  return new Intl.NumberFormat(locale, { notation: 'compact', maximumFractionDigits: 1 }).format(n);
}
