import type { ExpiringServiceTokens } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { formatDay } from '@/lib/format.ts';
import { userSummary } from '../../../test/fixtures.ts';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { ServiceAccountsPage } from './ServiceAccountsPage.tsx';

const DAY = 24 * 60 * 60 * 1000;
const inDays = (days: number) => new Date(Date.now() + days * DAY).toISOString();
const bot = (id: string, overrides = {}) =>
  userSummary({ id, name: id, sub: `svc-${id}`, kind: 'service', ...overrides });
const token = (userId: string, days: number): ExpiringServiceTokens[number] => ({
  tokenId: `${userId}${days}`,
  userId,
  userName: userId,
  name: `t${days}`,
  expiresAt: inDays(days),
  lastUsedAt: null,
});
const answerTokens = (tokens: ExpiringServiceTokens) =>
  server.use(http.get('/api/users/expiring-tokens', () => HttpResponse.json(tokens)));

const ACCOUNTS = [
  bot('ci', { groups: ['developers'] }),
  bot('old', { disabled: true }),
  bot('deploy'),
];
const mount = (search = '') =>
  renderWithApp(
    [
      { path: '/admin/service-accounts', element: <ServiceAccountsPage /> },
      { path: '/admin/service-accounts/:id', element: <p>The page of an account</p> },
    ],
    { route: `/admin/service-accounts${search}` },
  );
const row = (name: string) => screen.findByRole('row', { name: new RegExp(`svc-${name}`) });
const cells = async (name: string) =>
  within(await row(name))
    .getAllByRole('cell')
    .map((c) => c.textContent);
const names = () =>
  screen
    .getAllByRole('row')
    .slice(1)
    .map((r) => within(r).getByRole('link').textContent);

describe('ServiceAccountsPage', () => {
  beforeEach(() => {
    server.use(
      http.get('/api/users', () => HttpResponse.json([userSummary({ name: 'Anna' }), ...ACCOUNTS])),
      http.get('/api/groups', () =>
        HttpResponse.json([
          {
            id: 'g1',
            name: 'local:ops',
            members: [{ id: 'deploy', name: 'deploy', kind: 'service' }],
            createdAt: '2026-12-01T10:00:00Z',
          },
        ]),
      ),
    );
    answerTokens([]);
  });

  it('shows each account in a row, and no people', async () => {
    mount();
    await screen.findAllByText('None expires soon');
    expect(await cells('ci')).toEqual(['cisvc-ci', 'Active', 'developers', 'None expires soon']);
    expect(await cells('old')).toEqual(['oldsvc-old', 'Turned off', 'None', 'None']);
    expect((await cells('deploy'))[2]).toBe('local:ops');
    expect(names()).toEqual(['ci', 'old', 'deploy']);
    expect(screen.getByRole('heading', { level: 1, name: 'Service accounts' })).toBeTruthy();
    expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).toEqual([
      'Name',
      'State',
      'Groups',
      'Tokens',
    ]);
    expect(screen.getByRole('link', { name: 'ci' }).getAttribute('href')).toBe(
      '/admin/service-accounts/ci',
    );
    expect(screen.getByRole('status').textContent).toBe('3 service accounts');
  });

  it('says which tokens expire soon or have expired', async () => {
    const first = formatDay(inDays(3));
    const cases: [number[], string][] = [
      [[3], `One expires on ${first}`],
      [[9, 3], `2 expire soon, the first on ${first}`],
      [[-2], 'One has expired'],
      [[-2, -3], '2 have expired'],
      [[-2, 3], `One has expiredOne expires on ${first}`],
    ];
    server.use(
      http.get('/api/users', () => HttpResponse.json(cases.map((_, i) => bot(`bot${i}`)))),
    );
    answerTokens(cases.flatMap(([days], i) => days.map((d) => token(`bot${i}`, d))));
    mount();
    await screen.findByText('2 have expired');
    const shown = await Promise.all(cases.map((_, i) => cells(`bot${i}`)));
    expect(shown.map((c) => c[3])).toEqual(cases.map(([, text]) => text));
  });

  it('without the tokens the list is there, with a dash where nothing is known', async () => {
    server.use(http.get('/api/users/expiring-tokens', () => errorResponse(500, 'internal')));
    const { user } = mount();
    await screen.findByText('The tokens that expire soon could not be loaded');
    expect((await cells('ci'))[3]).toBe('—');
    // That of an account that is turned off is known all the same.
    expect((await cells('old'))[3]).toBe('None');
    answerTokens([token('ci', -1)]);
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('One has expired')).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('after a refresh that failed keeps what was found, and does not say that nothing expires', async () => {
    answerTokens([token('ci', -1)]);
    const { queryClient } = mount();
    await screen.findByText('One has expired');
    expect((await cells('deploy'))[3]).toBe('None expires soon');
    server.use(http.get('/api/users/expiring-tokens', () => errorResponse(500, 'internal')));
    await act(() => queryClient.refetchQueries({ queryKey: queryKeys.expiringTokens }));
    await screen.findByText('The tokens that expire soon may be out of date');
    expect((await cells('ci'))[3]).toBe('One has expired');
    expect((await cells('deploy'))[3]).toBe('—');
    expect((await cells('old'))[3]).toBe('None');
  });

  it('does not say on an old list that an account has no groups', async () => {
    const { queryClient } = mount();
    expect((await cells('old'))[2]).toBe('None');
    server.use(http.get('/api/users', () => errorResponse(500, 'internal')));
    await act(() => queryClient.refetchQueries({ queryKey: queryKeys.users, exact: true }));
    await screen.findByRole('alert');
    expect((await cells('old'))[2]).toBe('Not known');
    expect((await cells('deploy'))[2]).toBe('local:ops and maybe others');
  });

  it('is searched and filtered by the state and the group, not by a role', async () => {
    const { user, router } = mount('?state=active');
    await row('ci');
    expect(names()).toEqual(['ci', 'deploy']);
    expect(screen.getAllByRole('combobox').map((c) => c.getAttribute('aria-label'))).toEqual([
      'State',
      'Group',
    ]);
    await user.click(screen.getByRole('combobox', { name: 'State' }));
    expect((await screen.findAllByRole('option')).map((o) => o.textContent)).toEqual([
      'Any state',
      'Active',
      'Turned off',
    ]);
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('option')).toBeNull());
    await user.type(screen.getByRole('searchbox', { name: 'Find by name or ID' }), 'SVC-DEP');
    await waitFor(() => expect(names()).toEqual(['deploy']));
    expect(router.state.location.search).toBe('?state=active&q=SVC-DEP');
  });

  it('a click on the row opens the account', async () => {
    const { user, router } = mount();
    await user.click(within(await row('ci')).getByText('Active'));
    expect(router.state.location.pathname).toBe('/admin/service-accounts/ci');
  });

  it('invites to create the first one, with one button', async () => {
    server.use(http.get('/api/users', () => HttpResponse.json([userSummary()])));
    const { user } = mount();
    expect(await screen.findByRole('heading', { name: 'No service accounts yet' })).toBeTruthy();
    const create = screen.getByRole('button', { name: 'New service account' });
    await user.click(create);
    const dialog = await screen.findByRole('dialog', { name: 'New service account' });
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(document.activeElement).toBe(create));
  });

  it('says that the accounts could not be loaded', async () => {
    server.use(http.get('/api/users', () => errorResponse(500, 'internal')));
    mount();
    expect(await screen.findByText('The service accounts could not be loaded')).toBeTruthy();
    expect(screen.queryByRole('table')).toBeNull();
  });
});
