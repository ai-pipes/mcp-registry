import { describe, expect, it } from 'vite-plus/test';
import { userSummary } from '../../../test/fixtures.ts';
import { peopleOptions, tellApart } from './people.ts';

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
