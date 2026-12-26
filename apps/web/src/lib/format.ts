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
