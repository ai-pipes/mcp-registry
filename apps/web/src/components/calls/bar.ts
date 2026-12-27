import type { UsageResponse } from '@mcp/contracts';

/** The calls of a week and how many of them did not work. By the days: a list of servers is cut. */
export function totals({ days }: Pick<UsageResponse, 'days'>): { calls: number; failed: number } {
  return {
    calls: days.reduce((sum, day) => sum + day.calls, 0),
    failed: days.reduce((sum, day) => sum + day.failed, 0),
  };
}

/** Of the busiest day, in px. */
const HIGHEST = 112;
/** Of anything that is not zero. */
const LOWEST = 3;
/** Between the calls that worked and those that did not. */
const GAP = 2;

/** The heights of a day's bar: the calls that worked, under them those that did not. */
export function bar(
  { calls, failed }: { calls: number; failed: number },
  most: number,
): { good: number; bad: number; height: number } {
  if (calls === 0) return { good: 0, bad: 0, height: 0 };
  const scaled = (n: number) => Math.round((HIGHEST * n) / most);
  const bad = failed === 0 ? 0 : Math.max(LOWEST, scaled(failed));
  if (failed === calls) return { good: 0, bad, height: bad };
  const under = failed === 0 ? 0 : bad + GAP;
  const good = Math.max(LOWEST, scaled(calls) - under);
  return { good, bad, height: good + under };
}
