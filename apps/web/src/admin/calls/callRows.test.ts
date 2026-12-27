import { CallOutcome } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import { strings } from '../../strings.ts';
import { duration, resultTone } from './callRows.ts';

describe('duration', () => {
  it.each([
    [0, '0 ms'],
    [842, '842 ms'],
    [999, '999 ms'],
    [1000, '1.0 s'],
    [30_012, '30.0 s'],
    [120_000, '120.0 s'],
  ])('%i ms is %s', (ms, text) => {
    expect(duration(ms)).toBe(text);
  });
});

describe('a result', () => {
  it('has a colour by what went wrong', () => {
    expect(Object.fromEntries(CallOutcome.options.map((o) => [o, resultTone(o)]))).toEqual({
      ok: 'success',
      upstream_error: 'destructive',
      timeout: 'destructive',
      transport_error: 'destructive',
      'denied:not_found': 'warning',
      'denied:invalid_arguments': 'warning',
      'denied:quota': 'warning',
      'denied:needs_connection': 'warning',
      'denied:expired': 'warning',
      input_required: 'muted',
      task: 'muted',
      cancelled: 'muted',
    });
  });

  it('has words', () => {
    expect(CallOutcome.options.filter((o) => !strings.calls.outcome[o])).toEqual([]);
  });
});
