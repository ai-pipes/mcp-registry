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

function formatShort(iso: string, time?: Intl.DateTimeFormatOptions): string {
  const date = new Date(iso);
  const thisYear = date.getFullYear() === new Date().getFullYear();
  return new Intl.DateTimeFormat(LOCALE, {
    ...(!thisYear && { year: 'numeric' }),
    month: 'short',
    day: 'numeric',
    ...time,
  }).format(date);
}

const MINUTES = { hour: 'numeric', minute: '2-digit' } as const;

/** For a list: the date and time without the year when it is the current one, both in the reader's zone. */
export const formatShortDateTime = (iso: string): string => formatShort(iso, MINUTES);

/** For a log: as `formatShortDateTime`, with the seconds. */
export const formatLogTime = (iso: string): string =>
  formatShort(iso, { ...MINUTES, second: '2-digit' });

/** The day without the time, with the year when it is not the current one. */
export const formatShortDate = (iso: string): string => formatShort(iso);

/** The day and the month, for a date near enough to need no year. */
export function formatDay(iso: string): string {
  return new Intl.DateTimeFormat(LOCALE, { month: 'short', day: 'numeric' }).format(new Date(iso));
}

/** A date or a time of the above that a line does not end inside of, only between the two. */
export const unbroken = (text: string): string => text.replace(/ (?!\d{1,2}:)/g, '\u00A0');

/** The weekday of a calendar day (YYYY-MM-DD), which is the same day in every zone. */
export function formatWeekday(day: string, weekday: 'short' | 'long'): string {
  return new Intl.DateTimeFormat(LOCALE, { weekday, timeZone: 'UTC' }).format(
    new Date(`${day}T00:00:00Z`),
  );
}
