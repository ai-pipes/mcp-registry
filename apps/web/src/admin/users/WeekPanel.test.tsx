import type { CallsSummary, UserSummary } from '@mcp/contracts';
import { act, screen } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { userSummary } from '../../../test/fixtures.ts';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { WeekPanel } from './WeekPanel.tsx';

type Caller = CallsSummary['callers'][number];

const PATH = '/api/calls/summary';
const answer = (callers: Caller[]) =>
  server.use(
    http.get(PATH, () => HttpResponse.json({ days: [], outcomes: [], servers: [], callers })),
  );
const fail = () => server.use(http.get(PATH, () => errorResponse(500, 'internal')));
const me = (calls: number, failed: number): Caller => ({ userId: 'u1', calls, failed });
const OTHER: Caller = { userId: 'u2', calls: 9, failed: 9 };
function open(callers: Caller[], user: Partial<UserSummary> = {}) {
  answer(callers);
  return renderWithApp(<WeekPanel user={userSummary(user)} />);
}
const refetch = ({ queryClient }: ReturnType<typeof open>) =>
  act(() => queryClient.refetchQueries({ queryKey: ['callsSummary'] }));
const figures = () => screen.queryAllByRole('paragraph').map((p) => p.textContent);
const links = () =>
  screen.getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')] as const);
const CALLS = ['Calls', '/admin/calls?user=u1&time=7d'];
const FAILED = ['What did not work', '/admin/calls?user=u1&time=7d&outcome=failed'];
const AUDIT = ['Changes and sign-ins', '/admin/audit?actor=u1&time=7d'];

describe('WeekPanel', () => {
  it('counts the calls of this account, and leads to them', async () => {
    open([OTHER, me(1047, 31)]);
    expect(await screen.findByText('1,047')).toBeTruthy();
    expect(screen.getByRole('region', { name: 'Last 7 days' })).toBeTruthy();
    expect(figures()).toEqual(['1,047 calls', '31 did not work']);
    expect(links()).toEqual([CALLS, FAILED, AUDIT]);
  });

  it('offers nothing that did not work when everything did', async () => {
    open([me(1, 0)]);
    await screen.findByText('call');
    expect(figures()).toEqual(['1 call', '0 did not work']);
    expect(links()).toEqual([CALLS, AUDIT]);
  });

  it('says that there were no calls', async () => {
    open([OTHER]);
    expect(await screen.findByText('No calls.')).toBeTruthy();
    expect(links()).toEqual([CALLS, AUDIT]);
  });

  it('a service account makes changes with its tokens, but does not sign in', async () => {
    open([me(3, 1)], { kind: 'service' });
    await screen.findByText('3');
    expect(links()).toEqual([CALLS, FAILED, ['Changes', AUDIT[1]]]);
  });

  it('claims nothing when the list of callers is cut before this one', async () => {
    open(Array.from({ length: 5000 }, (_, i) => ({ ...OTHER, userId: `c${i}` })));
    await screen.findByRole('link', { name: 'What did not work' });
    expect(links()).toEqual([CALLS, FAILED, AUDIT]);
    expect(figures()).toEqual([]);
  });

  it('counts one of a full list', async () => {
    open([me(7, 2), ...Array.from({ length: 4999 }, (_, i) => ({ ...OTHER, userId: `c${i}` }))]);
    expect(await screen.findByText('7')).toBeTruthy();
  });

  it('says that the calls could not be loaded, keeps the links, and tries again', async () => {
    const { user } = open([]);
    fail();
    expect(
      await screen.findByText('The calls of the last 7 days could not be loaded'),
    ).toBeTruthy();
    expect(screen.queryByText('No calls.')).toBeNull();
    expect(links()).toEqual([CALLS, FAILED, AUDIT]);
    answer([me(3, 0)]);
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('3')).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Last 7 days' }));
  });

  it('after a refresh that failed does not say that there were no calls', async () => {
    const view = open([OTHER]);
    await screen.findByText('No calls.');
    fail();
    await refetch(view);
    await screen.findByText('The calls of the last 7 days may be out of date');
    expect(screen.queryByText('No calls.')).toBeNull();
    expect(links()).toEqual([CALLS, FAILED, AUDIT]);
  });

  it('after a refresh that failed keeps the calls, not that all of them worked', async () => {
    const view = open([me(3, 0)]);
    await screen.findByText('did not work');
    fail();
    await refetch(view);
    await screen.findByText('The calls of the last 7 days may be out of date');
    expect(screen.getByText('3')).toBeTruthy();
    expect(screen.queryByText('did not work')).toBeNull();
    expect(links()).toEqual([CALLS, FAILED, AUDIT]);
  });
});
