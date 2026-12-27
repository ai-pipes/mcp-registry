import { LOCALE } from './locale.ts';

/** Absolute date and time. */
export function formatDateTime(iso: string): string {
  return new Intl.DateTimeFormat(LOCALE, { dateStyle: 'medium', timeStyle: 'short' }).format(
    new Date(iso),
  );
}

/** For one record: the date and time with the seconds. */
export function formatExactDateTime(iso: string): string {
  return new Intl.DateTimeFormat(LOCALE, { dateStyle: 'medium', timeStyle: 'medium' }).format(
    new Date(iso),
  );
}

function formatShort(iso: string, seconds?: Intl.DateTimeFormatOptions): string {
  const date = new Date(iso);
  const thisYear = date.getFullYear() === new Date().getFullYear();
  return new Intl.DateTimeFormat(LOCALE, {
    ...(!thisYear && { year: 'numeric' }),
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
    ...seconds,
  }).format(date);
}

/** For a list: the date and time without the year when it is the current one, both in the reader's zone. */
export const formatShortDateTime = (iso: string): string => formatShort(iso);

/** For a log: as `formatShortDateTime`, with the seconds. */
export const formatLogTime = (iso: string): string => formatShort(iso, { second: '2-digit' });

/** The day and the month, for a date near enough to need no year. */
export function formatDay(iso: string): string {
  return new Intl.DateTimeFormat(LOCALE, { month: 'short', day: 'numeric' }).format(new Date(iso));
}

/** The weekday of a calendar day (YYYY-MM-DD), which is the same day in every zone. */
export function formatWeekday(day: string, weekday: 'short' | 'long'): string {
  return new Intl.DateTimeFormat(LOCALE, { weekday, timeZone: 'UTC' }).format(
    new Date(`${day}T00:00:00Z`),
  );
}
