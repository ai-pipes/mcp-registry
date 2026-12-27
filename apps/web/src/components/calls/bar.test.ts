import { describe, expect, it } from 'vite-plus/test';
import { bar } from './bar.ts';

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
