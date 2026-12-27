import { expect, it } from 'vite-plus/test';
import { formatBrief, formatCount } from './count.ts';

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
