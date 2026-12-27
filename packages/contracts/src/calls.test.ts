import { describe, expect, it } from 'vite-plus/test';
import { CallsQuery } from './calls.ts';

const NOON = '2026-12-01T12:00:00Z';

/** What is wrong with a query: the field and the message of each problem. */
const problems = (query: Record<string, string>) =>
  (CallsQuery.safeParse(query).error?.issues ?? []).map((i) => [i.path.join('.'), i.message]);

describe('CallsQuery', () => {
  it.each([
    ['the calls that did not work', { failed: 'true' }],
    ['one outcome', { outcome: 'timeout' }],
    ['one instant, written with two offsets', { from: NOON, to: '2026-12-01T14:00:00+02:00' }],
    ['a start alone', { from: NOON }],
    ['an end alone', { to: NOON }],
    [
      'everything that goes together',
      { failed: 'true', server: 'gitea', from: NOON, to: NOON, before: NOON, beforeId: '7' },
    ],
  ])('takes %s', (_, query) => {
    expect(problems(query)).toEqual([]);
  });

  it.each([
    [
      'an end before the start',
      { from: NOON, to: '2026-12-01T13:59:59+02:00' },
      'to',
      'must not be before from',
    ],
    [
      'failed beside an outcome',
      { failed: 'true', outcome: 'ok' },
      'failed',
      'cannot be combined with outcome',
    ],
  ])('refuses %s', (_, query, path, message) => {
    expect(problems(query)).toEqual([[path, message]]);
  });

  it.each([
    ['failed=false', { failed: 'false' }, 'failed'],
    ['a start that is no time', { from: 'yesterday' }, 'from'],
    ['an end without an offset', { to: '2026-12-01T12:00:00' }, 'to'],
  ])('refuses %s', (_, query, path) => {
    expect(problems(query).map(([field]) => field)).toEqual([path]);
  });
});
