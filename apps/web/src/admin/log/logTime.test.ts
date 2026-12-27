import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import { fromLocalInput, readTime, timeBounds, toLocalInput, writeTime } from './logTime.ts';

const read = (query: string) => readTime(new URLSearchParams(query));
const NOW = new Date('2026-12-25T09:20:30.400Z');

afterEach(() => {
  vi.unstubAllEnvs();
});

describe('the time in the address', () => {
  it.each([
    ['', ''],
    ['time=24h', '24h'],
    ['time=7d', '7d'],
    ['time=dates', 'dates'],
    ['time=year', ''],
    ['from=yesterday', ''],
    ['from=2026-12-01', ''],
    ['to=2026-13-01T00:00:00Z', ''],
  ])('%j is %j, without dates', (query, time) => {
    expect(read(query)).toEqual({ time, from: '', to: '' });
  });

  it('dates need no `time`, and go to the server as they are written', () => {
    const from = '2026-12-01T00:00:30.000Z';
    const choice = read(`from=${from}`);
    expect(choice).toEqual({ time: 'dates', from, to: '' });
    expect(timeBounds(choice, NOW)).toEqual({ from });
  });

  it('keeps the good date of two', () => {
    const to = '2026-12-02T10:00:00+03:00';
    expect(read(new URLSearchParams({ from: 'yesterday', to }).toString())).toEqual({
      time: 'dates',
      from: '',
      to,
    });
  });

  it('dates mean nothing beside another time', () => {
    expect(read('time=7d&from=2026-12-01T00:00:00Z')).toEqual({ time: '7d', from: '', to: '' });
  });

  it('an end before the start is no end', () => {
    const from = '2026-12-02T00:00:00Z';
    expect(read(`from=${from}&to=2026-12-01T00:00:00Z`)).toEqual({ time: 'dates', from, to: '' });
  });

  it.each([
    [{ time: '', from: '', to: '' }, 'server=git'],
    [{ time: '24h', from: '', to: '' }, 'server=git&time=24h'],
    [{ time: 'dates', from: '', to: '' }, 'server=git&time=dates'],
    [
      { time: 'dates', from: '2026-12-01T00:00:00Z', to: '' },
      'server=git&from=2026-12-01T00%3A00%3A00Z',
    ],
  ] as const)('writes %j over what was there, and reads it back', (choice, query) => {
    const params = new URLSearchParams('server=git&time=7d&to=2026-12-05T00:00:00Z');
    writeTime(params, choice);
    expect(params.toString()).toBe(query);
    expect(readTime(params)).toEqual(choice);
  });

  it('writes no dates beside another time', () => {
    const params = new URLSearchParams();
    writeTime(params, { time: '7d', from: '2026-12-01T00:00:00Z', to: '' });
    expect(params.toString()).toBe('time=7d');
  });
});

describe('what the server is asked for', () => {
  it('any time and dates not chosen yet have no bounds', () => {
    expect(timeBounds(read(''), NOW)).toEqual({});
    expect(timeBounds(read('time=dates'), NOW)).toEqual({});
  });

  it('24 hours are counted back from now', () => {
    expect(timeBounds(read('time=24h'), NOW)).toEqual({ from: '2026-12-24T09:20:30.400Z' });
  });

  it.each([
    ['UTC', '2026-12-25T09:20:00Z', '2026-12-19T00:00:00.000Z'],
    // Already the 26th there.
    ['Asia/Tokyo', '2026-12-25T18:00:00Z', '2026-12-19T15:00:00.000Z'],
    // The clocks went back on November 1 and forward on March 8: such a week is not 6 × 24 hours.
    ['America/New_York', '2026-11-04T12:00:00Z', '2026-10-29T04:00:00.000Z'],
    ['America/New_York', '2026-03-10T12:00:00Z', '2026-03-04T05:00:00.000Z'],
  ])('7 days are today and the six days before it, in %s at %s', (zone, now, from) => {
    vi.stubEnv('TZ', zone);
    expect(timeBounds(read('time=7d'), new Date(now))).toEqual({ from });
  });
});

describe('the date fields', () => {
  it('show the time of the reader, to the minute', () => {
    vi.stubEnv('TZ', 'Asia/Tokyo');
    expect(toLocalInput('2026-12-01T00:05:30.000Z')).toBe('2026-12-01T09:05');
    expect(toLocalInput('')).toBe('');
  });

  it('the start is the first moment of its minute, the end the last one', () => {
    vi.stubEnv('TZ', 'Asia/Tokyo');
    expect(fromLocalInput('2026-12-01T09:05', 'from')).toBe('2026-12-01T00:05:00.000Z');
    expect(fromLocalInput('2026-12-01T09:05', 'to')).toBe('2026-12-01T00:05:59.999Z');
    expect(fromLocalInput('', 'to')).toBe('');
  });

  it.each([
    ['UTC', '20266-12-01T09:00'],
    ['UTC', '999999-12-01T09:00'],
    ['UTC', 'yesterday'],
    // Already the year 10000 where the server counts.
    ['America/New_York', '9999-12-31T23:59'],
  ])('in %s %s is no date the server takes', (zone, value) => {
    vi.stubEnv('TZ', zone);
    expect(fromLocalInput(value, 'from')).toBe('');
    expect(fromLocalInput(value, 'to')).toBe('');
  });
});
