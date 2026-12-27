import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import {
  formatBrief,
  formatCount,
  formatDateTime,
  formatDay,
  formatShortDateTime,
  formatWeekday,
} from './format.ts';

const at = (now: string) => vi.useFakeTimers({ now: new Date(now), toFake: ['Date'] });

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllEnvs();
});

describe('formatShortDateTime', () => {
  it.each([
    ['this year', '2026-12-25T18:12:00Z', 'Dec 25, 6:12 PM'],
    ['another year', '2025-12-25T18:12:00Z', 'Dec 25, 2025, 6:12 PM'],
  ])('%s', (_, iso, text) => {
    vi.stubEnv('TZ', 'UTC');
    at('2026-12-26T10:00:00Z');
    expect(formatShortDateTime(iso)).toBe(text);
  });

  // The year is the reader's, both of the date and of today.
  it.each([
    // The date is in another year in UTC, and in this one for the reader.
    ['Asia/Tokyo', '2026-12-31T16:00:00Z', '2027-01-05T00:00:00Z', 'Jan 1, 1:00 AM'],
    ['America/New_York', '2027-01-01T03:00:00Z', '2027-01-05T00:00:00Z', 'Dec 31, 2026, 10:00 PM'],
    // Today is in another year in UTC.
    ['Asia/Tokyo', '2026-12-31T14:00:00Z', '2026-12-31T16:00:00Z', 'Dec 31, 2026, 11:00 PM'],
    ['America/New_York', '2026-12-31T14:00:00Z', '2027-01-01T03:00:00Z', 'Dec 31, 9:00 AM'],
  ])('around New Year in %s: %s seen at %s', (zone, iso, now, text) => {
    vi.stubEnv('TZ', zone);
    at(now);
    expect(formatShortDateTime(iso)).toBe(text);
  });

  it('leaves the full form as it was', () => {
    vi.stubEnv('TZ', 'UTC');
    at('2026-12-26T10:00:00Z');
    expect(formatDateTime('2026-12-25T18:12:00Z')).toBe('Dec 25, 2026, 6:12 PM');
  });
});

it('formatDay tells the day and the month where the reader is', () => {
  vi.stubEnv('TZ', 'Asia/Tokyo');
  expect(formatDay('2027-01-02T20:00:00Z')).toBe('Jan 3');
});

it.each(['Pacific/Kiritimati', 'UTC', 'America/Los_Angeles'])(
  'formatWeekday is of the calendar day as it is written, in %s',
  (zone) => {
    vi.stubEnv('TZ', zone);
    expect(formatWeekday('2026-12-05', 'short')).toBe('Sat');
    expect(formatWeekday('2026-12-05', 'long')).toBe('Saturday');
  },
);

it.each([
  [0, '0', '0'],
  [1234, '1,234', '1,234'],
  [9999, '9,999', '9,999'],
  [12_345, '12,345', '12.3K'],
  [1_200_000, '1,200,000', '1.2M'],
])('a count of %i is %s, where there is little room %s', (n, full, brief) => {
  expect(formatCount(n)).toBe(full);
  expect(formatBrief(n)).toBe(brief);
});
