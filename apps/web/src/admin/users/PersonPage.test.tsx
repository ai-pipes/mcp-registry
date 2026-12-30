import type { TokenSummary, UserSummary } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vite-plus/test';
import { queryKeys } from '@/api/queries.ts';
import { routes } from '@/app/routes.tsx';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { formatDateTime } from '@/lib/format.ts';
import { userSummary } from '../../../test/fixtures.ts';
import { errorResponse, server, signIn } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { PersonPage } from './PersonPage.tsx';

const at = '2026-12-23T21:40:00Z';
const boris = userSummary({
  id: 'u2',
  name: 'Boris',
  sub: 'idp|boris',
  email: 'boris@example.com',
  groups: ['mcp-users', 'developers', 'analytics', 'design', 'support'],
  lastLoginAt: at,
});
const managed = { directoryManaged: true, linked: true };
const laptop: TokenSummary = {
  id: 't1',
  name: 'laptop',
  prefix: 'sk_abcd',
  createdAt: '2026-10-01T10:00:00Z',
  lastUsedAt: null,
  revokedAt: null,
  expiresAt: '2099-01-01T00:00:00Z',
};

const answer = (...users: UserSummary[]) =>
  server.use(http.get('/api/users', () => HttpResponse.json(users)));
const noContent = () => new HttpResponse(null, { status: 204 });

beforeEach(() => {
  server.use(
    http.get('/api/users/:id/servers', () => HttpResponse.json([])),
    http.get('/api/users/:id/tokens', () => HttpResponse.json([])),
    http.get('/api/groups', () => HttpResponse.json([])),
    http.get('/api/calls/summary', () =>
      HttpResponse.json({ days: [], outcomes: [], servers: [], callers: [] }),
    ),
  );
});

/** The page as the administrator `me` opens it. */
function open(person: Partial<UserSummary> = {}, me = 'admin') {
  signIn('admin', me);
  answer({ ...boris, ...person });
  return mount();
}
function mount(id = 'u2') {
  return renderWithApp(
    [
      {
        path: '/admin/users/:id',
        element: (
          <AuthProvider>
            <PersonPage />
          </AuthProvider>
        ),
      },
      { path: '/admin/service-accounts/:id', element: <p>The page of an account</p> },
    ],
    { route: `/admin/users/${id}` },
  );
}
/** Records what is sent to turn a person off or on, and answers with `respond`. */
function record(respond: () => Response | Promise<Response> = noContent) {
  const sent: unknown[] = [];
  server.use(
    http.post('/api/users/:id/disabled', async ({ request, params }) => {
      sent.push({ id: params['id'], body: await request.json() });
      return respond();
    }),
  );
  return sent;
}

const heading = () => screen.findByRole('heading', { level: 1, name: 'Boris' });
const button = (name: string) => screen.findByRole('button', { name });
const has = (name: string) => screen.queryByRole('button', { name }) !== null;
const actions = () => ['Turn off', 'Turn on', 'Block', 'Unblock'].filter(has);
const account = () => screen.findByRole('region', { name: 'Account' });
const UNLINK = 'Unlink from the provider';

