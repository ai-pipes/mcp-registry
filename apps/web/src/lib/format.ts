import { LOCALE } from './locale.ts';

/** Absolute date and time. */
export function formatDateTime(iso: string): string {
  return new Intl.DateTimeFormat(LOCALE, { dateStyle: 'medium', timeStyle: 'short' }).format(
    new Date(iso),
  );
}

/** For a list: the date and time without the year when it is the current one, both in the reader's zone. */
export function formatShortDateTime(iso: string): string {
  const date = new Date(iso);
  if (date.getFullYear() !== new Date().getFullYear()) return formatDateTime(iso);
  return new Intl.DateTimeFormat(LOCALE, {
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  }).format(date);
}

/** For a log: as `formatShortDateTime`, with the seconds. */
export function formatLogTime(iso: string): string {
  const date = new Date(iso);
  const thisYear = date.getFullYear() === new Date().getFullYear();
  return new Intl.DateTimeFormat(LOCALE, {
    ...(!thisYear && { year: 'numeric' }),
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
    second: '2-digit',
  }).format(date);
}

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
