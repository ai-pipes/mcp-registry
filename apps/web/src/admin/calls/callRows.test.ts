import { CallOutcome } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import { userSummary } from '../../../test/fixtures.ts';
import { strings } from '../../strings.ts';
import { duration, peopleOptions, resultTone, tellApart } from './callRows.ts';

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

describe('tellApart', () => {
  it('adds the detail only to a name that several have', () => {
    expect(
      tellApart([
        { value: '1', name: 'Anna', detail: 'a@example.com' },
        { value: '2', name: 'Boris', detail: 'b@example.com' },
        { value: '3', name: 'anna', detail: 'svc-anna' },
      ]),
    ).toEqual([
      { value: '1', label: 'Anna (a@example.com)' },
      { value: '2', label: 'Boris' },
      { value: '3', label: 'anna (svc-anna)' },
    ]);
  });
});

describe('peopleOptions', () => {
  it('are by name, and found by the email and the subject too', () => {
    expect(
      peopleOptions([
        userSummary({ id: '1', name: 'Boris', email: 'b@example.com', sub: 'oidc-1' }),
        userSummary({ id: '2', name: 'anna', sub: 'svc-anna', kind: 'service' }),
        userSummary({ id: '3', name: 'Anna', email: 'a@example.com', sub: 'oidc-3' }),
      ]),
    ).toEqual([
      { value: '3', label: 'Anna (a@example.com)', keywords: 'a@example.com oidc-3' },
      { value: '2', label: 'anna (svc-anna)', keywords: 'svc-anna' },
      { value: '1', label: 'Boris', keywords: 'b@example.com oidc-1' },
    ]);
  });
});