describe('PersonPage', () => {
  it('is opened from the list, and turns the person off', async () => {
    signIn('admin', 'admin');
    answer(boris);
    const sent = record(() => {
      answer({ ...boris, disabled: true });
      return noContent();
    });
    const { user, router } = renderWithApp(routes, { route: '/admin/users' });
    await user.click(await screen.findByRole('link', { name: 'Boris' }));
    await heading();
    expect(router.state.location.pathname).toBe('/admin/users/u2');
    await user.click(await button('Turn off'));
    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText('Turn off Boris?')).toBeTruthy();
    expect(
      within(dialog).getByText(
        'Their sessions end, their tokens are revoked and their sign-ins to services are deleted. Turning them on again brings none of it back.',
      ),
    ).toBeTruthy();
    expect(sent).toEqual([]);
    await user.click(within(dialog).getByRole('button', { name: 'Turn off' }));
    expect(await screen.findByText('The person is turned off')).toBeTruthy();
    expect(sent).toEqual([{ id: 'u2', body: { disabled: true } }]);
    expect(await button('Turn on')).toBeTruthy();
    // The way back to the list.
    const back = within(screen.getByRole('main')).getByRole('link', { name: 'People' });
    expect(back.getAttribute('href')).toBe('/admin/users');
  });

  it('says who the person is', async () => {
    open({ role: 'admin' });
    await heading();
    expect(screen.getByText('boris@example.com')).toBeTruthy();
    const facts = within(await account());
    expect(facts.getByText('Administrator')).toBeTruthy();
    expect(facts.getByText('This gateway')).toBeTruthy();
    expect(facts.getByText(formatDateTime(at))).toBeTruthy();
    expect(facts.getByText('First seen')).toBeTruthy();
    expect(facts.getByText('idp|boris')).toBeTruthy();
    const groups = within(screen.getByRole('region', { name: 'Groups' }));
    expect(groups.getAllByRole('link').map((a) => a.textContent)).toEqual(boris.groups);
    expect(screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)).toEqual([
      'Servers',
      'Tokens',
      'Last 7 days',
      'Groups',
      'Account',
    ]);
  });

  it('says what is not there: an email, a sign-in', async () => {
    open({ email: null, lastLoginAt: null });
    await heading();
    expect(screen.getByText('No email')).toBeTruthy();
    expect(within(await account()).getByText('Never')).toBeTruthy();
  });

  it('shows hidden characters of a name, an email and a sub', async () => {
    open({ name: 'Bo\u202Eris', email: 'b\u200B@example.com', sub: 'idp|\u202E' });
    const title = await screen.findByRole('heading', { level: 1 });
    expect(title.textContent).toBe('BoU+202Eris');
    expect(screen.getByText('@example.com', { exact: false }).textContent).toBe(
      'bU+200B@example.com',
    );
    expect((await account()).textContent).toContain('idp|U+202E');
  });

  const REFUSED = 'Your identity provider refused the last sign-in';
  const NO_ACCESS = 'The identity provider last gave this person no access';
  const ALSO = /^The identity provider also refused their last sign-in/;
  const ALSO_NO_ACCESS = /^The identity provider also gave them no access by their groups/;
  it.each<[string, Partial<UserSummary>, string, string | undefined, string[]]>([
    ['active', {}, 'Active', undefined, ['Turn off']],
    ['refused', { accessSuspendedAt: at }, 'Access refused', REFUSED, ['Turn off']],
    ['off', { disabled: true }, 'Turned off', 'This person is turned off', ['Turn on']],
    ['managed', managed, 'Active', undefined, ['Block']],
    [
      'managed and refused',
      { ...managed, accessSuspendedAt: at },
      'Access refused',
      NO_ACCESS,
      ['Block'],
    ],
    [
      'blocked',
      { ...managed, disabled: true, blocked: true },
      'Blocked',
      'An administrator blocked this person',
      ['Unblock'],
    ],
    [
      'off by the provider',
      { ...managed, disabled: true },
      'Turned off by the provider',
      'Your identity provider turned this person off',
      ['Block'],
    ],
    // A block does nothing while the directory mode is off.
    ['linked only', { linked: true, blocked: true }, 'Active', undefined, ['Turn off']],
  ])('%s: its state, why, and what can be done', async (_, person, state, why, can) => {
    open(person);
    await heading();
    expect(screen.getByText(state)).toBeTruthy();
    if (why) expect(screen.getByText(why)).toBeTruthy();
    else
      expect(
        screen.queryByText(/^This person|^An administrator|refused the last|no access/),
      ).toBeNull();
    expect(screen.queryByText(ALSO)).toBeNull();
    expect(screen.queryByText(ALSO_NO_ACCESS)).toBeNull();
    expect(actions()).toEqual(can);
    expect(has(UNLINK)).toBe(person.linked === true);
  });

  it('does not promise that a sign-in helps whom the provider manages', async () => {
    open({ ...managed, accessSuspendedAt: at });
    expect(
      await screen.findByText(
        'Their tokens and sessions do not work. Nothing was deleted. Usually the login group is missing: restore it at the provider. If the provider does not send groups, they also have to sign in again.',
      ),
    ).toBeTruthy();
    expect(screen.queryByText(/until a sign-in succeeds|refused the last/)).toBeNull();
  });

  it('says that only the provider can turn on whom it turned off', async () => {
    open({ ...managed, disabled: true });
    expect(
      await screen.findByText(/^While the provider manages them, only it can turn them on again\./),
    ).toBeTruthy();
    expect(
      within(await account()).getByText(
        'Your identity provider: name, email, groups and role change only there',
      ),
    ).toBeTruthy();
  });

  it.each<[string, Partial<UserSummary>, string, RegExp]>([
    ['off', { disabled: true }, 'Turned off', ALSO],
    ['blocked', { ...managed, disabled: true, blocked: true }, 'Blocked', ALSO_NO_ACCESS],
    [
      'off by the provider',
      { ...managed, disabled: true },
      'Turned off by the provider',
      ALSO_NO_ACCESS,
    ],
  ])('%s: still says that access was refused', async (_, person, state, also) => {
    open({ ...person, accessSuspendedAt: at });
    await heading();
    expect(screen.getByText(state)).toBeTruthy();
    expect(screen.getByText(also)).toBeTruthy();
  });

  it('turns a person on without a question', async () => {
    const { user } = open({ disabled: true });
    const sent = record();
    await user.click(await button('Turn on'));
    expect(await screen.findByText('The person is turned on')).toBeTruthy();
    expect(sent).toEqual([{ id: 'u2', body: { disabled: false } }]);
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  it('blocks and unblocks a person the provider manages, and keeps the focus', async () => {
    const { user } = open(managed);
    const sent = record(() => {
      answer({ ...boris, ...managed, disabled: true, blocked: true });
      return noContent();
    });
    await user.click(await button('Block'));
    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText('Block Boris?')).toBeTruthy();
    expect(
      within(dialog).getByText(
        'Their sessions end, their tokens are revoked and their sign-ins to services are deleted. The identity provider cannot lift a block.',
      ),
    ).toBeTruthy();
    expect(sent).toEqual([]);
    await user.click(within(dialog).getByRole('button', { name: 'Block' }));
    expect(await screen.findByText('The person is blocked')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    const unblock = await button('Unblock');
    await waitFor(() => expect(document.activeElement).toBe(unblock));
    await user.click(unblock);
    expect(await screen.findByText('The person is unblocked')).toBeTruthy();
    expect(sent).toEqual([
      { id: 'u2', body: { disabled: true } },
      { id: 'u2', body: { disabled: false } },
    ]);
  });

  it('waits for the answer to Turn on, and shows a refusal', async () => {
    const { user } = open({ disabled: true });
    let send!: () => void;
    const held = new Promise<void>((resolve) => (send = resolve));
    record(() => held.then(() => errorResponse(500, 'internal')));
    const on = await button('Turn on');
    await user.click(on);
    await waitFor(() => expect(on.getAttribute('aria-disabled')).toBe('true'));
    send();
    expect((await screen.findByRole('alert')).textContent).toContain('Server error (500)');
    expect(on.getAttribute('aria-disabled')).not.toBe('true');
    expect(document.activeElement).toBe(on);
  });

  it('shows a refusal of Turn off in its dialog, which waits and stays', async () => {
    const { user } = open();
    let send!: () => void;
    const held = new Promise<void>((resolve) => (send = resolve));
    record(() => held.then(() => errorResponse(500, 'internal')));
    await user.click(await button('Turn off'));
    const dialog = await screen.findByRole('alertdialog');
    const confirm = within(dialog).getByRole('button', { name: 'Turn off' });
    const cancel = within(dialog).getByRole('button', { name: 'Cancel' });
    await user.click(confirm);
    // Off, it keeps the focus.
    await waitFor(() => expect(confirm.getAttribute('aria-disabled')).toBe('true'));
    expect(document.activeElement).toBe(confirm);
    expect(cancel).toHaveProperty('disabled', true);
    send();
    expect(await within(dialog).findByRole('alert')).toBeTruthy();
    await user.click(cancel);
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    // It was told there.
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('unlinks after a question, and the focus does not get lost', async () => {
    const { user } = open(managed);
    const unlinked: unknown[] = [];
    server.use(
      http.post('/api/users/:id/unlink', ({ params }) => {
        unlinked.push(params['id']);
        answer(boris);
        return noContent();
      }),
    );
    await user.click(await button(UNLINK));
    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText('Unlink Boris from the identity provider?')).toBeTruthy();
    expect(
      within(dialog).getByText(
        'The gateway will manage this person from now on; if the identity provider provisions them again they are linked again.',
      ),
    ).toBeTruthy();
    expect(unlinked).toEqual([]);
    await user.click(within(dialog).getByRole('button', { name: 'Unlink' }));
    expect(await screen.findByText('Unlinked')).toBeTruthy();
    expect(unlinked).toEqual(['u2']);
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
    expect(has(UNLINK)).toBe(false);
    expect(actions()).toEqual(['Turn off']);
    await waitFor(() => expect(document.activeElement).not.toBe(document.body));
  });

  it.each<[string, Partial<UserSummary>, string]>([
    ['turn off', {}, 'This is you. Another administrator can turn you off.'],
    ['block', managed, 'This is you. Another administrator can block you.'],
  ])('one cannot %s oneself, but can unlink', async (_, person, why) => {
    open({ ...person, role: 'admin' }, 'u2');
    expect(await screen.findByText(why)).toBeTruthy();
    expect(actions()).toEqual([]);
    expect(has(UNLINK)).toBe(person.linked === true);
  });

  it('shows the tokens and revokes one after a question', async () => {
    const { user } = open();
    let token = laptop;
    const revoked: unknown[] = [];
    server.use(
      http.get('/api/users/u2/tokens', () => HttpResponse.json([token])),
      http.delete('/api/tokens/:id', ({ params }) => {
        revoked.push(params['id']);
        token = { ...laptop, revokedAt: '2026-12-01T00:00:00Z' };
        return noContent();
      }),
    );
    await user.click(await button('Revoke token laptop'));
    const dialog = await screen.findByRole('alertdialog');
    expect(revoked).toEqual([]);
    await user.click(within(dialog).getByRole('button', { name: 'Revoke' }));
    expect(await screen.findByText('Token revoked')).toBeTruthy();
    expect(revoked).toEqual(['t1']);
    await user.click(await button('Show 1 old token'));
    expect(await screen.findByText('Revoked')).toBeTruthy();
  });
});

describe('PersonPage without its person', () => {
  beforeEach(() => signIn('admin', 'admin'));

  it('says that nobody has the id', async () => {
    answer(boris);
    mount('nobody');
    expect(await screen.findByText('Person not found')).toBeTruthy();
  });

  it('leads the id of a service account to its page', async () => {
    answer(userSummary({ id: 's1', name: 'CI Bot', kind: 'service' }));
    const { router } = mount('s1');
    expect(await screen.findByText('The page of an account')).toBeTruthy();
    expect(router.state.location.pathname).toBe('/admin/service-accounts/s1');
  });

  it('says that the people did not load, not that nobody was found', async () => {
    server.use(http.get('/api/users', () => errorResponse(500, 'internal')));
    const { user } = mount();
    expect((await screen.findByRole('alert')).textContent).toContain(
      'The people could not be loaded',
    );
    expect(screen.queryByText('Person not found')).toBeNull();
    answer(boris);
    await user.click(await button('Try again'));
    await heading();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(document.activeElement).not.toBe(document.body);
  });

  it('waits for the latest list before it says that nobody has the id', async () => {
    let send!: () => void;
    const held = new Promise<void>((resolve) => (send = resolve));
    answer();
    const { queryClient } = mount();
    await screen.findByText('Person not found');
    server.use(http.get('/api/users', () => held.then(() => HttpResponse.json([boris]))));
    act(() => void queryClient.refetchQueries({ queryKey: queryKeys.users, exact: true }));
    await waitFor(() => expect(screen.queryByText('Person not found')).toBeNull());
    send();
    await heading();
  });

  it('denies nothing on an old list', async () => {
    answer(userSummary({ id: 'u9' }));
    const { queryClient } = mount();
    await screen.findByText('Person not found');
    server.use(http.get('/api/users', () => errorResponse(500, 'internal')));
    await act(() => queryClient.refetchQueries({ queryKey: queryKeys.users, exact: true }));
    expect(await screen.findByText('Nothing found in the earlier list')).toBeTruthy();
    expect(screen.queryByText('Person not found')).toBeNull();
  });

  it('keeps the page under a message when a refresh fails', async () => {
    const { queryClient } = open({ email: null, lastLoginAt: null, groups: [] });
    await heading();
    server.use(http.get('/api/users', () => errorResponse(500, 'internal')));
    await act(() => queryClient.refetchQueries({ queryKey: queryKeys.users, exact: true }));
    expect((await screen.findByRole('alert')).textContent).toContain(
      'This page may be out of date',
    );
    expect(await heading()).toBeTruthy();
    expect(screen.getByText('Active')).toBeTruthy();
    // By now they may have both.
    expect(screen.queryByText('No email')).toBeNull();
    expect(within(await account()).queryByText('Never')).toBeNull();
    expect(within(await account()).getByText('Not known')).toBeTruthy();
  });
});
