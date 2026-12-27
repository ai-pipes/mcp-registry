import { z } from 'zod';

const LOG_TIMES = ['', '24h', '7d', 'dates'] as const;
export type LogTime = (typeof LOG_TIMES)[number];

/** The time a log is filtered by. */
export interface TimeChoice {
  time: LogTime;
  /** ISO instants, both included; empty when there is none, and always without `dates`. */
  from: string;
  to: string;
}

/** What the server takes for a date. */
const Instant = z.iso.datetime({ offset: true });

export const toLogTime = (value: string | null): LogTime =>
  LOG_TIMES.find((time) => time === value) ?? '';

/** Whether both dates are there and the end is before the start: the server refuses that. */
export const endsBeforeStart = (from: string, to: string): boolean =>
  from !== '' && to !== '' && Date.parse(to) < Date.parse(from);

/**
 * The time in an address: `time`, or `from` and `to`, which need no `time`: older links have none.
 * What the server would refuse counts as not there.
 */
export function readTime(params: URLSearchParams): TimeChoice {
  const date = (name: string) => Instant.safeParse(params.get(name)).data ?? '';
  const from = date('from');
  const to = date('to');
  const time = toLogTime(params.get('time')) || (from || to ? 'dates' : '');
  if (time !== 'dates') return { time, from: '', to: '' };
  return { time, from, to: endsBeforeStart(from, to) ? '' : to };
}

/** The reverse of `readTime`. */
export function writeTime(params: URLSearchParams, { time, from, to }: TimeChoice): void {
  for (const name of ['time', 'from', 'to']) params.delete(name);
  if (time === 'dates' && (from || to)) {
    if (from) params.set('from', from);
    if (to) params.set('to', to);
  } else if (time) params.set('time', time);
}

/** The bounds to ask the server for. They move with the clock: work them out for every request. */
export function timeBounds(
  { time, from, to }: TimeChoice,
  now: Date,
): { from?: string; to?: string } {
  if (time === '24h') {
    return { from: new Date(now.getTime() - 24 * 60 * 60 * 1000).toISOString() };
  }
  if (time === '7d') {
    // Today and the six days before it, where the reader is. By the calendar, not by hours: a day may
    // have 23 or 25.
    return { from: new Date(now.getFullYear(), now.getMonth(), now.getDate() - 6).toISOString() };
  }
  return { ...(from && { from }), ...(to && { to }) };
}

const pad = (n: number) => String(n).padStart(2, '0');

/** An instant as the value of a `datetime-local` field: the reader's time, to the minute. */
export function toLocalInput(iso: string): string {
  if (iso === '') return '';
  const d = new Date(iso);
  const day = `${String(d.getFullYear()).padStart(4, '0')}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
  return `${day}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/**
 * The value of a `datetime-local` field as an instant; empty for what the server takes for no date: a
 * browser may let in a year of five digits. The end takes the whole minute it names.
 */
export function fromLocalInput(value: string, bound: 'from' | 'to'): string {
  if (value === '') return '';
  const d = new Date(value);
  if (Number.isNaN(d.getTime()) || Math.max(d.getFullYear(), d.getUTCFullYear()) > 9999) return '';
  if (bound === 'to') d.setSeconds(59, 999);
  return d.toISOString();
}
