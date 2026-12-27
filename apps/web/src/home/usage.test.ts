import type { UsageResponse } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import type { Service } from '../tools/services.ts';
import { bar, mostUsed } from './usage.ts';

const service = (slug: string): Service => ({
  slug,
  name: slug.toUpperCase(),
  description: '',
  tools: [],
  state: 'ready',
});
const row = (server: string, calls: number) => ({
  server,
  calls,
  failed: 0,
  signIn: 0,
  timeout: 0,
});
const usage = (total: number, ...servers: UsageResponse['servers']): UsageResponse => ({
  hasCalls: true,
  days: [
    { day: '2026-12-09', calls: total - 1, failed: 0 },
    { day: '2026-12-10', calls: 1, failed: 0 },
  ],
  servers,
});
const found = (u: UsageResponse, slugs: string[]) => {
  const { top, others } = mostUsed(u, slugs.map(service));
  return [top.map((t) => [t.service.slug, t.calls]), others];
};

describe('mostUsed', () => {
  it('the most called first, five at most, the rest together', () => {
    const slugs = ['a', 'b', 'c', 'd', 'e', 'f', 'g'];
    const u = usage(28, ...slugs.map((slug, i) => row(slug, i + 1)));
    expect(found(u, slugs)).toEqual([
      [
        ['g', 7],
        ['f', 6],
        ['e', 5],
        ['d', 4],
        ['c', 3],
      ],
      3,
    ]);
  });

  it('what the person cannot see is only counted, and takes no place among the five', () => {
    const u = usage(30, row('hidden', 20), row('', 5), row('a', 5));
    expect(found(u, ['a', 'b'])).toEqual([[['a', 5]], 25]);
  });

  it('counts the calls of servers that are not in the list', () => {
    expect(found(usage(100, row('a', 5)), ['a'])).toEqual([[['a', 5]], 95]);
  });

  it('no rest when everything is named', () => {
    expect(found(usage(5, row('a', 5)), ['a'])).toEqual([[['a', 5]], 0]);
  });
});

describe('bar', () => {
  it.each([
    [
      'the busiest day is as high as there is room',
      200,
      0,
      200,
      { good: 112, bad: 0, height: 112 },
    ],
    ['in proportion', 100, 0, 200, { good: 56, bad: 0, height: 56 }],
    ['failures are a part of it', 200, 50, 200, { good: 82, bad: 28, height: 112 }],
    ['all failed', 200, 200, 200, { good: 0, bad: 112, height: 112 }],
    ['one call beside many is seen', 1, 0, 9000, { good: 3, bad: 0, height: 3 }],
    ['one failure of a few does not look like all', 6, 1, 9000, { good: 3, bad: 3, height: 8 }],
    ['no calls', 0, 0, 200, { good: 0, bad: 0, height: 0 }],
    ['no calls at all', 0, 0, 0, { good: 0, bad: 0, height: 0 }],
  ])('%s', (_name, calls, failed, most, expected) => {
    expect(bar({ calls, failed }, most)).toEqual(expected);
  });
});
